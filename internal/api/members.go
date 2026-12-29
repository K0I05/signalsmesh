package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	inviteTTL         = 7 * 24 * time.Hour
	inviteResendAfter = time.Minute
	maxInvites        = 100 // pending per workspace, so invites cannot be used to send bulk mail
)

func (s *Server) memberError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrOwnerOnly):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, store.ErrLastOwner):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not a member of this workspace")
	default:
		s.fail(w, r, err)
	}
}

// removeMember takes someone out of a workspace. Admins can remove others;
// anyone can leave.
func (s *Server) removeMember(w http.ResponseWriter, r *http.Request, c *caller) {
	id, user := r.PathValue("id"), r.PathValue("user")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if user != c.user.ID && !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.RemoveMember(r.Context(), id, user, c.can(id, "owner")); err != nil {
		s.memberError(w, r, err)
		return
	}
	s.audit(r, c, id, "member.remove", "user:"+user, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listInvites(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	is, err := s.db.Invites(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(is)})
}

// createInvite adds someone to a workspace by email. A person with an account
// joins at once; anyone else is emailed a link to create one.
//
// The link proves that its user owns the address, so it is never shown to a
// workspace admin: they could otherwise register somebody else's email. Only
// install admins, who can create any account anyway, get it when the server
// cannot send mail.
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, c *caller) {
	id, ctx := r.PathValue("id"), r.Context()
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !emailRe.MatchString(in.Email) || len(in.Email) > 254 {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	if roleRank[in.Role] == 0 {
		writeError(w, http.StatusBadRequest, "role must be owner, admin, editor or viewer")
		return
	}
	if in.Role == "owner" && !c.can(id, "owner") {
		writeError(w, http.StatusForbidden, "only owners can add owners")
		return
	}
	u, err := s.db.UserByEmail(ctx, in.Email)
	if err == nil {
		m := store.Membership{WorkspaceID: id, UserID: u.ID, Email: u.Email, Role: in.Role}
		if err := s.db.ChangeMember(ctx, m, c.can(id, "owner")); err != nil {
			s.memberError(w, r, err)
			return
		}
		s.audit(r, c, id, "member.set", "user:"+u.ID, nil, map[string]any{"role": in.Role})
		writeJSON(w, http.StatusOK, map[string]any{"member": m})
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}

	mailer := s.mailer()
	canMail := s.opts.PublicURL != ""
	if m, ok := mailer.(engine.SMTPMailer); ok && !m.Configured() {
		canMail = false
	}
	if !canMail && !c.user.IsAdmin {
		writeError(w, http.StatusConflict, "this server is not set up to send invitations by email; ask an install admin to invite them")
		return
	}
	pending, err := s.db.Invites(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	again := slices.IndexFunc(pending, func(i store.Invite) bool { return i.Email == in.Email })
	if again < 0 && len(pending) >= maxInvites {
		writeError(w, http.StatusConflict, "this workspace has too many open invitations; withdraw some first")
		return
	}
	if again >= 0 && canMail && time.Since(pending[again].CreatedAt) < inviteResendAfter {
		writeError(w, http.StatusTooManyRequests, "an invitation was just sent; wait a minute before sending it again")
		return
	}
	inv, token, err := s.db.CreateInvite(ctx, id, in.Email, in.Role, c.user.ID, inviteTTL)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"invite": inv, "emailed": canMail}
	if canMail {
		brand := s.branding(ctx).Name
		link := strings.TrimRight(s.opts.PublicURL, "/") + "/invite/" + url.PathEscape(token)
		err := mailer.Send(engine.Mail{
			To:      []string{inv.Email},
			Subject: "You are invited to " + inv.WorkspaceName + " on " + brand,
			Text: c.user.Email + " invited you to join the workspace " + inv.WorkspaceName + " on " + brand +
				" as " + inv.Role + ".\n\nOpen this link to accept:\n\n" + link +
				"\n\nThe link works for 7 days. If you did not expect this, ignore this email.\n",
		})
		if err != nil {
			_ = s.db.DeleteInvite(ctx, id, inv.ID)
			s.fail(w, r, err)
			return
		}
	} else {
		out["token"] = token
	}
	s.audit(r, c, id, "invite.create", "invite:"+inv.ID, nil, map[string]any{"email": inv.Email, "role": inv.Role})
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) deleteInvite(w http.ResponseWriter, r *http.Request, c *caller) {
	id, invite := r.PathValue("id"), r.PathValue("invite")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.DeleteInvite(r.Context(), id, invite); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "invitation not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "invite.delete", "invite:"+invite, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// loadInvite finds the invitation in the URL and whether its email already
// has an account.
func (s *Server) loadInvite(w http.ResponseWriter, r *http.Request) (inv store.Invite, hasAccount, ok bool) {
	inv, err := s.db.InviteByToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this invitation has expired or was already used; ask for a new one")
		return inv, false, false
	} else if err != nil {
		s.fail(w, r, err)
		return inv, false, false
	}
	_, err = s.db.UserByEmail(r.Context(), inv.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return inv, false, false
	}
	return inv, err == nil, true
}

func (s *Server) showInvite(w http.ResponseWriter, r *http.Request) {
	inv, has, ok := s.loadInvite(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": inv.WorkspaceName, "email": inv.Email, "role": inv.Role, "hasAccount": has})
}

// acceptInvite joins the workspace. Someone new gets an account and is signed
// in; someone who has an account by now signs in as usual.
func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	inv, has, ok := s.loadInvite(w, r)
	if !ok {
		return
	}
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	hash := ""
	if !has {
		if err := auth.CheckPasswordRules(in.Password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var err error
		if hash, err = auth.HashPassword(in.Password); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	u, created, err := s.db.AcceptInvite(r.Context(), r.PathValue("token"), strings.TrimSpace(in.Name), hash)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this invitation has changed; open the link again")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, &caller{user: u}, inv.WorkspaceID, "invite.accept", "user:"+u.ID, nil, map[string]any{"role": inv.Role})
	if !created {
		writeJSON(w, http.StatusOK, map[string]any{"joined": true})
		return
	}
	s.startSession(w, r, u, "invite")
}

// deleteWorkspace removes a workspace and all it owns. ?confirm= must repeat
// its slug.
func (s *Server) deleteWorkspace(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	ws, err := s.db.GetWorkspace(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(id)) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(id, "owner") {
		writeError(w, http.StatusForbidden, "only owners can delete a workspace")
		return
	}
	if r.URL.Query().Get("confirm") != ws.Slug {
		writeError(w, http.StatusBadRequest, "repeat the workspace's slug in confirm to delete it with all its devices and data")
		return
	}
	if err := s.db.DeleteWorkspace(r.Context(), id); errors.Is(err, store.ErrHasChildren) {
		writeError(w, http.StatusConflict, "delete the workspaces inside this one first")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	detail := map[string]any{"name": ws.Name, "slug": ws.Slug}
	s.audit(r, c, id, "workspace.delete", "workspace:"+id, nil, detail)
	if ws.ParentID != nil {
		s.audit(r, c, *ws.ParentID, "workspace.delete", "workspace:"+id, nil, detail)
	}
	w.WriteHeader(http.StatusNoContent)
}

// moveDevice gives a device and its history to another workspace. The caller
// must be an admin of both. With newToken it gets a new access token, so that
// those who know the old one can no longer send in its name.
func (s *Server) moveDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, "view", "")
	if !ok {
		return
	}
	var in struct {
		WorkspaceID string `json:"workspaceId"`
		NewToken    bool   `json:"newToken"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx, from := r.Context(), d.OwnerWorkspace
	if !c.can(from, "admin") || !c.can(in.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on both workspaces to move a device")
		return
	}
	if d.Kind != model.KindDevice || in.WorkspaceID == from {
		writeError(w, http.StatusBadRequest, "choose a device and a different workspace")
		return
	}
	if _, err := s.db.GetWorkspace(ctx, in.WorkspaceID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	oldChain, newChain := c.chain(from), c.chain(in.WorkspaceID)
	if oldChain[len(oldChain)-1] != newChain[len(newChain)-1] && !s.checkCapacity(w, r, in.WorkspaceID, string(model.KindDevice), 1) {
		return
	}
	keepType := true
	if d.DeviceTypeID != nil {
		msg, err := s.typeUsableBy(r, c, *d.DeviceTypeID, in.WorkspaceID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		keepType = msg == ""
	}
	out, err := s.db.MoveDevice(ctx, d.ID, newChain, keepType)
	switch {
	case errors.Is(err, store.ErrInRollout):
		writeError(w, http.StatusConflict, err.Error()+"; finish or cancel it first")
		return
	case errors.Is(err, store.ErrEdgeNode):
		writeError(w, http.StatusConflict, err.Error()+"; take those off it first")
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "that workspace already has a device with this name")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	detail := map[string]any{"name": d.Name, "from": from, "to": in.WorkspaceID}
	s.audit(r, c, from, "device.move", "device:"+d.ID, nil, detail)
	s.audit(r, c, in.WorkspaceID, "device.move", "device:"+d.ID, nil, detail)
	answer := map[string]any{"device": out, "typeCleared": !keepType}
	if in.NewToken {
		if answer["token"], err = s.db.RotateDeviceToken(ctx, d.ID); err != nil {
			s.fail(w, r, fmt.Errorf("the device was moved, but got no new token: %w", err))
			return
		}
		s.audit(r, c, in.WorkspaceID, "device.token_rotate", "device:"+d.ID, nil, nil)
	}
	writeJSON(w, http.StatusOK, answer)
}
