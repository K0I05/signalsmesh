package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) systemRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/systems", s.listSystems)
	auth("POST /api/v1/systems", s.createSystem)
	auth("GET /api/v1/systems/{id}", s.getSystem)
	auth("PUT /api/v1/systems/{id}", s.updateSystem)
	auth("DELETE /api/v1/systems/{id}", s.deleteSystem)
	auth("GET /api/v1/systems/{id}/warning", s.getWarning)
	auth("PUT /api/v1/systems/{id}/warning", s.setWarning)
	auth("PUT /api/v1/systems/{id}/warning/level", s.setWarningLevel)
	auth("POST /api/v1/systems/{id}/warning/try", s.tryWarning)
	auth("GET /api/v1/systems/{id}/events", s.systemEvents)
	auth("GET /api/v1/workspaces/{id}/system-templates", s.listSystemTemplates)
	auth("POST /api/v1/workspaces/{id}/system-templates", s.createSystemTemplate)
	auth("GET /api/v1/system-templates/{id}", s.getSystemTemplate)
	auth("PUT /api/v1/system-templates/{id}", s.updateSystemTemplate)
	auth("DELETE /api/v1/system-templates/{id}", s.deleteSystemTemplate)
	auth("GET /api/v1/system-templates/{id}/sites", s.listSites)
	auth("POST /api/v1/system-templates/{id}/systems", s.createSites)
	auth("GET /api/v1/workspaces/{id}/map-views", s.listMapViews)
	auth("POST /api/v1/workspaces/{id}/map-views", s.saveMapView)
	auth("DELETE /api/v1/map-views/{id}", s.deleteMapView)
}

type systemInput struct {
	WorkspaceID string            `json:"workspaceId"`
	Name        string            `json:"name"`
	Labels      map[string]string `json:"labels"`
	TemplateID  *string           `json:"templateId"` // or a design of its own in spec
	Spec        model.SystemSpec  `json:"spec"`
}

// checkSystem checks what a system would become, given the design of its
// template if it has one. The caller is an editor of its workspace.
func (s *Server) checkSystem(ctx context.Context, in *systemInput, design *model.SystemDesign) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return invalid("name is required (max 200 characters)")
	}
	for _, l := range []map[string]string{in.Labels, in.Spec.Site} {
		if msg := validLabels(l); msg != "" {
			return invalid("%s", msg)
		}
	}
	if (design == nil) == (in.Spec.Design == nil) {
		return invalid("a system has either a template or a design of its own")
	}
	if design == nil {
		if err := checkDesign(in.Spec.Design); err != nil {
			return err
		}
		design = in.Spec.Design
	}
	if err := in.Spec.Validate(*design); err != nil {
		return invalid("%v", err)
	}
	var ids []string
	for _, list := range in.Spec.Members {
		ids = append(ids, list...)
	}
	if in.Spec.Warning != nil {
		_ = in.Spec.Warning.EachDevice(func(list []string) ([]string, error) {
			ids = append(ids, list...)
			return list, nil
		})
	}
	if len(ids) == 0 {
		return nil
	}
	tree, err := s.db.Descendants(ctx, in.WorkspaceID)
	if err != nil {
		return err
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	found := 0
	for _, kind := range []model.Kind{model.KindDevice, model.KindAsset} {
		list, err := s.db.ListDevices(ctx, store.DeviceFilter{Kind: kind, Workspaces: tree, Only: ids})
		if err != nil {
			return err
		}
		found += len(list)
	}
	if found != len(ids) {
		return invalid("the equipment of a system is in its workspace or in one inside it")
	}
	return nil
}

func checkDesign(d *model.SystemDesign) error {
	if err := d.Validate(); err != nil {
		return invalid("%v", err)
	}
	for _, p := range d.Parts {
		if msg := validLabels(p.Labels); msg != "" {
			return invalid("%s", msg)
		}
	}
	return nil
}

// designFor returns the design of the template a system would follow, nil if
// it follows none.
func (s *Server) designFor(ctx context.Context, c *caller, in systemInput) (*model.SystemDesign, error) {
	if in.TemplateID == nil {
		return nil, nil
	}
	t, err := s.db.GetSystemTemplate(ctx, *in.TemplateID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !slices.Contains(c.chain(in.WorkspaceID), t.OwnerWorkspace) {
		return nil, invalid("the template must belong to the system's workspace or a parent of it")
	}
	return &t.Design, err
}

// systemRow is a system in a list.
type systemRow struct {
	model.Resource
	Type       string          `json:"type"`
	TemplateID *string         `json:"templateId,omitempty"`
	Access     string          `json:"access"`
	Status     overview.Status `json:"status"`
	Level      string          `json:"level,omitempty"`
	Label      string          `json:"label,omitempty"`
	StateAt    *time.Time      `json:"stateAt,omitempty"`
	Equipment  int             `json:"equipment"`
	Alarms     int             `json:"alarms"`
	Silent     int             `json:"silent"`
	Since      *time.Time      `json:"since,omitempty"`
	Lat        *float64        `json:"lat,omitempty"`
	Lon        *float64        `json:"lon,omitempty"`
}

func rowOf(y overview.ShownSystem) systemRow {
	row := systemRow{Resource: y.Resource, Type: y.Design.Type, Access: "owner", Status: y.Status}
	if y.Shared {
		row.Access = "shared"
	} else {
		row.TemplateID = y.TemplateID
	}
	if !y.Told {
		return row
	}
	row.Level, row.Label, row.Equipment, row.Alarms, row.Silent = y.Level, y.Label, len(y.Members()), y.Alarms, y.Silent
	if !y.StateAt.IsZero() {
		row.StateAt = &y.StateAt
	}
	if !y.Since.IsZero() {
		row.Since = &y.Since
	}
	if p := y.Place(); p != nil {
		row.Lat, row.Lon = &p.Lat, &p.Lon
	}
	return row
}

// listSystems lists systems with how they do, with the filters of the map.
func (s *Server) listSystems(w http.ResponseWriter, r *http.Request, c *caller) {
	view, _, _, _, ok := s.look(w, r, c)
	if !ok {
		return
	}
	out := make([]systemRow, 0, len(view.Systems))
	for _, y := range view.Systems {
		out = append(out, rowOf(y))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) createSystem(w http.ResponseWriter, r *http.Request, c *caller) {
	var in systemInput
	if !decode(w, r, &in) {
		return
	}
	if !c.can(in.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	design, err := s.designFor(r.Context(), c, in)
	if err == nil {
		err = s.checkSystem(r.Context(), &in, design)
	}
	if !s.valid(w, r, err) {
		return
	}
	y, err := s.db.CreateSystem(r.Context(), model.System{
		Resource: model.Resource{OwnerWorkspace: in.WorkspaceID, Name: in.Name, Labels: in.Labels}, TemplateID: in.TemplateID, Spec: in.Spec,
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a system with that name already exists in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, y.OwnerWorkspace, "system.create", "system:"+y.ID, nil, nil)
	writeJSON(w, http.StatusCreated, y)
}

// loadSystem returns a system the caller may see, and whether they may edit
// it. What a system is made of is only for editors of its workspace, not for
// those it is shared with.
func (s *Server) loadSystem(w http.ResponseWriter, r *http.Request, c *caller, edit bool) (model.System, bool) {
	y, err := s.db.GetSystem(r.Context(), r.PathValue("id"))
	var d access.Decision
	if err == nil {
		if d, err = s.decide(r.Context(), c, y.Resource, access.PermView, ""); err == nil && !d.Allowed {
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "system not found")
		return y, false
	} else if err != nil {
		s.fail(w, r, err)
		return y, false
	}
	if edit && !c.can(y.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return y, false
	}
	return y, true
}

func (s *Server) updateSystem(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadSystem(w, r, c, true)
	if !ok {
		return
	}
	var in systemInput
	if !decode(w, r, &in) {
		return
	}
	if in.WorkspaceID != "" && in.WorkspaceID != y.OwnerWorkspace {
		writeError(w, http.StatusBadRequest, "a system stays in its workspace")
		return
	}
	in.WorkspaceID = y.OwnerWorkspace
	// The warning has a page of its own and stays as it is.
	in.Spec.Warning, in.Spec.WarningMode = y.Spec.Warning, y.Spec.WarningMode
	design, err := s.designFor(r.Context(), c, in)
	if err == nil {
		err = s.checkSystem(r.Context(), &in, design)
	}
	if !s.valid(w, r, err) {
		return
	}
	y.Name, y.Labels, y.TemplateID, y.Spec = in.Name, in.Labels, in.TemplateID, in.Spec
	out, err := s.db.UpdateSystem(r.Context(), y)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a system with that name already exists in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, y.OwnerWorkspace, "system.update", "system:"+y.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteSystem(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadSystem(w, r, c, true)
	if !ok {
		return
	}
	// What its warning put on signs comes down first.
	if err := s.eng.StopWarning(r.Context(), y.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.DeleteResource(r.Context(), y.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, y.OwnerWorkspace, "system.delete", "system:"+y.ID, nil, map[string]any{"name": y.Name})
	w.WriteHeader(http.StatusNoContent)
}

// systemItem is a device or asset of a system, with its readings.
type systemItem struct {
	ID          string                 `json:"id"`
	Kind        model.Kind             `json:"kind"`
	Name        string                 `json:"name"`
	WorkspaceID string                 `json:"workspaceId"`
	Type        string                 `json:"type,omitempty"`
	Status      overview.Status        `json:"status"`
	Level       string                 `json:"level,omitempty"`
	Label       string                 `json:"label,omitempty"`
	LastSeen    *time.Time             `json:"lastSeen,omitempty"`
	Alarms      int                    `json:"alarms,omitempty"`
	Streams     map[string]store.Point `json:"streams"`
	// Settings are the values in use, by the key of the setting.
	Settings map[string]any `json:"settings,omitempty"`
}

type systemPart struct {
	model.SystemPart
	Count    int                     `json:"count"`
	Statuses map[overview.Status]int `json:"statuses"`
	Items    []systemItem            `json:"items"` // the most urgent first when there are more than one answer holds
}

type systemAlarm struct {
	store.OpenAlarm
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
}

// maxInPart is how much equipment of a part one answer holds.
const maxInPart = 100

// getSystem returns a system with its equipment, their readings and open
// alarms, with ?at= as they were at that time.
func (s *Server) getSystem(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadSystem(w, r, c, false)
	if !ok {
		return
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	past := !at.IsZero()
	ctx := r.Context()
	rights, _, err := s.rights(ctx, c, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var seen *overview.System
	var index *overview.Index
	for range 2 { // another server may just have made it
		if past {
			index, err = s.lookBack(ctx, c, at, []string{y.OwnerWorkspace})
		} else {
			index, err = s.lookout.get(ctx, s)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if seen = index.System(y.ID); seen != nil {
			break
		}
		s.lookout.forget()
	}
	if past {
		rights = rights.At(at)
	}
	var shown overview.ShownSystem
	if seen != nil {
		shown, ok = seen.SystemFor(rights)
	}
	if seen == nil || !ok {
		writeError(w, http.StatusNotFound, "system not found")
		return
	}
	out := struct {
		systemRow
		Spec         *model.SystemSpec   `json:"spec,omitempty"`
		Design       *model.SystemDesign `json:"design,omitempty"`
		TemplateName string              `json:"templateName,omitempty"`
		CanEdit      bool                `json:"canEdit"`
		Parts        []systemPart        `json:"parts"`
		Open         []systemAlarm       `json:"openAlarms"`
	}{systemRow: rowOf(shown), CanEdit: !past && c.can(y.OwnerWorkspace, "editor"), Parts: []systemPart{}, Open: []systemAlarm{}}
	if !shown.Told {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if !shown.Shared {
		out.Spec, out.Design = &y.Spec, &seen.Design
		if y.TemplateID != nil {
			if t, err := s.db.GetSystemTemplate(ctx, *y.TemplateID); err == nil {
				out.TemplateName = t.Name
			}
		}
	}
	var ids, streams, attrs []string
	resources := map[string]model.Resource{}
	alarmed := map[string]bool{}
	for i, p := range seen.Design.Parts {
		part := systemPart{SystemPart: p, Statuses: map[overview.Status]int{}, Items: []systemItem{}}
		all := slices.Clone(seen.Parts[i])
		if len(all) > maxInPart {
			slices.SortStableFunc(all, func(a, b *overview.Item) int {
				return slices.Index(overview.Statuses, b.Status) - slices.Index(overview.Statuses, a.Status)
			})
		}
		for _, it := range all {
			part.Count++
			v, ok := it.ItemFor(rights)
			if ok && v.Status != overview.Hidden {
				part.Statuses[v.Status]++
			} else {
				part.Statuses[it.Status]++
			}
			if !ok {
				continue // the share of a system does not show its equipment
			}
			if !alarmed[it.ID] {
				alarmed[it.ID] = true
				for _, a := range v.Alarms {
					out.Open = append(out.Open, systemAlarm{a, it.ID, it.Name})
				}
			}
			if len(part.Items) == maxInPart {
				continue
			}
			row := systemItem{ID: it.ID, Kind: it.Kind, Name: it.Name, WorkspaceID: it.OwnerWorkspace, Type: it.Type, Status: v.Status, Level: v.Level, Label: v.Label, Alarms: len(v.Alarms)}
			if !v.Seen.IsZero() {
				row.LastSeen = &v.Seen
			}
			ids, resources[it.ID] = append(ids, it.ID), it.Resource
			part.Items = append(part.Items, row)
		}
		for _, st := range p.Streams {
			if key, ok := strings.CutPrefix(st, model.AttrPrefix); ok {
				attrs = append(attrs, key)
			} else {
				streams = append(streams, st)
			}
		}
		out.Parts = append(out.Parts, part)
	}
	slices.SortFunc(out.Open, func(a, b systemAlarm) int { return b.RaisedAt.Compare(a.RaisedAt) })
	for _, set := range seen.Design.Settings {
		key, _, _ := strings.Cut(shownBy(set), ".")
		attrs = append(attrs, key, shownBy(set))
	}
	latest := map[string]map[string]store.Point{}
	if len(streams) > 0 {
		if past {
			latest, err = s.db.LatestThen(ctx, ids, streams, at)
		} else {
			latest, err = s.db.LatestMany(ctx, ids, streams)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	noted, err := s.db.AttributesOf(ctx, nonNil(ids), nonNil(attrs))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	gate := s.gate(c)
	for i := range out.Parts {
		p := &out.Parts[i]
		for j := range p.Items {
			it := &p.Items[j]
			res := resources[it.ID]
			all := map[string]store.Point{}
			for st, at := range latest[it.ID] {
				if ok, err := gate.allowed(ctx, res, st, at.TS); err != nil {
					s.fail(w, r, err)
					return
				} else if ok {
					all[st] = at
				}
			}
			if err := gate.addAttributes(ctx, res, attrs, noted[it.ID], all); err != nil {
				s.fail(w, r, err)
				return
			}
			it.Streams = map[string]store.Point{}
			for _, st := range p.Streams {
				if at, ok := all[st]; ok {
					it.Streams[st] = at
				}
			}
			for _, set := range seen.Design.Settings {
				if set.Part != p.Key {
					continue
				}
				if v := inUse(all, shownBy(set)); v != nil {
					if it.Settings == nil {
						it.Settings = map[string]any{}
					}
					it.Settings[set.Key] = v
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func shownBy(set model.SystemSetting) string {
	if set.Shown != "" {
		return set.Shown
	}
	return set.Key
}

// inUse finds a value in an attribute, like threshold in wind.settings.threshold.
func inUse(points map[string]store.Point, path string) any {
	read := func(key string) (v any, ok bool) {
		p, ok := points[model.AttrPrefix+key]
		if !ok {
			return nil, false
		}
		raw, _ := p.Value.(json.RawMessage)
		return v, json.Unmarshal(raw, &v) == nil
	}
	if v, ok := read(path); ok {
		return v
	}
	steps := strings.Split(path, ".")
	v, _ := read(steps[0])
	for _, step := range steps[1:] {
		m, _ := v.(map[string]any)
		v = m[step]
	}
	return v
}

// systemEvents returns what happened with the equipment of a system, the
// newest first. The log is for people of the workspace.
func (s *Server) systemEvents(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadSystem(w, r, c, false)
	if !ok {
		return
	}
	out := []store.LogLine{}
	if !c.visibleWorkspace(y.OwnerWorkspace) {
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
		return
	}
	index, err := s.lookout.get(r.Context(), s)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if seen := index.System(y.ID); seen != nil && len(seen.Members()) > 0 {
		now := s.now().UTC()
		q := store.LogQuery{From: now.Add(-7 * 24 * time.Hour), To: now.Add(time.Minute), Limit: 50}
		for _, it := range seen.Members() {
			q.Devices = append(q.Devices, it.ID)
			if !slices.Contains(q.Workspaces, it.OwnerWorkspace) {
				q.Workspaces = append(q.Workspaces, it.OwnerWorkspace)
			}
		}
		if out, _, err = s.db.OperatorLog(r.Context(), q); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(out)})
}

// ---- templates ----

type systemTemplateInput struct {
	Name   string             `json:"name"`
	Design model.SystemDesign `json:"design"`
}

func (in *systemTemplateInput) check() string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return "name is required (max 200 characters)"
	}
	if err := checkDesign(&in.Design); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) listSystemTemplates(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	// Those of parent workspaces can be used here too.
	list, err := s.db.SystemTemplates(r.Context(), c.chain(id))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) createSystemTemplate(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in systemTemplateInput
	if !decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	t, err := s.db.CreateSystemTemplate(r.Context(), model.SystemTemplate{Resource: model.Resource{OwnerWorkspace: id, Name: in.Name}, Design: in.Design})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a template with that name already exists in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "system_template.create", "template:"+t.ID, nil, nil)
	writeJSON(w, http.StatusCreated, t)
}

// loadTemplate returns a template to people of its workspace or of one inside
// it, and to change it to its editors.
func (s *Server) loadTemplate(w http.ResponseWriter, r *http.Request, c *caller, edit bool) (model.SystemTemplate, bool) {
	t, err := s.db.GetSystemTemplate(r.Context(), r.PathValue("id"))
	if err == nil && !c.visibleWorkspace(t.OwnerWorkspace) &&
		!slices.ContainsFunc(c.principal().Workspaces, func(ws string) bool { return slices.Contains(c.chain(ws), t.OwnerWorkspace) }) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "template not found")
		return t, false
	} else if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if edit && !c.can(t.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on the template's workspace")
		return t, false
	}
	return t, true
}

func (s *Server) getSystemTemplate(w http.ResponseWriter, r *http.Request, c *caller) {
	if t, ok := s.loadTemplate(w, r, c, false); ok {
		writeJSON(w, http.StatusOK, t)
	}
}

// updateSystemTemplate changes all systems that follow the template.
func (s *Server) updateSystemTemplate(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadTemplate(w, r, c, true)
	if !ok {
		return
	}
	var in systemTemplateInput
	if !decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	t.Name, t.Design = in.Name, in.Design
	out, err := s.db.UpdateSystemTemplate(r.Context(), t)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a template with that name already exists in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, t.OwnerWorkspace, "system_template.update", "template:"+t.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteSystemTemplate(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadTemplate(w, r, c, true)
	if !ok {
		return
	}
	if err := s.db.DeleteSystemTemplate(r.Context(), t.ID); errors.Is(err, store.ErrInUse) {
		writeError(w, http.StatusConflict, "systems still follow this template")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, t.OwnerWorkspace, "system_template.delete", "template:"+t.ID, nil, map[string]any{"name": t.Name})
	w.WriteHeader(http.StatusNoContent)
}

// ---- many systems at once ----

// site is a value of the label that tells sites apart, and the equipment a
// system for it would have.
type site struct {
	Value  string         `json:"value"`
	Parts  map[string]int `json:"parts"`
	System string         `json:"system,omitempty"` // the name of the one it already has
}

// sites finds what a template would make for each value of a label.
func (s *Server) sites(r *http.Request, c *caller, t model.SystemTemplate, ws, by string) ([]site, error) {
	index, err := s.lookout.get(r.Context(), s)
	if err != nil {
		return nil, err
	}
	at := map[string]*site{}
	var out []*site
	for _, it := range index.Items {
		v, ok := it.Labels[by]
		if !ok || v == "" || !slices.Contains(c.chain(it.OwnerWorkspace), ws) {
			continue
		}
		for _, p := range t.Design.Parts {
			if len(p.Labels) == 0 || !(access.Selector{Labels: p.Labels}).Matches(it.Resource) {
				continue
			}
			if at[v] == nil {
				at[v] = &site{Value: v, Parts: map[string]int{}}
				out = append(out, at[v])
			}
			at[v].Parts[p.Key]++
		}
	}
	for _, y := range index.Systems {
		if y.TemplateID != nil && *y.TemplateID == t.ID && slices.Contains(c.chain(y.OwnerWorkspace), ws) {
			if x := at[y.Spec.Site[by]]; x != nil {
				x.System = y.Name
			}
		}
	}
	list := make([]site, len(out))
	for i, x := range out {
		list[i] = *x
	}
	slices.SortFunc(list, func(a, b site) int { return overview.Natural(a.Value, b.Value) })
	return list, nil
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadTemplate(w, r, c, false)
	if !ok {
		return
	}
	ws, by := r.URL.Query().Get("workspace"), r.URL.Query().Get("by")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	list, err := s.sites(r, c, t, ws, by)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

const maxSites = 1000

// createSites makes a system for each of several values of a label. Values
// that have one already, or no equipment, are left out.
func (s *Server) createSites(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadTemplate(w, r, c, false)
	if !ok {
		return
	}
	var in struct {
		WorkspaceID string   `json:"workspaceId"`
		By          string   `json:"by"`
		Values      []string `json:"values"`
		Name        string   `json:"name"` // with {site} for the value
	}
	if !decode(w, r, &in) {
		return
	}
	if !c.can(in.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case !slices.Contains(c.chain(in.WorkspaceID), t.OwnerWorkspace):
		writeError(w, http.StatusBadRequest, "the template must belong to the system's workspace or a parent of it")
		return
	case !labelKeyRe(in.By):
		writeError(w, http.StatusBadRequest, "by is the label that tells the sites apart")
		return
	case len(in.Values) > 1 && !strings.Contains(in.Name, "{site}"):
		writeError(w, http.StatusBadRequest, "the name needs {site} in it, so that each is different")
		return
	case len(in.Values) == 0 || len(in.Values) > maxSites:
		writeError(w, http.StatusBadRequest, "give 1 to 1000 values")
		return
	}
	s.lookout.forget()
	known, err := s.sites(r, c, t, in.WorkspaceID, in.By)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	created, skipped := []string{}, []string{}
	defer s.lookout.forget()
	for _, v := range in.Values {
		i := slices.IndexFunc(known, func(x site) bool { return x.Value == v })
		name := strings.ReplaceAll(in.Name, "{site}", v)
		if i < 0 || known[i].System != "" || len(name) > 200 {
			skipped = append(skipped, v)
			continue
		}
		known[i].System = name
		y, err := s.db.CreateSystem(r.Context(), model.System{
			Resource: model.Resource{OwnerWorkspace: in.WorkspaceID, Name: name, Labels: map[string]string{}}, TemplateID: &t.ID, Spec: model.SystemSpec{Site: map[string]string{in.By: v}},
		})
		if errors.Is(err, store.ErrConflict) {
			skipped = append(skipped, v)
			continue
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		s.audit(r, c, y.OwnerWorkspace, "system.create", "system:"+y.ID, nil, nil)
		created = append(created, v)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"created": created, "skipped": skipped})
}

// ---- views of the map ----

func (s *Server) listMapViews(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	list, err := s.db.MapViews(r.Context(), id, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

// saveMapView keeps filters and a part of the map under a name. One that has
// the name already is replaced. Editors can make views for everyone.
func (s *Server) saveMapView(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	var in struct {
		Name   string `json:"name"`
		Shared bool   `json:"shared"`
		Spec   struct {
			Labels     map[string]string `json:"labels,omitempty"`
			DeviceType string            `json:"deviceType,omitempty"`
			SystemType string            `json:"systemType,omitempty"`
			Statuses   []string          `json:"statuses,omitempty"`
			Text       string            `json:"q,omitempty"`
			Center     []float64         `json:"center,omitempty"` // [latitude, longitude]; without it the map shows everything
			Zoom       int               `json:"zoom,omitempty"`
		} `json:"spec"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	msg := validLabels(in.Spec.Labels)
	switch n := len(in.Spec.Center); {
	case in.Name == "" || len(in.Name) > 100:
		msg = "name is required (max 100 characters)"
	case msg != "":
	case len(in.Spec.DeviceType) > 200 || len(in.Spec.SystemType) > 200 || len(in.Spec.Text) > 200 || len(in.Spec.Statuses) > len(overview.Statuses):
		msg = "a filter is at most 200 characters"
	case n != 0 && (n != 2 || !model.OnEarth(in.Spec.Center[0], in.Spec.Center[1])) || in.Spec.Zoom < 0 || in.Spec.Zoom > 22:
		msg = "center is [latitude, longitude], and zoom 0 to 22"
	}
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if in.Shared && !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role to save a view for everyone")
		return
	}
	spec, _ := json.Marshal(in.Spec)
	v, err := s.db.SaveMapView(r.Context(), store.MapView{WorkspaceID: id, Name: in.Name, Shared: in.Shared, Spec: spec}, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) deleteMapView(w http.ResponseWriter, r *http.Request, c *caller) {
	v, err := s.db.GetMapView(r.Context(), r.PathValue("id"), c.user.ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !c.visibleWorkspace(v.WorkspaceID) {
		writeError(w, http.StatusNotFound, "view not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if v.Shared && !c.can(v.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role to delete a view that everyone has")
		return
	}
	if err := s.db.DeleteMapView(r.Context(), v.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
