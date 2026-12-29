package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxIncidentText = 2000

func (s *Server) incidentRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/workspaces/{id}/incidents", s.listIncidents)
	auth("POST /api/v1/workspaces/{id}/incidents", s.openIncident)
	auth("GET /api/v1/incidents/{id}", s.getIncident)
	auth("PATCH /api/v1/incidents/{id}", s.updateIncident)
	auth("POST /api/v1/incidents/{id}/notes", s.addIncidentNote)
	auth("POST /api/v1/incidents/{id}/tasks", s.addIncidentTask)
	auth("PUT /api/v1/incidents/{id}/tasks/{task}", s.finishIncidentTask)
	auth("GET /api/v1/incidents/{id}/plans/{plan}", s.proposeResponse)
	auth("POST /api/v1/incidents/{id}/actions", s.respond)
	auth("POST /api/v1/incidents/{id}/actions/end", s.endResponse)
	auth("POST /api/v1/incidents/{id}/close", s.closeIncident)
	auth("POST /api/v1/incidents/{id}/reopen", s.reopenIncident)

	auth("GET /api/v1/workspaces/{id}/response-plans", s.listPlans)
	auth("POST /api/v1/workspaces/{id}/response-plans", s.createPlan)
	auth("GET /api/v1/response-plans/{id}", s.getPlan)
	auth("PUT /api/v1/response-plans/{id}", s.updatePlan)
	auth("DELETE /api/v1/response-plans/{id}", s.deletePlan)
}

// ---- Incidents ----

// listIncidents lists a workspace's open incidents, or with ?closed=true the
// closed ones, and with ?below=true those of the workspaces in it. What others
// share with them is in it too.
func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request, c *caller) {
	id, q := r.PathValue("id"), r.URL.Query()
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	tree := []string{id}
	if q.Get("below") == "true" {
		var err error
		if tree, err = s.db.Descendants(r.Context(), id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	list, err := s.db.Incidents(r.Context(), tree, q.Get("closed") != "true", limit)
	var shared []incidentRow
	if err == nil {
		shared, err = s.sharedIncidents(r.Context(), tree, q.Get("closed") != "true", limit)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]incidentRow, 0, len(list)+len(shared))
	for _, i := range list {
		out = append(out, incidentRow{Incident: i})
	}
	out = append(out, shared...)
	slices.SortStableFunc(out, func(a, b incidentRow) int { return b.CreatedAt.Compare(a.CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out[:min(len(out), limit)]})
}

// loadShared finds an incident that others share with the caller; f is nil if
// it is the caller's own, or they may not see it. When ok is false the answer
// is written.
func (s *Server) loadShared(w http.ResponseWriter, r *http.Request, c *caller) (i store.Incident, f *followed, ok bool) {
	i, err := s.db.GetIncident(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || err == nil && c.visibleWorkspace(i.WorkspaceID) {
		return i, nil, true
	}
	if err == nil {
		f, err = s.follows(r.Context(), c, i)
	}
	if err != nil {
		s.fail(w, r, err)
		return i, nil, false
	}
	return i, f, true
}

func (s *Server) loadIncident(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Incident, bool) {
	i, err := s.db.GetIncident(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(i.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "incident not found")
		return i, false
	} else if err != nil {
		s.fail(w, r, err)
		return i, false
	}
	if !c.can(i.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return i, false
	}
	return i, true
}

// incidentErr answers for an error of a change to an incident, and reports
// whether there was none.
func (s *Server) incidentErr(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "the incident is closed, or this is gone")
		return false
	}
	return s.valid(w, r, err)
}

type incidentInput struct {
	Title     *string            `json:"title"`
	Kind      *string            `json:"kind"`
	Severity  *string            `json:"severity"`
	Location  *string            `json:"location"`
	Lanes     *string            `json:"lanes"`
	Labels    *map[string]string `json:"labels"`
	Position  *[]float64         `json:"position"` // [latitude, longitude], or [] for none
	StartedAt *time.Time         `json:"startedAt"`
}

// into checks the input, puts it in i and says what changed.
func (in incidentInput) into(i *store.Incident, now time.Time) ([]string, error) {
	var changed []string
	text := func(what string, from *string, to *string, most int, required bool) error {
		if from == nil {
			return nil
		}
		v := strings.TrimSpace(*from)
		if len(v) > most || required && v == "" {
			return invalid("%s is text of at most %d characters%s", what, most, map[bool]string{true: ", and required"}[required])
		}
		if v != *to {
			if v == "" {
				changed = append(changed, what+" removed")
			} else {
				changed = append(changed, what+": "+v)
			}
			*to = v
		}
		return nil
	}
	if err := errors.Join(text("title", in.Title, &i.Title, 200, true), text("location", in.Location, &i.Location, 300, false), text("lanes", in.Lanes, &i.Lanes, 200, false)); err != nil {
		return nil, invalid("%v", err)
	}
	if in.Kind != nil && !engine.ValidIncidentKind(*in.Kind) {
		return nil, invalid("kind is a word like crash or stopped-vehicle: lower-case letters, digits and -")
	}
	if in.Severity != nil && !slices.Contains(engine.Severities, *in.Severity) {
		return nil, invalid("severity is minor, intermediate or major")
	}
	_ = text("kind", in.Kind, &i.Kind, 40, true)
	_ = text("severity", in.Severity, &i.Severity, 40, true)
	if in.Labels != nil {
		if msg := validLabels(*in.Labels); msg != "" {
			return nil, invalid("%s", msg)
		}
		if !sameJSON(*in.Labels, i.Labels) {
			i.Labels = *in.Labels
			changed = append(changed, "labels")
		}
	}
	if in.Position != nil {
		var lat, lon *float64
		if p := *in.Position; len(p) == 2 && p[0] >= -90 && p[0] <= 90 && p[1] >= -180 && p[1] <= 180 {
			lat, lon = &p[0], &p[1]
		} else if len(p) != 0 {
			return nil, invalid("position is [latitude, longitude], or [] for none")
		}
		if !sameJSON([]*float64{lat, lon}, []*float64{i.Lat, i.Lon}) {
			i.Lat, i.Lon = lat, lon
			changed = append(changed, "position")
		}
	}
	if in.StartedAt != nil && !in.StartedAt.Equal(i.StartedAt) {
		if in.StartedAt.After(now.Add(time.Minute)) || now.Sub(*in.StartedAt) > 366*24*time.Hour {
			return nil, invalid("startedAt must be a time in the last year")
		}
		i.StartedAt = *in.StartedAt
		changed = append(changed, "first known at "+clockText(i.StartedAt))
	}
	return changed, nil
}

func clockText(t time.Time) string { return t.UTC().Format("Jan 2 15:04 UTC") }

// openIncident opens an incident, by hand, at a device or asset, or from an
// alarm, which fill in what is not given.
func (s *Server) openIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ctx, now := r.PathValue("id"), r.Context(), s.now().UTC()
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		incidentInput
		ResourceID string `json:"resourceId"`
		AlarmID    string `json:"alarmId"`
	}
	if !decode(w, r, &in) {
		return
	}
	i := store.Incident{WorkspaceID: ws, Kind: "other", Severity: engine.Severities[0], CreatedAt: now, StartedAt: now, CreatedBy: c.user.Email, Labels: map[string]string{}}
	if in.AlarmID != "" {
		a, err := s.db.GetAlarm(ctx, in.AlarmID)
		var tree []string
		if err == nil {
			tree, err = s.db.Descendants(ctx, ws)
		}
		if errors.Is(err, store.ErrNotFound) || err == nil && !slices.Contains(tree, a.WorkspaceID) {
			writeError(w, http.StatusBadRequest, "no such alarm in this workspace")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		i.AlarmID, i.StartedAt, i.Title = &a.ID, a.RaisedAt, a.RuleName
		in.ResourceID = cmp.Or(in.ResourceID, a.ResourceID)
	}
	if in.ResourceID != "" {
		if err := s.placeAt(ctx, c, &i, in.ResourceID); !s.valid(w, r, err) {
			return
		}
	}
	if _, err := in.into(&i, now); !s.valid(w, r, err) {
		return
	}
	if i.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	out, err := s.db.CreateIncident(ctx, i)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this alarm has an open incident already")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "incident.open", "incident:"+out.ID, nil, map[string]any{"number": out.Number, "title": out.Title, "kind": out.Kind})
	writeJSON(w, http.StatusCreated, out)
}

// placeAt says that an incident is where a device or asset is.
func (s *Server) placeAt(ctx context.Context, c *caller, i *store.Incident, id string) error {
	res, err := s.db.GetResource(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return invalid("no such device or asset")
	} else if err != nil {
		return err
	}
	if d, err := s.decide(ctx, c, res, access.PermView, ""); err != nil {
		return err
	} else if !d.Allowed || res.Kind != model.KindDevice && res.Kind != model.KindAsset {
		return invalid("no such device or asset")
	}
	i.ResourceID, i.ResourceName, i.Location = &res.ID, res.Name, res.Name
	for k, v := range res.Labels {
		if k != "kind" { // what it is, not where
			i.Labels[k] = v
		}
	}
	attrs, err := s.readableAttributes(ctx, c, res)
	if err != nil {
		return err
	}
	notes, streams := map[string]store.Attribute{}, map[string]store.Point{}
	for _, a := range attrs {
		notes[a.Scope+"/"+a.Key] = a
	}
	latest, err := s.db.LatestOf(ctx, []string{res.ID}, overview.PositionStreams)
	if err != nil {
		return err
	}
	for k, p := range latest[res.ID] {
		streams[k] = store.Point{TS: p.TS, Value: p.Value()}
	}
	if at := overview.PlaceOf(streams, notes); at != nil {
		i.Lat, i.Lon = &at.Lat, &at.Lon
	}
	return nil
}

// actionView is an action as the caller sees it.
type actionView struct {
	store.IncidentAction
	Active bool `json:"active"` // the device still does it, and it can be taken back
	// Showing is whether a sign shows the message, once it has reported.
	Showing *bool `json:"showing,omitempty"`
}

func (s *Server) actionViews(ctx context.Context, list []store.IncidentAction) ([]actionView, error) {
	ids := []string{}
	for _, a := range list {
		if a.DeviceID != nil {
			ids = append(ids, *a.DeviceID)
		}
	}
	latest, err := s.db.LatestOf(ctx, ids, []string{"message"})
	if err != nil {
		return nil, err
	}
	out := make([]actionView, len(list))
	for i, a := range list {
		v := actionView{IncidentAction: a, Active: a.EndedAt == nil && a.Undo != nil}
		if v.Active && a.DeviceID != nil && a.Sent != nil {
			sent := *a.Sent
			if a.Renewals > 0 {
				// It has shown before: do not wait for a report on this one.
				sent.Status, sent.DoneAt = "succeeded", &a.CreatedAt
			}
			if on, known := showing(store.Approval{Command: a.Command, SentParams: a.Params, Commands: []store.ApprovalCommand{sent}}, latest)[*a.DeviceID]; known {
				v.Showing = &on
			}
		}
		out[i] = v
	}
	return out, nil
}

// planView is a plan offered for an incident.
type planView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	About     string `json:"about,omitempty"`
	Suggested bool   `json:"suggested"`
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	if i, f, ok := s.loadShared(w, r, c); !ok {
		return
	} else if f != nil {
		s.getSharedIncident(w, r, i, f)
		return
	}
	i, ok := s.loadIncident(w, r, c, "viewer")
	if !ok {
		return
	}
	ctx := r.Context()
	out := struct {
		store.Incident
		CanEdit bool                  `json:"canEdit"`
		Actions []actionView          `json:"actions"`
		Tasks   []store.IncidentTask  `json:"tasks"`
		Log     []store.IncidentEntry `json:"log"`
		Plans   []planView            `json:"plans"`
		Alarm   *store.Alarm          `json:"alarm,omitempty"`
		Shares  []store.IncidentShare `json:"shares"`
	}{Incident: i, CanEdit: c.can(i.WorkspaceID, "editor"), Plans: []planView{}}
	actions, err := s.db.IncidentActions(ctx, i.ID)
	if err == nil {
		out.Actions, err = s.actionViews(ctx, actions)
	}
	if err == nil {
		out.Tasks, err = s.db.IncidentTasks(ctx, i.ID)
	}
	if err == nil {
		out.Log, err = s.db.IncidentLog(ctx, i.ID)
	}
	if err == nil {
		out.Shares, err = s.db.SharesOfIncident(ctx, i.ID)
	}
	if err == nil && i.AlarmID != nil {
		var a store.Alarm
		if a, err = s.db.GetAlarm(ctx, *i.AlarmID); err == nil {
			out.Alarm = &a
		} else if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
	}
	var plans []store.ResponsePlan
	if err == nil && i.ClosedAt == nil {
		plans, err = s.db.ResponsePlans(ctx, c.chain(i.WorkspaceID))
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, p := range plans {
		if spec, err := engine.DecodePlan(p.Spec); err == nil && p.Enabled {
			out.Plans = append(out.Plans, planView{ID: p.ID, Name: p.Name, About: spec.About, Suggested: spec.Fits(i)})
		}
	}
	out.Tasks, out.Log, out.Shares = nonNil(out.Tasks), nonNil(out.Log), nonNil(out.Shares)
	writeJSON(w, http.StatusOK, out)
}

// updateIncident corrects the details, and notes or corrects the times that
// something was reached. A null time takes it back.
func (s *Server) updateIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		incidentInput
		Times map[string]*time.Time `json:"times"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.now().UTC()
	detail := map[string]any{}
	out, err := s.db.ChangeIncident(r.Context(), i.ID, c.user.Email, now, func(i *store.Incident) ([]store.IncidentEntry, error) {
		var log []store.IncidentEntry
		changed, err := in.into(i, now)
		if err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			detail["changed"] = changed
			log = append(log, store.IncidentEntry{Kind: store.LogChange, Text: "Changed " + strings.Join(changed, "; ")})
		}
		steps := []struct {
			name, text string
			at         **time.Time
		}{{"confirmed", "Confirmed", &i.ConfirmedAt}, {"responded", "Responders on scene", &i.RespondedAt},
			{"lanesOpen", "All lanes open", &i.LanesOpenAt}, {"cleared", "Scene cleared", &i.ClearedAt}}
		for name := range in.Times {
			if name != "confirmed" && name != "responded" && name != "lanesOpen" && name != "cleared" {
				return nil, invalid("times has confirmed, responded, lanesOpen and cleared")
			}
		}
		for _, st := range steps {
			at, given := in.Times[st.name]
			if given {
				if at == nil {
					if *st.at != nil {
						log = append(log, store.IncidentEntry{Kind: store.LogStatus, Text: "Taken back: " + st.text})
					}
				} else {
					if at.After(now.Add(time.Minute)) {
						return nil, invalid("%s: the time is still to come", st.text)
					}
					text := st.text
					if d := now.Sub(*at); d > time.Minute || *st.at != nil {
						text += " at " + clockText(*at)
					}
					log = append(log, store.IncidentEntry{Kind: store.LogStatus, Text: text})
				}
				*st.at = at
				detail[st.name] = at
			}
			if *st.at != nil && (*st.at).Before(i.StartedAt) {
				return nil, invalid("%s is before the incident was first known", st.text)
			}
		}
		return log, nil
	})
	if !s.incidentErr(w, r, err) {
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.update", "incident:"+i.ID, nil, detail)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addIncidentNote(w http.ResponseWriter, r *http.Request, c *caller) {
	if i, f, ok := s.loadShared(w, r, c); !ok {
		return
	} else if f != nil {
		s.noteAsPartner(w, r, c, i, f)
		return
	}
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	if text, shared, ok := s.noteInput(w, r); ok {
		s.addNote(w, r, i, store.IncidentEntry{By: c.user.Email, Text: text, Shared: shared})
	}
}

// noteInput reads a note. It stays inside the workspace unless shared is set.
func (s *Server) noteInput(w http.ResponseWriter, r *http.Request) (text string, shared, ok bool) {
	var in struct {
		Text   string `json:"text"`
		Shared bool   `json:"shared"`
	}
	if !decode(w, r, &in) {
		return "", false, false
	}
	if in.Text = strings.TrimSpace(in.Text); in.Text == "" || len(in.Text) > maxIncidentText {
		writeError(w, http.StatusBadRequest, "text is required (max 2000 characters)")
		return "", false, false
	}
	return in.Text, in.Shared, true
}

func (s *Server) addNote(w http.ResponseWriter, r *http.Request, i store.Incident, e store.IncidentEntry) {
	e.At = s.now().UTC()
	if err := s.db.AddNote(r.Context(), i.ID, e); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addIncidentTask(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		Title   string              `json:"title"`
		Contact *engine.PlanContact `json:"contact"`
	}
	if !decode(w, r, &in) {
		return
	}
	t := store.IncidentTask{Title: strings.TrimSpace(in.Title)}
	if in.Contact != nil {
		if err := in.Contact.Check(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		t = callTask("", *in.Contact)
	}
	if t.Title == "" || len(t.Title) > 300 {
		writeError(w, http.StatusBadRequest, "title is required (max 300 characters)")
		return
	}
	if s.incidentErr(w, r, s.db.AddTask(r.Context(), i.ID, t)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func callTask(plan string, c engine.PlanContact) store.IncidentTask {
	raw, _ := json.Marshal(c)
	return store.IncidentTask{PlanName: plan, Title: c.Name, Contact: raw}
}

func (s *Server) finishIncidentTask(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		Done   bool   `json:"done"`
		Result string `json:"result"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Result = strings.TrimSpace(in.Result); len(in.Result) > 500 {
		writeError(w, http.StatusBadRequest, "result is at most 500 characters")
		return
	}
	if s.incidentErr(w, r, s.db.FinishTask(r.Context(), i.ID, r.PathValue("task"), in.Done, in.Result, c.user.Email, s.now().UTC())) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---- Responding ----

// around is what a plan reaches from an incident: the devices of its
// workspace and those in it, and what others share with it, as far as the
// caller may see them.
type around struct {
	s      *Server
	c      *caller
	gate   *streamGate
	tree   []string
	shared []string
}

func (s *Server) surroundings(ctx context.Context, c *caller, i store.Incident) (*around, error) {
	a := &around{s: s, c: c, gate: s.gate(c)}
	var err error
	if a.tree, err = s.db.Descendants(ctx, i.WorkspaceID); err != nil {
		return nil, err
	}
	chain := c.chain(i.WorkspaceID)
	grants, err := s.db.GrantsFor(ctx, access.Principal{UserID: c.user.ID, Workspaces: chain, Editors: chain}, "", s.now())
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	if err := s.granted(ctx, grants, model.KindDevice, ids); err != nil {
		return nil, err
	}
	for id := range ids {
		a.shared = append(a.shared, id)
	}
	return a, nil
}

func (a *around) Device(ctx context.Context, id string) (*model.Resource, error) {
	d, err := a.s.db.GetResource(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if d.Kind != model.KindDevice || !slices.Contains(a.tree, d.OwnerWorkspace) && !slices.Contains(a.shared, d.ID) {
		return nil, nil
	}
	if ok, err := a.gate.decide(ctx, access.Request{Resource: d, Permission: access.PermView}); err != nil || !ok.Allowed {
		return nil, err
	}
	return &d, nil
}

func (a *around) Devices(ctx context.Context, labels map[string]string) ([]model.Resource, error) {
	list, err := a.s.db.ListDevices(ctx, store.DeviceFilter{Workspaces: a.tree, IDs: a.shared, Labels: labels, Max: maxListed})
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, d := range list {
		ok, err := a.gate.decide(ctx, access.Request{Resource: d, Permission: access.PermView})
		if err != nil {
			return nil, err
		}
		if ok.Allowed {
			out = append(out, d)
		}
	}
	return out, nil
}

func (a *around) Attributes(ctx context.Context, d model.Resource) ([]store.Attribute, error) {
	return a.s.readableAttributes(ctx, a.c, d)
}

// proposal is what a plan would send to one device.
type proposal struct {
	engine.ProposedAction
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	// InUse is set when another incident uses the device, which this would
	// replace.
	InUse *store.HoldIncident `json:"inUse,omitempty"`
	Shows string              `json:"shows,omitempty"` // what a sign shows now
}

// loadPlanFor returns a plan of the incident's workspace or its parents.
func (s *Server) loadPlanFor(ctx context.Context, c *caller, i store.Incident, id string) (store.ResponsePlan, engine.PlanSpec, error) {
	p, err := s.db.GetResponsePlan(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && !slices.Contains(c.chain(i.WorkspaceID), p.WorkspaceID) {
		return p, engine.PlanSpec{}, invalid("no such response plan")
	} else if err != nil {
		return p, engine.PlanSpec{}, err
	}
	spec, err := engine.DecodePlan(p.Spec)
	return p, spec, err
}

// proposeResponse works out what a plan would do for an incident. Nothing is
// sent.
func (s *Server) proposeResponse(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	ctx := r.Context()
	p, spec, err := s.loadPlanFor(ctx, c, i, r.PathValue("plan"))
	if !s.valid(w, r, err) {
		return
	}
	near, err := s.surroundings(ctx, c, i)
	var list []engine.ProposedAction
	if err == nil {
		list, err = spec.Propose(ctx, i, near)
	}
	if !s.valid(w, r, err) {
		return
	}
	var ids []string
	for _, a := range list {
		if a.Device != nil {
			ids = append(ids, a.Device.ID)
		}
	}
	holds, err := s.db.Holds(ctx, ids, s.now())
	var latest map[string]map[string]store.RawPoint
	if err == nil {
		latest, err = s.db.LatestOf(ctx, ids, []string{"message"})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]proposal, len(list))
	for n, a := range list {
		out[n].ProposedAction = a
		if a.Device == nil {
			continue
		}
		q := &out[n]
		q.DeviceID, q.DeviceName = a.Device.ID, a.Device.Name
		if d, err := s.decide(ctx, c, *a.Device, access.PermCommand, ""); err != nil {
			s.fail(w, r, err)
			return
		} else if !d.Allowed {
			q.Problem = "you may not send commands to it"
			continue
		}
		if q.Problem == "" {
			if q.Problem, err = s.db.Blocked(ctx, a.Device.ID, a.Command, a.Params); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if h := holds[a.Device.ID].Incident; h != nil && h.ID != i.ID {
			q.InUse = c.seen(h)
		}
		if _, sign := signMessage(a.Command, a.Params); sign {
			if d, err := s.decide(ctx, c, *a.Device, access.PermReadData, "message"); err == nil && d.Allowed {
				q.Shows, _ = latest[a.Device.ID]["message"].Value().(string)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": p.Name, "about": spec.About, "actions": out, "tasks": nonNil(spec.Tasks), "contacts": nonNil(spec.Contacts)})
}

type actionInput struct {
	Title    string          `json:"title"`
	DeviceID string          `json:"deviceId"`
	Command  string          `json:"command"`
	Params   json.RawMessage `json:"params"`
	Undo     json.RawMessage `json:"undo"`
	TTL      string          `json:"ttl"`
}

// respond sends commands for an incident, in the caller's name: those of a
// plan as they saw or changed them, or their own. With planId the plan's tasks
// and calls are added too.
func (s *Server) respond(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		PlanID  string        `json:"planId"`
		Actions []actionInput `json:"actions"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if len(in.Actions) > 500 || len(in.Actions) == 0 && in.PlanID == "" {
		writeError(w, http.StatusBadRequest, "give a planId or 1 to 500 actions")
		return
	}
	res := store.Response{UserID: c.user.ID, User: c.user.Email}
	if in.PlanID != "" {
		p, spec, err := s.loadPlanFor(ctx, c, i, in.PlanID)
		var have []store.IncidentTask
		if err == nil {
			have, err = s.db.IncidentTasks(ctx, i.ID)
		}
		if !s.valid(w, r, err) {
			return
		}
		res.PlanName = p.Name
		// Not twice, when the plan is used again.
		add := func(t store.IncidentTask) {
			if !slices.ContainsFunc(have, func(h store.IncidentTask) bool { return h.PlanName == t.PlanName && h.Title == t.Title }) {
				res.Tasks = append(res.Tasks, t)
			}
		}
		for _, t := range spec.Tasks {
			add(store.IncidentTask{PlanName: p.Name, Title: t})
		}
		for _, x := range spec.Contacts {
			add(callTask(p.Name, x))
		}
	}
	owners := map[string]string{}
	for n, a := range in.Actions {
		act, owner, err := s.checkAction(ctx, c, a)
		var inv *store.InvalidError
		if errors.As(err, &inv) {
			err = invalid("action %d: %s", n+1, inv.Msg)
		}
		if !s.valid(w, r, err) {
			return
		}
		owners[a.DeviceID] = owner
		res.Actions = append(res.Actions, act)
	}
	if !s.incidentErr(w, r, s.db.Respond(ctx, i.ID, res, s.now().UTC())) {
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.respond", "incident:"+i.ID, nil, map[string]any{"plan": res.PlanName, "commands": len(res.Actions)})
	for _, a := range res.Actions {
		s.audit(r, c, owners[*a.DeviceID], "command.send", "device:"+*a.DeviceID, nil, map[string]any{"command": a.Command, "incident": i.ID})
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkAction validates one command of a response, and returns it with the
// workspace that owns the device.
func (s *Server) checkAction(ctx context.Context, c *caller, a actionInput) (store.IncidentAction, string, error) {
	out := store.IncidentAction{Title: strings.TrimSpace(a.Title), Command: strings.TrimSpace(a.Command), Params: a.Params}
	if out.Title == "" || len(out.Title) > 200 {
		return out, "", invalid("title is required (max 200 characters)")
	}
	d, err := s.db.GetResource(ctx, a.DeviceID)
	if errors.Is(err, store.ErrNotFound) || err == nil && d.Kind != model.KindDevice {
		return out, "", invalid("no such device")
	} else if err != nil {
		return out, "", err
	}
	if ok, err := s.decide(ctx, c, d, access.PermCommand, ""); err != nil {
		return out, "", err
	} else if !ok.Allowed {
		if v, _ := s.decide(ctx, c, d, access.PermView, ""); !v.Allowed {
			return out, "", invalid("no such device")
		}
		return out, "", invalid("you may not send commands to %s", d.Name)
	}
	if out.TTL, err = s.checkCommand(ctx, d, out.Command, a.Params, a.TTL); err != nil {
		return out, "", err
	}
	if len(a.Undo) > 0 && string(a.Undo) != "null" {
		if _, err := s.checkCommand(ctx, d, out.Command, a.Undo, ""); err != nil {
			return out, "", invalid("undo: %v", err)
		}
		out.Undo = a.Undo
	}
	var p map[string]any
	if len(a.Params) == 0 || json.Unmarshal(a.Params, &p) != nil || p == nil {
		p, out.Params = map[string]any{}, json.RawMessage(`{}`)
	}
	if m, sign := signMessage(out.Command, out.Params); sign {
		// Said, so that taking it back has the same.
		if _, given := m["priority"]; !given && len(m) > 0 {
			m["priority"] = personPriority
			p["value"] = m
			if out.Params, err = json.Marshal(p); err != nil {
				return out, "", err
			}
		}
	} else if out.Command == "write" && p["stream"] == "pattern" && p["value"] != nil && out.Undo == nil {
		out.Undo = json.RawMessage(`{"stream":"pattern","value":null}`) // back to the signal's own schedule
	}
	out.DeviceID, out.DeviceName = &d.ID, d.Name
	return out, d.OwnerWorkspace, nil
}

// mayEnd reports whether the caller may take back the actions with the IDs,
// or all when ids is nil: whoever may command the devices.
func (s *Server) mayEnd(w http.ResponseWriter, r *http.Request, c *caller, incident string, ids []string) bool {
	list, err := s.db.IncidentActions(r.Context(), incident)
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	seen := map[string]bool{}
	for _, a := range list {
		if a.EndedAt != nil || a.Undo == nil || a.DeviceID == nil || ids != nil && !slices.Contains(ids, a.ID) {
			continue
		}
		ok, err := s.mayDecide(r.Context(), c, store.Approval{Targets: []store.ApprovalTarget{{ID: *a.DeviceID}}}, seen)
		if err != nil {
			s.fail(w, r, err)
			return false
		}
		if !ok {
			writeError(w, http.StatusForbidden, "you may not send commands to "+a.DeviceName+", which this incident uses")
			return false
		}
	}
	return true
}

// endResponse takes back what the incident did to devices: the actions in
// ids, or all without any.
func (s *Server) endResponse(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		IDs    []string `json:"ids"`
		Reason string   `json:"reason"`
	}
	if !decode(w, r, &in) || !checkReason(w, &in.Reason) || !s.mayEnd(w, r, c, i.ID, in.IDs) {
		return
	}
	list, err := s.db.EndActions(r.Context(), i.ID, in.IDs, c.user.Email, c.user.ID, in.Reason, s.now().UTC())
	if !s.incidentErr(w, r, err) {
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.end-actions", "incident:"+i.ID, nil, map[string]any{"count": len(list), "reason": in.Reason})
	s.auditEnded(r, c, i, list)
	writeJSON(w, http.StatusOK, map[string]any{"ended": len(list)})
}

func (s *Server) auditEnded(r *http.Request, c *caller, i store.Incident, list []store.IncidentAction) {
	for _, a := range list {
		if a.DeviceID == nil {
			continue
		}
		if d, err := s.db.GetResource(r.Context(), *a.DeviceID); err == nil {
			s.audit(r, c, d.OwnerWorkspace, "command.send", "device:"+d.ID, nil, map[string]any{"command": a.Command, "incident": i.ID, "undo": true})
		}
	}
}

func (s *Server) closeIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		Outcome string `json:"outcome"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Outcome, in.Note = cmp.Or(in.Outcome, store.OutcomeResolved), strings.TrimSpace(in.Note)
	if !slices.Contains([]string{store.OutcomeResolved, store.OutcomeFalseAlarm, store.OutcomeDuplicate}, in.Outcome) || len(in.Note) > maxIncidentText {
		writeError(w, http.StatusBadRequest, "outcome is resolved, false-alarm or duplicate; note is at most 2000 characters")
		return
	}
	if !s.mayEnd(w, r, c, i.ID, nil) {
		return
	}
	out, ended, err := s.db.CloseIncident(r.Context(), i.ID, in.Outcome, in.Note, c.user.Email, c.user.ID, s.now().UTC())
	if !s.incidentErr(w, r, err) {
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.close", "incident:"+i.ID, nil, map[string]any{"outcome": in.Outcome})
	s.auditEnded(r, c, i, ended)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) reopenIncident(w http.ResponseWriter, r *http.Request, c *caller) {
	i, ok := s.loadIncident(w, r, c, "editor")
	if !ok {
		return
	}
	out, err := s.db.ReopenIncident(r.Context(), i.ID, c.user.Email, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "the incident is open")
		return
	} else if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "its alarm has another open incident")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, i.WorkspaceID, "incident.reopen", "incident:"+i.ID, nil, map[string]any{})
	writeJSON(w, http.StatusOK, out)
}

// ---- Response plans ----

// checkPlan validates a plan's spec and returns it normalized.
func (s *Server) checkPlan(ctx context.Context, ws string, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > 256<<10 {
		return nil, invalid("spec is required (256 KiB max)")
	}
	p, err := engine.DecodePlan(raw)
	if err != nil {
		return nil, invalid("%v", err)
	}
	for n, a := range p.Actions {
		if a.To.ResourceID == "" {
			continue
		}
		if err := s.eng.CheckScope(ctx, ws, a.To.ResourceID); err != nil {
			return nil, prefixInvalid(fmt.Sprintf("action %d", n+1), err)
		}
	}
	return json.Marshal(p)
}

// listPlans lists the plans of a workspace, and with ?above=true also those of
// its parents, which its incidents may use.
func (s *Server) listPlans(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	in := []string{ws}
	if r.URL.Query().Get("above") == "true" {
		in = c.chain(ws)
	}
	list, err := s.db.ResponsePlans(r.Context(), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) loadPlan(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.ResponsePlan, bool) {
	p, err := s.db.GetResponsePlan(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(p.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "response plan not found")
		return p, false
	} else if err != nil {
		s.fail(w, r, err)
		return p, false
	}
	if !c.can(p.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return p, false
	}
	return p, true
}

func (s *Server) getPlan(w http.ResponseWriter, r *http.Request, c *caller) {
	if p, ok := s.loadPlan(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, p)
	}
}

func (s *Server) createPlan(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	s.savePlan(w, r, c, store.ResponsePlan{WorkspaceID: ws}, "create", s.db.CreateResponsePlan)
}

func (s *Server) updatePlan(w http.ResponseWriter, r *http.Request, c *caller) {
	if p, ok := s.loadPlan(w, r, c, "editor"); ok {
		s.savePlan(w, r, c, p, "update", s.db.UpdateResponsePlan)
	}
}

func (s *Server) savePlan(w http.ResponseWriter, r *http.Request, c *caller, p store.ResponsePlan, action string, save func(context.Context, store.ResponsePlan) (store.ResponsePlan, error)) {
	var in ruleInput
	if !decode(w, r, &in) || !checkName(w, &in) {
		return
	}
	spec, err := s.checkPlan(r.Context(), p.WorkspaceID, in.Spec)
	if !s.valid(w, r, err) {
		return
	}
	p.Name, p.Spec, p.Enabled = in.Name, spec, in.enabled()
	out, err := save(r.Context(), p)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a response plan with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, p.WorkspaceID, "response-plan."+action, "response-plan:"+out.ID, nil, map[string]any{"name": out.Name})
	code := http.StatusOK
	if action == "create" {
		code = http.StatusCreated
	}
	writeJSON(w, code, out)
}

func (s *Server) deletePlan(w http.ResponseWriter, r *http.Request, c *caller) {
	p, ok := s.loadPlan(w, r, c, "editor")
	if !ok {
		return
	}
	if err := s.db.DeleteResponsePlan(r.Context(), p.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, p.WorkspaceID, "response-plan.delete", "response-plan:"+p.ID, nil, map[string]any{"name": p.Name})
	w.WriteHeader(http.StatusNoContent)
}
