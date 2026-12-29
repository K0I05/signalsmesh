package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) incidentShareRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("POST /api/v1/incidents/{id}/shares", s.shareIncident)
	auth("DELETE /api/v1/incidents/{id}/shares/{share}", s.endIncidentShare)
	auth("GET /api/v1/workspaces/{id}/incident-partners", s.listIncidentPartners)
	auth("PUT /api/v1/workspaces/{id}/incident-partners/{partner}", s.addIncidentPartner)
	auth("DELETE /api/v1/workspaces/{id}/incident-partners/{partner}", s.removeIncidentPartner)
}

// incidentRow is an incident in a list.
type incidentRow struct {
	store.Incident
	SharedBy string `json:"sharedBy,omitempty"` // the workspace that shares it, if it is not one's own
}

// asPartner leaves out what an incident says about the owner's equipment and people.
func asPartner(i store.Incident) store.Incident {
	i.Labels, i.ResourceID, i.ResourceName, i.AlarmID, i.CreatedBy, i.ClosedBy, i.Active = map[string]string{}, nil, "", nil, "", "", 0
	return i
}

// sharedIncidents are those that workspaces follow, as they may see them.
func (s *Server) sharedIncidents(ctx context.Context, workspaces []string, open bool, limit int) ([]incidentRow, error) {
	list, err := s.db.IncidentsSharedWith(ctx, workspaces, open, s.now(), limit)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	all, err := s.db.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, w := range all {
		names[w.ID] = w.Name
	}
	out := make([]incidentRow, len(list))
	for n, i := range list {
		out[n] = incidentRow{asPartner(i), names[i.WorkspaceID]}
	}
	return out, nil
}

// followed is what the caller may do with an incident of others.
type followed struct {
	By        string     `json:"by"`   // the workspace that shares it
	With      string     `json:"with"` // the caller's
	Response  bool       `json:"response"`
	Notes     bool       `json:"notes"` // the caller may write some
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	from      store.IncidentShare
}

// follows returns how the caller follows an incident of others, nil if they do not.
func (s *Server) follows(ctx context.Context, c *caller, i store.Incident) (*followed, error) {
	shares, err := s.db.SharedIncident(ctx, i.ID, nonNil(c.principal().Workspaces), s.now())
	if err != nil || len(shares) == 0 {
		return nil, err
	}
	by, err := s.db.GetWorkspace(ctx, i.WorkspaceID)
	if err != nil {
		return nil, err
	}
	f := &followed{By: by.Name, With: shares[0].WorkspaceName, ExpiresAt: shares[0].ExpiresAt, from: shares[0]}
	for _, h := range shares {
		f.Response = f.Response || h.Response
		if h.Notes && !f.Notes && c.can(h.WorkspaceID, "editor") {
			f.Notes, f.from, f.With = true, h, h.WorkspaceName
		}
		if f.ExpiresAt != nil && (h.ExpiresAt == nil || h.ExpiresAt.After(*f.ExpiresAt)) {
			f.ExpiresAt = h.ExpiresAt
		}
	}
	return f, nil
}

// partnerAction is what those an incident is shared with see of an action.
type partnerAction struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	DeviceName string          `json:"deviceName"`
	Command    string          `json:"command"`
	Params     json.RawMessage `json:"params"`
	CreatedAt  time.Time       `json:"createdAt"`
	EndedAt    *time.Time      `json:"endedAt,omitempty"`
	Active     bool            `json:"active"`
	Showing    *bool           `json:"showing,omitempty"`
	Sent       *sentStatus     `json:"sent,omitempty"`
}

type sentStatus struct {
	Status string `json:"status"`
}

// getSharedIncident answers those an incident is shared with. Tasks, calls,
// plans, the alarm, and the names of people stay with the owner.
func (s *Server) getSharedIncident(w http.ResponseWriter, r *http.Request, i store.Incident, f *followed) {
	ctx := r.Context()
	out := struct {
		store.Incident
		CanEdit bool                  `json:"canEdit"`
		Shared  *followed             `json:"shared"`
		Actions []partnerAction       `json:"actions"`
		Tasks   []any                 `json:"tasks"`
		Plans   []any                 `json:"plans"`
		Log     []store.IncidentEntry `json:"log"`
	}{Incident: asPartner(i), Shared: f, Actions: []partnerAction{}, Tasks: []any{}, Plans: []any{}, Log: []store.IncidentEntry{}}
	log, err := s.db.IncidentLog(ctx, i.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, e := range log {
		if !e.Shared {
			continue
		}
		// One's own people by name, and of others only where they are.
		if e.FromWorkspace == nil {
			e.By, e.From = f.By, ""
		} else if *e.FromWorkspace != f.from.WorkspaceID {
			e.By, e.From = e.From, ""
		}
		out.Log = append(out.Log, e)
	}
	if f.Response {
		list, err := s.db.IncidentActions(ctx, i.ID)
		var views []actionView
		if err == nil {
			views, err = s.actionViews(ctx, list)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, a := range views {
			p := partnerAction{ID: a.ID, Title: a.Title, DeviceName: a.DeviceName, Command: a.Command, Params: a.Params,
				CreatedAt: a.CreatedAt, EndedAt: a.EndedAt, Active: a.Active, Showing: a.Showing}
			if a.Sent != nil {
				p.Sent = &sentStatus{a.Sent.Status}
				if a.Renewals > 0 {
					p.Sent.Status = "succeeded"
				}
			}
			if a.Active {
				out.Active++
			}
			out.Actions = append(out.Actions, p)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// noteAsPartner writes a note of someone the incident is shared with.
func (s *Server) noteAsPartner(w http.ResponseWriter, r *http.Request, c *caller, i store.Incident, f *followed) {
	if !f.Notes {
		writeError(w, http.StatusForbidden, "this incident is shared with you for reading only")
		return
	}
	text, _, ok := s.noteInput(w, r)
	if !ok {
		return
	}
	s.addNote(w, r, i, store.IncidentEntry{By: c.user.Email, Text: text, Shared: true, FromWorkspace: &f.from.WorkspaceID, From: f.With})
}

// mayShare reports whether the caller may share the incidents of a workspace
// with another: admins may with any, editors with those an admin picked.
func (s *Server) mayShare(ctx context.Context, c *caller, ws, with string) (bool, error) {
	if c.can(ws, "admin") {
		return true, nil
	}
	if !c.can(ws, "editor") {
		return false, nil
	}
	partners, err := s.db.IncidentPartners(ctx, ws)
	return slices.ContainsFunc(partners, func(p store.IncidentPartner) bool { return p.WorkspaceID == with }), err
}

func (s *Server) shareIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		WorkspaceID string     `json:"workspaceId"`
		Response    bool       `json:"response"`
		Notes       bool       `json:"notes"`
		ExpiresAt   *time.Time `json:"expiresAt"`
		Partner     bool       `json:"partner"` // editors may share others with them from now on
	}
	if !decode(w, r, &in) {
		return
	}
	ctx, now := r.Context(), s.now().UTC()
	may, err := s.mayShare(ctx, c, i.WorkspaceID, in.WorkspaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !may || in.Partner && !c.can(i.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "an admin of the workspace decides with whom editors may share incidents")
		return
	}
	if _, err := s.db.GetWorkspace(ctx, in.WorkspaceID); err != nil {
		writeError(w, http.StatusBadRequest, "workspace not found")
		return
	}
	if slices.Contains(c.chain(i.WorkspaceID), in.WorkspaceID) {
		writeError(w, http.StatusBadRequest, "that workspace has this incident already")
		return
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(now) {
		writeError(w, http.StatusBadRequest, "expiresAt must be in the future")
		return
	}
	h := store.IncidentShare{IncidentID: i.ID, WorkspaceID: in.WorkspaceID, Response: in.Response, Notes: in.Notes, ExpiresAt: in.ExpiresAt, CreatedAt: now, CreatedBy: c.user.Email}
	partnerOf := ""
	if in.Partner {
		partnerOf = i.WorkspaceID
	}
	if err := s.db.ShareIncident(ctx, h, partnerOf); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.share", "incident:"+i.ID, nil, map[string]any{"with": in.WorkspaceID, "response": in.Response, "notes": in.Notes, "expiresAt": in.ExpiresAt, "partner": in.Partner})
	w.WriteHeader(http.StatusNoContent)
}

// endIncidentShare takes a share back. Any editor may: showing less is never
// the riskier choice.
func (s *Server) endIncidentShare(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	err := s.db.EndIncidentShare(r.Context(), i.ID, r.PathValue("share"), c.user.Email, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this share has ended")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.unshare", "incident:"+i.ID, nil, map[string]any{"share": r.PathValue("share")})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listIncidentPartners(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	list, err := s.db.IncidentPartners(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) addIncidentPartner(w http.ResponseWriter, r *http.Request, c *caller) {
	id, partner := r.PathValue("id"), r.PathValue("partner")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if _, err := s.db.GetWorkspace(r.Context(), partner); err != nil || partner == id {
		writeError(w, http.StatusBadRequest, "workspace not found")
		return
	}
	if err := s.db.AddIncidentPartner(r.Context(), id, partner, c.user.Email); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "incident-partner.add", "workspace:"+partner, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeIncidentPartner(w http.ResponseWriter, r *http.Request, c *caller) {
	id, partner := r.PathValue("id"), r.PathValue("partner")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.RemoveIncidentPartner(r.Context(), id, partner); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "incident-partner.remove", "workspace:"+partner, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}
