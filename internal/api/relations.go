package api

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/twin"
)

const (
	maxRelationNote  = 500
	maxImport        = 5000 // rows
	maxSuggested     = 200
	maxAlarmAffected = 5 // things that an alarm in a list names
)

func (s *Server) relationRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/relations", s.listRelations)
	auth("POST /api/v1/relations", s.addRelation)
	auth("PATCH /api/v1/relations/{id}", s.updateRelation)
	auth("DELETE /api/v1/relations/{id}", s.deleteRelation)
	auth("GET /api/v1/relations/suggestions", s.relationSuggestions)
	auth("POST /api/v1/relations/suggestions/refuse", s.refuseRelation)
	auth("GET /api/v1/relations/export.csv", s.exportRelations)
	auth("POST /api/v1/relations/import", s.importRelations)
	auth("GET /api/v1/resources/{id}/relations", s.relationsOf)
	auth("GET /api/v1/resources/{id}/affects", s.affects)
}

// thingView is a device or asset at the end of a relation.
type thingView struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        model.Kind `json:"kind"`
	Type        string     `json:"type,omitempty"` // its label kind
	WorkspaceID string     `json:"workspaceId"`
	Alarm       string     `json:"alarm,omitempty"` // the severity of its worst open alarm
}

// relationView is a relation as the caller may see it. An end that is not
// shared with them is null: they learn that something is there, not what.
type relationView struct {
	ID       string     `json:"id"`
	From     *string    `json:"from"`
	To       *string    `json:"to"`
	Kind     string     `json:"kind"`
	Medium   string     `json:"medium,omitempty"`
	StartsAt time.Time  `json:"startsAt"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
	Note     string     `json:"note,omitempty"`
	CanEdit  bool       `json:"canEdit"`
}

// things returns those of some devices and assets that the caller may see.
func (s *Server) things(ctx context.Context, c *caller, ids []string) (map[string]model.Resource, error) {
	all, err := s.db.Resources(ctx, ids)
	if err != nil {
		return nil, err
	}
	var shared map[string]bool
	for id, d := range all {
		if c.visibleWorkspace(d.OwnerWorkspace) {
			continue
		}
		if shared == nil {
			shared = map[string]bool{}
			for _, kind := range []model.Kind{model.KindDevice, model.KindAsset} {
				by, err := s.sharedWith(ctx, c, "", kind)
				if err != nil {
					return nil, err
				}
				for id := range by {
					shared[id] = true
				}
			}
		}
		if !shared[id] {
			delete(all, id)
		}
	}
	return all, nil
}

// thingViews adds the worst open alarm of each that the caller is a member for,
// now or at a time.
func (s *Server) thingViews(ctx context.Context, c *caller, by map[string]model.Resource, at time.Time) (map[string]*thingView, error) {
	out := make(map[string]*thingView, len(by))
	ids := make([]string, 0, len(by))
	for id, d := range by {
		out[id] = &thingView{ID: id, Name: d.Name, Kind: d.Kind, Type: d.Labels["kind"], WorkspaceID: d.OwnerWorkspace}
		ids = append(ids, id)
	}
	alarms, err := s.alarmsOn(ctx, ids, at)
	if err != nil {
		return nil, err
	}
	for _, a := range alarms {
		if v := out[a.ResourceID]; c.visibleWorkspace(a.WorkspaceID) && a.Shelved == nil && severityRank(a.Severity) > severityRank(v.Alarm) {
			v.Alarm = a.Severity
		}
	}
	return out, nil
}

func severityRank(s string) int {
	return slices.Index([]string{"", "info", "warning", "minor", "major", "critical"}, s)
}

// writeRelations answers with relations and the things at their ends, now or
// at a time.
func (s *Server) writeRelations(w http.ResponseWriter, r *http.Request, c *caller, list []store.Relation, at time.Time, more map[string]any) {
	ctx := r.Context()
	cut := len(list) == store.MaxRelations
	if !at.IsZero() {
		list = slices.DeleteFunc(list, func(x store.Relation) bool { return x.StartsAt.After(at) })
	}
	ids := make([]string, 0, 2*len(list))
	for _, x := range list {
		ids = append(ids, x.From, x.To)
	}
	slices.Sort(ids)
	seen, err := s.things(ctx, c, slices.Compact(ids))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views, err := s.thingViews(ctx, c, seen, at)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]relationView, len(list))
	for i, x := range list {
		items[i] = relationViewOf(c, x, seen)
	}
	out := map[string]any{"items": items, "things": views, "cut": cut}
	for k, v := range more {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
}

func relationViewOf(c *caller, x store.Relation, seen map[string]model.Resource) relationView {
	v := relationView{ID: x.ID, Kind: x.Kind, Medium: x.Medium, StartsAt: x.StartsAt, EndsAt: x.EndsAt}
	from, ok1 := seen[x.From]
	to, ok2 := seen[x.To]
	if ok1 {
		v.From = &x.From
	}
	if ok2 {
		v.To = &x.To
	}
	if ok1 && ok2 {
		v.Note = x.Note
	}
	v.CanEdit = ok1 && c.can(from.OwnerWorkspace, "editor") || ok2 && c.can(to.OwnerWorkspace, "editor")
	return v
}

// listRelations returns the relations of ?workspace= and those inside it;
// ?ended=true with those that are over, ?at= as they were then.
func (s *Server) listRelations(w http.ResponseWriter, r *http.Request, c *caller) {
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	list, err := s.db.RelationsIn(r.Context(), nonNil(wss), s.orNow(at), r.URL.Query().Get("ended") == "true")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRelations(w, r, c, list, at, nil)
}

// relationsOf returns the relations of one device or asset.
func (s *Server) relationsOf(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	list, err := s.db.RelationsOf(r.Context(), d.ID, s.orNow(at), r.URL.Query().Get("ended") == "true")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRelations(w, r, c, list, at, nil)
}

// checkRelation says what is wrong with a relation, if anything.
func checkRelation(x *store.Relation) string {
	x.Note = strings.TrimSpace(x.Note)
	x.StartsAt = x.StartsAt.Truncate(time.Second) // as tables have it
	if x.EndsAt != nil {
		t := x.EndsAt.Truncate(time.Second)
		x.EndsAt = &t
	}
	switch {
	case !slices.Contains(twin.Kinds, x.Kind):
		return "kind must be one of " + strings.Join(twin.Kinds, ", ")
	case x.Medium != "" && x.Kind != twin.Feeds:
		return "only feeds can say what flows"
	case x.Medium != "" && !slices.Contains(twin.Media, x.Medium):
		return "what flows must be one of " + strings.Join(twin.Media, ", ")
	case x.From == x.To:
		return "a thing has no relationship with itself"
	case x.EndsAt != nil && !x.EndsAt.After(x.StartsAt):
		return "it must end after it starts"
	case len(x.Note) > maxRelationNote:
		return fmt.Sprintf("the note is too long (max %d characters)", maxRelationNote)
	}
	return ""
}

func relatable(d model.Resource) bool { return d.Kind == model.KindDevice || d.Kind == model.KindAsset }

// addRelation relates two things. The caller must be an editor for both, so
// that nobody ties their things to those of others without them.
func (s *Server) addRelation(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	var in struct {
		From     string     `json:"from"`
		To       string     `json:"to"`
		Kind     string     `json:"kind"`
		Medium   string     `json:"medium"`
		StartsAt *time.Time `json:"startsAt"`
		EndsAt   *time.Time `json:"endsAt"`
		Note     string     `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	x := store.Relation{From: in.From, To: in.To, Kind: in.Kind, Medium: in.Medium, StartsAt: s.now(), EndsAt: in.EndsAt, Note: in.Note, CreatedBy: c.user.ID}
	if in.StartsAt != nil {
		x.StartsAt = *in.StartsAt
	}
	if msg := checkRelation(&x); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	seen, err := s.things(ctx, c, []string{x.From, x.To})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	from, ok1 := seen[x.From]
	to, ok2 := seen[x.To]
	if !ok1 || !ok2 || !relatable(from) || !relatable(to) {
		writeError(w, http.StatusBadRequest, "from and to must be devices or assets that you can see")
		return
	}
	if !c.can(from.OwnerWorkspace, "editor") || !c.can(to.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on the workspaces of both")
		return
	}
	x, err = s.db.AddRelation(ctx, x)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "that relationship is there already")
		return
	}
	if !s.valid(w, r, err) {
		return
	}
	s.auditRelation(r, c, "relation.add", x, from, to)
	writeJSON(w, http.StatusCreated, relationViewOf(c, x, seen))
}

// auditRelation notes a change in the logs of the workspaces of both ends,
// without telling one what is in the other.
func (s *Server) auditRelation(r *http.Request, c *caller, action string, x store.Relation, ends ...model.Resource) {
	told := map[string]bool{}
	for _, d := range ends {
		if d.ID == "" || told[d.OwnerWorkspace] {
			continue
		}
		told[d.OwnerWorkspace] = true
		detail := map[string]any{"relation": x.ID, "kind": x.Kind}
		if len(ends) == 2 && ends[0].OwnerWorkspace == ends[1].OwnerWorkspace {
			detail["from"], detail["to"] = ends[0].Name, ends[1].Name
		}
		s.audit(r, c, d.OwnerWorkspace, action, string(d.Kind)+":"+d.ID, nil, detail)
	}
}

// ownRelation returns the relation in the path to an editor of either end.
func (s *Server) ownRelation(w http.ResponseWriter, r *http.Request, c *caller) (x store.Relation, from, to model.Resource, seen map[string]model.Resource, ok bool) {
	x, err := s.db.GetRelation(r.Context(), r.PathValue("id"))
	if err == nil {
		seen, err = s.things(r.Context(), c, []string{x.From, x.To})
	}
	if errors.Is(err, store.ErrNotFound) || err == nil && len(seen) == 0 {
		writeError(w, http.StatusNotFound, "relationship not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !relationViewOf(c, x, seen).CanEdit {
		writeError(w, http.StatusForbidden, "you need the editor role on the workspace of either end")
		return
	}
	all, err := s.db.Resources(r.Context(), []string{x.From, x.To}) // the log of the other side is told too
	if err != nil {
		s.fail(w, r, err)
		return
	}
	return x, all[x.From], all[x.To], seen, true
}

// updateRelation changes when a relation holds, what flows and the note.
// Left out means unchanged; an endsAt of "" means that it goes on.
func (s *Server) updateRelation(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Medium   *string    `json:"medium"`
		StartsAt *time.Time `json:"startsAt"`
		EndsAt   *string    `json:"endsAt"`
		Note     *string    `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	x, from, to, seen, ok := s.ownRelation(w, r, c)
	if !ok {
		return
	}
	if in.Note != nil {
		if len(seen) < 2 {
			writeError(w, http.StatusForbidden, "you cannot see both ends, so not the note either")
			return
		}
		x.Note = *in.Note
	}
	if in.Medium != nil {
		x.Medium = *in.Medium
	}
	if in.StartsAt != nil {
		x.StartsAt = *in.StartsAt
	}
	if in.EndsAt != nil {
		x.EndsAt = nil
		if *in.EndsAt != "" {
			t, err := time.Parse(time.RFC3339, *in.EndsAt)
			if err != nil {
				writeError(w, http.StatusBadRequest, "endsAt is a time like 2026-05-01T12:00:00Z")
				return
			}
			x.EndsAt = &t
		}
	}
	if msg := checkRelation(&x); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	err := s.db.UpdateRelation(r.Context(), x)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "that relationship is there already for some of that time")
		return
	}
	if !s.valid(w, r, err) {
		return
	}
	s.auditRelation(r, c, "relation.update", x, from, to)
	writeJSON(w, http.StatusOK, relationViewOf(c, x, seen))
}

func (s *Server) deleteRelation(w http.ResponseWriter, r *http.Request, c *caller) {
	x, from, to, _, ok := s.ownRelation(w, r, c)
	if !ok {
		return
	}
	if err := s.db.DeleteRelation(r.Context(), x.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	s.auditRelation(r, c, "relation.delete", x, from, to)
	w.WriteHeader(http.StatusNoContent)
}

type hitView struct {
	*thingView         // nil for something that is not shared with the caller
	Kind       string  `json:"via"`
	Medium     string  `json:"medium,omitempty"`
	From       *string `json:"from"`
	Depth      int     `json:"depth"`
	Partly     bool    `json:"partly,omitempty"`
}

// affects returns what trouble with a device or asset reaches, and the open
// alarms that likely explain trouble with it.
func (s *Server) affects(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	down, err := twin.Load(ctx, s.db, []string{d.ID}, s.orNow(at), twin.Down)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hits := down.Affects(d.ID, false)
	ids := []string{d.ID}
	for _, h := range hits {
		ids = append(ids, h.ID)
	}
	seen, err := s.things(ctx, c, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views, err := s.thingViews(ctx, c, seen, at)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]hitView, len(hits))
	hidden := 0
	for i, h := range hits {
		items[i] = hitView{thingView: views[h.ID], Kind: h.Via.Kind, Medium: h.Via.Medium, Depth: h.Depth, Partly: h.Partly}
		if _, ok := seen[h.Via.From]; ok {
			items[i].From = &h.Via.From
		}
		if views[h.ID] == nil {
			hidden++
		}
	}
	causes, err := s.causesOf(ctx, c, d.ID, at)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "hidden": hidden, "cut": down.Cut, "causes": causes})
}

// causesOf returns the alarms that likely explain the open ones on a thing.
func (s *Server) causesOf(ctx context.Context, c *caller, id string, at time.Time) ([]store.Alarm, error) {
	out := []store.Alarm{}
	open, err := s.alarmsOn(ctx, []string{id}, at)
	if err != nil || len(open) == 0 {
		return out, err
	}
	by, err := s.eng.Causes(ctx, s.db, open, at, c.visibleWorkspace)
	if err != nil {
		return nil, err
	}
	for _, a := range open {
		if x, ok := by[a.ID]; ok && !slices.ContainsFunc(out, func(y store.Alarm) bool { return y.ID == x.ID }) {
			out = append(out, x)
		}
	}
	return out, nil
}

// alarmView is an alarm with what the relations say about it while it is
// open. Every alarm stays in the list, also one that another explains.
type alarmView struct {
	store.Alarm
	Cause   *alarmCause   `json:"cause,omitempty"`
	Affects *alarmAffects `json:"affects,omitempty"`
}

type alarmCause struct {
	ID           string    `json:"id"`
	RuleName     string    `json:"ruleName"`
	ResourceID   string    `json:"resourceId"`
	ResourceName string    `json:"resourceName"`
	Severity     string    `json:"severity"`
	RaisedAt     time.Time `json:"raisedAt"`
}

type alarmAffects struct {
	Names  []string `json:"names"`
	More   int      `json:"more,omitempty"`   // of those that the caller sees
	Hidden int      `json:"hidden,omitempty"` // that are not shared with the caller
}

func (s *Server) explained(ctx context.Context, c *caller, list []store.Alarm) ([]alarmView, error) {
	out := make([]alarmView, len(list))
	var open []store.Alarm
	var on []string
	for i, a := range list {
		out[i].Alarm = a
		if a.ClearedAt == nil && a.About == nil {
			open, on = append(open, a), append(on, a.ResourceID)
		}
	}
	if len(open) == 0 {
		return out, nil
	}
	causes, err := s.eng.Causes(ctx, s.db, open, time.Time{}, c.visibleWorkspace)
	if err != nil {
		return nil, err
	}
	down, err := twin.Load(ctx, s.db, on, s.now(), twin.Down)
	if err != nil || !down.Any() {
		return out, err
	}
	seen, err := s.things(ctx, c, down.Nodes)
	if err != nil {
		return nil, err
	}
	for i := range out {
		a := &out[i]
		if a.ClearedAt != nil || a.About != nil {
			continue
		}
		if x, ok := causes[a.ID]; ok {
			a.Cause = &alarmCause{x.ID, x.RuleName, x.ResourceID, x.ResourceName, x.Severity, x.RaisedAt}
		}
		if hits := down.Affects(a.ResourceID, !a.Silent); len(hits) > 0 {
			a.Affects = &alarmAffects{Names: []string{}}
			for _, h := range hits {
				if d, ok := seen[h.ID]; !ok {
					a.Affects.Hidden++
				} else if len(a.Affects.Names) < maxAlarmAffected {
					a.Affects.Names = append(a.Affects.Names, d.Name)
				} else {
					a.Affects.More++
				}
			}
		}
	}
	return out, nil
}

// ---- Suggestions ----

// editable returns those of ?workspace= and the ones inside it that the
// caller may change, with their devices and assets.
func (s *Server) editable(w http.ResponseWriter, r *http.Request, c *caller) ([]string, []model.Resource, bool) {
	wss, ok := s.within(w, r, c)
	if !ok {
		return nil, nil, false
	}
	wss = nonNil(slices.DeleteFunc(wss, func(ws string) bool { return !c.can(ws, "editor") }))
	if len(wss) == 0 {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return nil, nil, false
	}
	list, err := s.db.ResourcesIn(r.Context(), wss, model.KindDevice, model.KindAsset)
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, false
	}
	return wss, list, true
}

// relationSuggestions returns relations that labels and names hint at, for
// an editor to add or to turn down.
func (s *Server) relationSuggestions(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, list, ok := s.editable(w, r, c)
	if !ok {
		return
	}
	have, err := s.db.RelationsIn(ctx, wss, s.now(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	refused, err := s.db.RefusedRelations(ctx, wss)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	links, err := s.db.LinksOfFields(ctx, wss)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	placed := map[string]bool{}
	for _, x := range have {
		refused[[3]string{x.From, x.To, x.Kind}] = true
		if x.Kind == twin.Contains {
			placed[x.To] = true
		}
	}
	things := make([]twin.Thing, len(list))
	by := map[string]model.Resource{}
	for i, d := range list {
		things[i] = twin.Thing{ID: d.ID, Name: d.Name, Workspace: d.OwnerWorkspace, Asset: d.Kind == model.KindAsset, Labels: d.Labels, Station: links[d.ID].Station, Valve: links[d.ID].Valve, Probe: links[d.ID].Probe}
		by[d.ID] = d
	}
	got := twin.Suggest(things, placed, func(from, to, kind string) bool { return refused[[3]string{from, to, kind}] })
	type view struct {
		From   thingView `json:"from"`
		To     thingView `json:"to"`
		Kind   string    `json:"kind"`
		Medium string    `json:"medium,omitempty"`
		Why    string    `json:"why"`
	}
	end := func(id string) thingView {
		d := by[id]
		return thingView{ID: id, Name: d.Name, Kind: d.Kind, Type: d.Labels["kind"], WorkspaceID: d.OwnerWorkspace}
	}
	out := []view{}
	for _, g := range got[:min(len(got), maxSuggested)] {
		out = append(out, view{end(g.From), end(g.To), g.Kind, g.Medium, g.Why})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": len(got)})
}

func (s *Server) refuseRelation(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct{ From, To, Kind string }
	if !decode(w, r, &in) {
		return
	}
	by, err := s.db.Resources(r.Context(), []string{in.From, in.To})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, id := range []string{in.From, in.To} {
		if d, ok := by[id]; !ok || !c.can(d.OwnerWorkspace, "editor") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}
	if !slices.Contains(twin.Kinds, in.Kind) {
		writeError(w, http.StatusBadRequest, "kind must be one of "+strings.Join(twin.Kinds, ", "))
		return
	}
	if err := s.db.RefuseRelation(r.Context(), in.From, in.To, in.Kind, c.user.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Tables ----

var relationColumns = []string{"from", "kind", "to", "medium", "starts", "ends", "note"}

// exportRelations returns the relations of ?workspace= and those inside it as
// a table that importRelations reads. It leaves out those that lead to
// something that is not there.
func (s *Server) exportRelations(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.RelationsIn(ctx, nonNil(wss), s.now(), r.URL.Query().Get("ended") == "true")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	things, err := s.db.ResourcesIn(ctx, nonNil(wss), model.KindDevice, model.KindAsset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by := namesOf(things)
	name := map[string]string{}
	for _, d := range things {
		name[d.ID] = d.ID // when another one has the same name
		if len(by[d.Name]) == 1 && d.Name == strings.TrimSpace(d.Name) && !strings.ContainsRune("=+-@'", rune(d.Name[0])) {
			name[d.ID] = d.Name
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="relationships.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write(relationColumns)
	for _, x := range list {
		if name[x.From] == "" || name[x.To] == "" {
			continue
		}
		ends, note := "", x.Note
		if x.EndsAt != nil {
			ends = x.EndsAt.UTC().Format(time.RFC3339)
		}
		if note != "" && strings.ContainsRune("=+-@", rune(note[0])) {
			note = "'" + note // or a spreadsheet takes it for a formula
		}
		_ = out.Write([]string{name[x.From], x.Kind, name[x.To], x.Medium, x.StartsAt.UTC().Format(time.RFC3339), ends, note})
	}
	out.Flush()
}

func namesOf(list []model.Resource) map[string][]string {
	by := map[string][]string{}
	for _, d := range list {
		by[d.Name] = append(by[d.Name], d.ID)
	}
	return by
}

// importRelations adds the relations of a table, all or none. Those that are
// there already are left as they are. With dryRun it only says what it would do.
func (s *Server) importRelations(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	var in struct {
		CSV    string `json:"csv"`
		DryRun bool   `json:"dryRun"`
	}
	if !decode(w, r, &in) {
		return
	}
	wss, things, ok := s.editable(w, r, c)
	if !ok {
		return
	}
	rows, errs := s.readRelations(in.CSV, things)
	type problem struct {
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	problems := []problem{}
	for _, e := range errs {
		problems = append(problems, problem{e.line, e.text})
	}
	added, same := 0, 0
	if len(problems) == 0 {
		undo := errors.New("dry run")
		err := s.db.InTx(ctx, func(tx *store.Store) error {
			for _, x := range rows {
				x.CreatedBy = c.user.ID
				_, err := tx.AddRelation(ctx, x.Relation)
				var inv *store.InvalidError
				switch {
				case errors.Is(err, store.ErrConflict):
					same++
				case errors.As(err, &inv):
					problems = append(problems, problem{x.line, inv.Msg})
				case err != nil:
					return err
				default:
					added++
				}
			}
			if in.DryRun || len(problems) > 0 {
				return undo
			}
			return nil
		})
		if err != nil && !errors.Is(err, undo) {
			s.fail(w, r, err)
			return
		}
	}
	if len(problems) > 0 {
		added = 0
	} else if !in.DryRun && added > 0 {
		s.audit(r, c, cmp.Or(r.URL.Query().Get("workspace"), wss[0]), "relation.import", "relations", nil, map[string]any{"added": added})
	}
	writeJSON(w, http.StatusOK, map[string]any{"dryRun": in.DryRun, "added": added, "same": same, "problems": problems[:min(len(problems), 100)]})
}

type relationRow struct {
	store.Relation
	line int
}

type rowError struct {
	line int
	text string
}

func (s *Server) readRelations(text string, things []model.Resource) (rows []relationRow, errs []rowError) {
	bad := func(line int, format string, args ...any) {
		errs = append(errs, rowError{line, fmt.Sprintf(format, args...)})
	}
	in := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	in.FieldsPerRecord = -1
	in.TrimLeadingSpace = true
	head, err := in.Read()
	if err != nil {
		bad(1, "the table is empty or not CSV")
		return
	}
	col := map[string]int{}
	for i, h := range head {
		h = strings.ToLower(strings.TrimSpace(h))
		if !slices.Contains(relationColumns, h) {
			bad(1, "there is no column %q; the columns are %s", h, strings.Join(relationColumns, ", "))
			return
		}
		col[h] = i
	}
	for _, h := range relationColumns[:3] {
		if _, ok := col[h]; !ok {
			bad(1, "the column %s is missing", h)
			return
		}
	}
	by := namesOf(things)
	ids := map[string]bool{}
	for _, d := range things {
		ids[d.ID] = true
	}
	now := s.now()
	for {
		rec, err := in.Read()
		if errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			var pe *csv.ParseError
			line := 1
			if errors.As(err, &pe) {
				line, err = pe.Line, pe.Err
			}
			bad(line, "this is not CSV: %v", err)
			return
		}
		line, _ := in.FieldPos(0)
		if len(rows) == maxImport {
			bad(line, "more than %d rows; import them in parts", maxImport)
			return
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		if strings.Join(rec, "") == "" {
			continue
		}
		ok := true
		end := func(name string) string {
			v := get(name)
			switch hits := by[v]; {
			case ids[v]:
				return v
			case v == "":
				bad(line, "%s is empty", name)
			case len(hits) == 0:
				bad(line, "there is no device or asset %q here", v)
			case len(hits) > 1:
				bad(line, "%d things are called %q; write the ID instead", len(hits), v)
			default:
				return hits[0]
			}
			ok = false
			return ""
		}
		at := func(name string) *time.Time {
			v := get(name)
			if v == "" {
				return nil
			}
			for _, layout := range []string{time.RFC3339, time.DateOnly} {
				if t, err := time.Parse(layout, v); err == nil {
					return &t
				}
			}
			bad(line, "%s must be a day like 2026-05-01 or a time like 2026-05-01T12:00:00Z", name)
			ok = false
			return nil
		}
		x := relationRow{store.Relation{From: end("from"), To: end("to"), Kind: strings.ToLower(get("kind")), Medium: strings.ToLower(get("medium")), StartsAt: now, Note: get("note")}, line}
		if t := at("starts"); t != nil {
			x.StartsAt = *t
		}
		x.EndsAt = at("ends")
		if n, found := strings.CutPrefix(x.Note, "'"); found && n != "" && strings.ContainsRune("=+-@", rune(n[0])) {
			x.Note = n
		}
		if !ok {
			continue
		}
		if msg := checkRelation(&x.Relation); msg != "" {
			bad(line, "%s", msg)
			continue
		}
		rows = append(rows, x)
	}
}
