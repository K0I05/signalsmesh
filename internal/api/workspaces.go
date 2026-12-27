package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

var (
	slugRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+$`)
)

func (s *Server) me(w http.ResponseWriter, r *http.Request, c *caller) {
	ms := []store.Membership{}
	for ws, role := range c.roles {
		ms = append(ms, store.Membership{WorkspaceID: ws, UserID: c.user.ID, Role: role})
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": c.user, "memberships": ms})
}

func (s *Server) createMyToken(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Name string `json:"name"`
		Days *int   `json:"days"` // how long it lasts; 0 is until it is revoked
	}
	if !decode(w, r, &in) {
		return
	}
	days := store.TokenDays
	if in.Days != nil {
		days = *in.Days
	}
	if days < 0 || days > 3650 {
		writeError(w, http.StatusBadRequest, "days is from 1 to 3650, or 0 for a token without an end")
		return
	}
	token, expires, err := s.db.CreateAPITokenFor(r.Context(), c.user.ID, strings.TrimSpace(in.Name), days)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "token.create", "user:"+c.user.ID, nil, map[string]any{"name": strings.TrimSpace(in.Name), "days": days})
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "expiresAt": expires})
}

// listMyTokens lists the caller's API tokens and where they are signed in.
func (s *Server) listMyTokens(w http.ResponseWriter, r *http.Request, c *caller) {
	ts, err := s.db.Tokens(r.Context(), c.user.ID, c.token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(ts)})
}

// revokeMyToken ends one of the caller's API tokens or sign-ins.
func (s *Server) revokeMyToken(w http.ResponseWriter, r *http.Request, c *caller) {
	t, err := s.db.RevokeTokenByID(r.Context(), c.user.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "token.revoke", "user:"+c.user.ID, nil, map[string]any{"name": t.Name, "kind": t.Kind})
	w.WriteHeader(http.StatusNoContent)
}

// createUser lets an install admin add a user and returns their first token.
func (s *Server) createUser(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can create users")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		IsAdmin  bool   `json:"isAdmin"`
		Password string `json:"password,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !emailRe.MatchString(in.Email) {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	if in.Password != "" {
		if err := auth.CheckPasswordRules(in.Password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	u, err := s.db.CreateUser(r.Context(), store.User{Email: in.Email, Name: strings.TrimSpace(in.Name), IsAdmin: in.IsAdmin})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "email already in use")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Password != "" && !s.setPassword(w, r, u.ID, in.Password) {
		return
	}
	token, err := s.db.CreateAPIToken(r.Context(), u.ID, "first token")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "user.create", "user:"+u.ID, nil, map[string]any{"email": u.Email})
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "token": token})
}

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request, c *caller) {
	all, err := s.db.ListWorkspaces(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		model.Workspace
		Role string `json:"role"`
	}
	out := []item{}
	for _, ws := range all {
		if role := c.role(ws.ID); role != "" {
			out = append(out, item{ws, role})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, err := s.db.GetWorkspace(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(ws.ID)) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Name     string  `json:"name"`
		Slug     string  `json:"slug"`
		ParentID *string `json:"parentId"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return
	}
	if !slugRe.MatchString(in.Slug) {
		writeError(w, http.StatusBadRequest, "slug must be lowercase letters, digits and dashes")
		return
	}
	if in.ParentID != nil && *in.ParentID == "" {
		in.ParentID = nil
	}
	if in.ParentID == nil && !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can create top-level workspaces")
		return
	}
	if in.ParentID != nil && !c.can(*in.ParentID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on the parent workspace")
		return
	}
	ws, err := s.db.CreateWorkspace(r.Context(), model.Workspace{Name: in.Name, Slug: in.Slug, ParentID: in.ParentID})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "slug already in use")
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusBadRequest, "parent workspace not found")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	if err := s.db.SetMember(r.Context(), store.Membership{WorkspaceID: ws.ID, UserID: c.user.ID, Role: "owner"}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws.ID, "workspace.create", "workspace:"+ws.ID, nil, nil)
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	ms, err := s.db.Members(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ms})
}

func (s *Server) setMember(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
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
	if roleRank[in.Role] == 0 {
		writeError(w, http.StatusBadRequest, "role must be owner, admin, editor or viewer")
		return
	}
	if in.Role == "owner" && !c.can(id, "owner") {
		writeError(w, http.StatusForbidden, "only owners can add owners")
		return
	}
	u, err := s.db.UserByEmail(r.Context(), in.Email)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "no user with that email")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	m := store.Membership{WorkspaceID: id, UserID: u.ID, Email: u.Email, Role: in.Role}
	if err := s.db.ChangeMember(r.Context(), m, c.can(id, "owner")); err != nil {
		s.memberError(w, r, err)
		return
	}
	s.audit(r, c, id, "member.set", "user:"+u.ID, nil, map[string]any{"role": in.Role})
	writeJSON(w, http.StatusOK, m)
}

// lookupWorkspace finds a workspace by its exact slug, so a user can pick a
// workspace to share with without seeing every workspace on the install.
func (s *Server) lookupWorkspace(w http.ResponseWriter, r *http.Request, c *caller) {
	slug := r.URL.Query().Get("slug")
	if !slugRe.MatchString(slug) {
		writeError(w, http.StatusBadRequest, "slug is required")
		return
	}
	ws, err := s.db.WorkspaceBySlug(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no workspace with that slug")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": ws.ID, "name": ws.Name, "slug": ws.Slug})
}
