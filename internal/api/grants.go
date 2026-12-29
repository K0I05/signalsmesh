package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

var allPerms = []access.Permission{access.PermView, access.PermReadData, access.PermWriteAttributes, access.PermCommand, access.PermManage}

func (s *Server) createGrant(w http.ResponseWriter, r *http.Request, c *caller) {
	var in access.Grant
	if !decode(w, r, &in) {
		return
	}
	in.ID, in.RevokedAt, in.GrantedBy, in.LinkToken = "", nil, "", ""
	ctx := r.Context()
	var parent *access.Grant
	if in.ParentGrantID != "" {
		// Re-share: the caller passes on a grant their workspace received.
		p, err := s.db.GetGrant(ctx, in.ParentGrantID)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "the share to pass on was not found")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		if p.GranteeKind != access.GranteeWorkspace || !c.can(p.GranteeID, "admin") {
			writeError(w, http.StatusForbidden, "you need the admin role on the workspace that received this share")
			return
		}
		if !p.Live(s.now()) {
			writeError(w, http.StatusBadRequest, "that share has ended")
			return
		}
		parent = &p
		in.OwnerWorkspace, in.GrantedBy = p.OwnerWorkspace, p.GranteeID
	} else if !c.can(in.OwnerWorkspace, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on the owner workspace to share")
		return
	}
	// Target: exactly one of resource or selector.
	switch {
	case in.ResourceID != "" && in.Selector != nil:
		writeError(w, http.StatusBadRequest, "give either resourceId or selector, not both")
		return
	case in.ResourceID != "" && parent != nil:
		// Checked against the parent share below.
	case in.ResourceID != "":
		res, err := s.db.GetResource(ctx, in.ResourceID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && res.OwnerWorkspace != in.OwnerWorkspace) {
			writeError(w, http.StatusBadRequest, "resource not found in the owner workspace")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
	case in.Selector != nil:
		if len(in.Selector.Labels) == 0 {
			writeError(w, http.StatusBadRequest, "a selector needs at least one label")
			return
		}
		if msg := validLabels(in.Selector.Labels); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		if !slices.Contains([]model.Kind{"", model.KindDevice, model.KindAsset, model.KindDashboard, model.KindSystem, model.KindWorkZone}, in.Selector.Kind) {
			writeError(w, http.StatusBadRequest, "selector kind must be device, asset, dashboard, system or work_zone")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "resourceId or selector is required")
		return
	}
	// Grantee.
	switch in.GranteeKind {
	case access.GranteePublic:
		in.GranteeID = ""
	case access.GranteeWorkspace:
		if _, err := s.db.GetWorkspace(ctx, in.GranteeID); err != nil {
			writeError(w, http.StatusBadRequest, "grantee workspace not found")
			return
		}
		if in.GranteeID == in.OwnerWorkspace || in.GranteeID == in.GrantedBy {
			writeError(w, http.StatusBadRequest, "a workspace cannot share with itself")
			return
		}
	case access.GranteeUser:
		if in.GranteeEmail != "" {
			u, err := s.db.UserByEmail(ctx, strings.TrimSpace(in.GranteeEmail))
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "nobody has an account here with that email address")
				return
			} else if err != nil {
				s.fail(w, r, err)
				return
			}
			in.GranteeID = u.ID
		}
		if in.GranteeID == "" {
			writeError(w, http.StatusBadRequest, "granteeEmail or granteeId is required")
			return
		}
	case access.GranteeTeam:
		if in.GranteeID == "" {
			writeError(w, http.StatusBadRequest, "granteeId is required")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "granteeKind must be workspace, team, user or public")
		return
	}
	if in.GranteeKind == access.GranteePublic {
		if in.Selector != nil && in.Selector.Kind == "" {
			in.Selector.Kind = model.KindDevice
		}
		if in.Selector != nil && in.Selector.Kind != model.KindDevice {
			writeError(w, http.StatusBadRequest, "a public link shares devices by label, or one device or dashboard")
			return
		}
		if in.ResourceID != "" {
			res, err := s.db.GetResource(ctx, in.ResourceID)
			if err != nil || (res.Kind != model.KindDevice && res.Kind != model.KindDashboard) {
				writeError(w, http.StatusBadRequest, "a public link shares devices by label, or one device or dashboard")
				return
			}
			// A dashboard link also shows the data behind the tiles, which
			// a share of the dashboard alone never gave away.
			if res.Kind == model.KindDashboard && parent != nil {
				writeError(w, http.StatusBadRequest, "only the workspace that owns a dashboard can make a public link to it")
				return
			}
		}
		for _, p := range in.Permissions {
			if p != access.PermView && p != access.PermReadData {
				writeError(w, http.StatusBadRequest, "public links may only view and read data")
				return
			}
		}
	}
	// Permissions and scope.
	if len(in.Permissions) == 0 {
		writeError(w, http.StatusBadRequest, "at least one permission is required")
		return
	}
	for _, p := range in.Permissions {
		if !slices.Contains(allPerms, p) {
			writeError(w, http.StatusBadRequest, "unknown permission "+string(p))
			return
		}
	}
	for _, st := range in.Streams {
		if !ingest.ValidStream(st) {
			writeError(w, http.StatusBadRequest, "invalid stream name "+st)
			return
		}
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.now()) {
		writeError(w, http.StatusBadRequest, "expiresAt must be in the future")
		return
	}
	if parent != nil {
		lookup := func(id string) (model.Resource, bool) {
			res, err := s.db.GetResource(ctx, id)
			return res, err == nil
		}
		if err := access.CheckNarrower(in, *parent, lookup); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	g, err := s.db.CreateGrant(ctx, in, c.user.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "grantee not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	gid := g.ID
	logged := g
	logged.LinkToken = ""
	s.audit(r, c, g.OwnerWorkspace, "grant.create", "grant:"+g.ID, &gid, logged)
	if g.GrantedBy != g.OwnerWorkspace {
		s.audit(r, c, g.GrantedBy, "grant.create", "grant:"+g.ID, &gid, logged)
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) listGrantsGiven(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	gs, err := s.db.GrantsByOwner(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(gs)})
}

func (s *Server) listGrantsReceived(w http.ResponseWriter, r *http.Request, c *caller) {
	gs, err := s.db.GrantsFor(r.Context(), c.principal(), "", s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Drop grants the caller only "receives" because they own the workspace.
	out := []access.Grant{}
	for _, g := range gs {
		if !c.visibleWorkspace(g.OwnerWorkspace) {
			out = append(out, g)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) revokeGrant(w http.ResponseWriter, r *http.Request, c *caller) {
	g, err := s.db.GetGrant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.can(g.OwnerWorkspace, "admin") && !c.can(g.GrantedBy, "admin")) {
		writeError(w, http.StatusNotFound, "grant not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	g, err = s.db.RevokeGrant(r.Context(), g.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	gid := g.ID
	s.audit(r, c, g.OwnerWorkspace, "grant.revoke", "grant:"+g.ID, &gid, nil)
	if g.GrantedBy != g.OwnerWorkspace {
		s.audit(r, c, g.GrantedBy, "grant.revoke", "grant:"+g.ID, &gid, nil)
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in store.SmartGroup
	if !decode(w, r, &in) {
		return
	}
	in.WorkspaceID, in.Name = id, strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Selector.Labels) == 0 {
		writeError(w, http.StatusBadRequest, "name and at least one selector label are required")
		return
	}
	if msg := validLabels(in.Selector.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	g, err := s.db.CreateSmartGroup(r.Context(), in)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a group with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "group.create", "group:"+g.ID, nil, nil)
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	gs, err := s.db.SmartGroups(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(gs)})
}

// groupDevices lists the devices a smart group matches right now.
func (s *Server) groupDevices(w http.ResponseWriter, r *http.Request, c *caller) {
	g, err := s.db.GetSmartGroup(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(g.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "group not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	ds, err := s.db.ListDevices(r.Context(), store.DeviceFilter{Workspaces: []string{g.WorkspaceID}, Labels: g.Selector.Labels, Max: maxListed})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": g, "items": nonNil(ds), "at": time.Now().UTC()})
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	es, err := s.db.AuditLog(r.Context(), id, 500)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(es)})
}
