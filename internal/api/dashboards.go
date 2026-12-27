package api

import (
	"context"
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

type dashboardInput struct {
	WorkspaceID string              `json:"workspaceId"`
	Name        string              `json:"name"`
	Labels      map[string]string   `json:"labels"`
	Spec        model.DashboardSpec `json:"spec"`
	// IfUpdatedAt guards against overwriting someone else's save.
	IfUpdatedAt *time.Time `json:"ifUpdatedAt,omitempty"`
}

func (in *dashboardInput) check() string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return "name is required (max 200 characters)"
	}
	if msg := validLabels(in.Labels); msg != "" {
		return msg
	}
	for _, v := range in.Spec.Variables {
		if msg := validLabels(v.Labels); msg != "" {
			return msg
		}
	}
	if err := in.Spec.Validate(); err != nil {
		return err.Error()
	}
	return ""
}

type dashboardView struct {
	model.Dashboard
	Access  string `json:"access"` // owner or shared
	CanEdit bool   `json:"canEdit"`
	// Public is set for the owner's members while a public link shows the
	// dashboard. Only admins can change it then.
	Public bool `json:"public,omitempty"`
}

func (s *Server) listDashboards(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	onlyWS := r.URL.Query().Get("workspace")
	wss, err := s.visibleWorkspaces(ctx, c, onlyWS)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	shared, err := s.sharedWith(ctx, c, onlyWS, model.KindDashboard)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, 0, len(shared))
	for id := range shared {
		ids = append(ids, id)
	}
	ds, err := s.db.ListDashboards(ctx, wss, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []dashboardView{}
	for _, d := range ds {
		v := dashboardView{Dashboard: d, Access: "owner", CanEdit: c.can(d.OwnerWorkspace, "editor")}
		if !c.visibleWorkspace(d.OwnerWorkspace) {
			v.Access = "shared"
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) createDashboard(w http.ResponseWriter, r *http.Request, c *caller) {
	var in dashboardInput
	if !decode(w, r, &in) {
		return
	}
	if !c.can(in.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !s.checkWidgetDevices(w, r, c, in.Spec) {
		return
	}
	if !s.checkCapacity(w, r, in.WorkspaceID, string(model.KindDashboard), 1) {
		return
	}
	d, err := s.db.CreateDashboard(r.Context(), model.Dashboard{
		Resource: model.Resource{OwnerWorkspace: in.WorkspaceID, Name: in.Name, Labels: in.Labels}, Spec: in.Spec,
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a dashboard with that name already exists in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, in.WorkspaceID, "dashboard.create", "dashboard:"+d.ID, nil, nil)
	writeJSON(w, http.StatusCreated, dashboardView{Dashboard: d, Access: "owner", CanEdit: true})
}

// checkWidgetDevices makes sure fixed widget devices are ones the editor
// can at least view, so a dashboard cannot be used to probe device IDs.
func (s *Server) checkWidgetDevices(w http.ResponseWriter, r *http.Request, c *caller, spec model.DashboardSpec) bool {
	seen := map[string]bool{}
	for _, wd := range spec.Widgets {
		id := wd.Source.DeviceID
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		res, err := s.db.GetResource(r.Context(), id)
		if err == nil {
			var dec access.Decision
			dec, err = s.decide(r.Context(), c, res, access.PermView, "")
			if err == nil && !dec.Allowed {
				err = store.ErrNotFound
			}
		}
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "widget "+wd.ID+": device not found")
			return false
		} else if err != nil {
			s.fail(w, r, err)
			return false
		}
	}
	return true
}

// loadDashboard fetches a dashboard and checks perm.
func (s *Server) loadDashboard(w http.ResponseWriter, r *http.Request, c *caller, perm access.Permission) (dashboardView, bool) {
	d, err := s.db.GetDashboard(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "dashboard not found")
		return dashboardView{}, false
	} else if err != nil {
		s.fail(w, r, err)
		return dashboardView{}, false
	}
	dec, err := s.decide(r.Context(), c, d.Resource, perm, "")
	if err != nil {
		s.fail(w, r, err)
		return dashboardView{}, false
	}
	if !dec.Allowed {
		if v, _ := s.decide(r.Context(), c, d.Resource, access.PermView, ""); v.Allowed {
			writeError(w, http.StatusForbidden, "not allowed: "+dec.Reason)
		} else {
			writeError(w, http.StatusNotFound, "dashboard not found")
		}
		return dashboardView{}, false
	}
	v := dashboardView{Dashboard: d, Access: "owner", CanEdit: c.can(d.OwnerWorkspace, "editor")}
	if dec.Reason == "grant" {
		v.Access = "shared"
		if m, _ := s.decide(r.Context(), c, d.Resource, access.PermManage, ""); m.Allowed {
			v.CanEdit = true
		}
	}
	public, err := s.db.HasPublicLink(r.Context(), d.ID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return dashboardView{}, false
	}
	if public && !c.can(d.OwnerWorkspace, "admin") {
		v.CanEdit = false
	}
	v.Public = public && c.visibleWorkspace(d.OwnerWorkspace)
	return v, true
}

func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request, c *caller) {
	if v, ok := s.loadDashboard(w, r, c, access.PermView); ok {
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *Server) updateDashboard(w http.ResponseWriter, r *http.Request, c *caller) {
	v, ok := s.loadDashboard(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if !v.CanEdit { // manage was allowed, so a public link is what stands in the way
		writeError(w, http.StatusForbidden, publicBoardMsg)
		return
	}
	var in dashboardInput
	if !decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !s.checkWidgetDevices(w, r, c, in.Spec) {
		return
	}
	d := v.Dashboard
	d.Name, d.Labels, d.Spec = in.Name, in.Labels, in.Spec
	out, err := s.db.UpdateDashboard(r.Context(), d, in.IfUpdatedAt)
	switch {
	case errors.Is(err, store.ErrStale):
		writeError(w, http.StatusConflict, "someone else saved this dashboard since you opened it; reload to see their changes")
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a dashboard with that name already exists in this workspace")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "dashboard.update", "dashboard:"+d.ID, nil, nil)
	v.Dashboard = out
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deleteDashboard(w http.ResponseWriter, r *http.Request, c *caller) {
	v, ok := s.loadDashboard(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if err := s.db.DeleteResource(r.Context(), v.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, v.OwnerWorkspace, "dashboard.delete", "dashboard:"+v.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// streamGate answers "may the caller read this stream of this device",
// loading each owner workspace's grants once per request.
type streamGate struct {
	s      *Server
	c      *caller
	grants map[string][]access.Grant
}

func (s *Server) gate(c *caller) *streamGate {
	return &streamGate{s: s, c: c, grants: map[string][]access.Grant{}}
}

func (g *streamGate) decide(ctx context.Context, q access.Request) (access.Decision, error) {
	if g.c.user.IsAdmin {
		return access.Decision{Allowed: true, Reason: "admin"}, nil
	}
	ws := q.Resource.OwnerWorkspace
	gs, ok := g.grants[ws]
	if !ok {
		var err error
		if gs, err = g.s.grantsFor(ctx, g.c, ws); err != nil {
			return access.Decision{}, err
		}
		g.grants[ws] = gs
	}
	q.Now = g.s.now()
	return access.Decide(g.c.principal(), q, g.c.chain(ws), gs), nil
}

func (g *streamGate) allowed(ctx context.Context, d model.Resource, stream string, ts time.Time) (bool, error) {
	dec, err := g.decide(ctx, access.Request{Resource: d, Permission: access.PermReadData, Stream: stream})
	return dec.Allowed && !ts.Before(dec.DataFrom), err
}

// attributeScopes returns which attributes of d the caller may read. A share
// of only some streams leaves them all out, but for what the device says
// about itself if commands may be sent to it: the forms need that.
func (g *streamGate) attributeScopes(ctx context.Context, d model.Resource) ([]string, error) {
	all := []string{store.ScopeServer, store.ScopeShared, store.ScopeClient}
	read := access.Request{Resource: d, Permission: access.PermReadData, AllStreams: g.c.board == nil} // a dashboard lists the attributes it shows
	if dec, err := g.decide(ctx, read); err != nil || dec.Allowed {
		return all, err
	}
	for _, p := range []access.Permission{access.PermReadData, access.PermCommand} {
		if dec, err := g.decide(ctx, access.Request{Resource: d, Permission: p}); err != nil || !dec.Allowed {
			return nil, err
		}
	}
	return []string{store.ScopeClient}, nil
}

// maxLatest is the most devices whose latest values one answer holds.
const maxLatest = 500

// latestMany returns the latest values of many devices in one call, for
// tables and device pickers: ?label=k=v (repeatable), ?device=id
// (repeatable), ?stream=name (repeatable; all streams if none). A stream
// written attr:<key> is that attribute of the device. With ?assets=true
// assets with the labels, or among the IDs, are listed too. "more" says that
// there were more than one answer holds.
func (s *Server) latestMany(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	labels, ok := parseLabelQuery(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "label filters look like label=key=value")
		return
	}
	q := r.URL.Query()
	ids, streams := q["device"], q["stream"]
	if len(labels) == 0 && len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "give labels or device IDs")
		return
	}
	var attrs []string
	for _, st := range streams {
		if key, ok := strings.CutPrefix(st, model.AttrPrefix); ok && model.ValidAttributeKey(key) {
			attrs = append(attrs, key)
		} else if !ingest.ValidStream(st) {
			writeError(w, http.StatusBadRequest, "invalid stream name")
			return
		}
	}
	devices, sharedBy, err := s.visible(ctx, c, model.KindDevice, labels, "", ids...)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if q.Get("assets") == "true" {
		assets, _, err := s.visible(ctx, c, model.KindAsset, labels, "", ids...)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		// First, so that many devices do not crowd them out.
		devices = append(assets, devices...)
	}
	more := len(devices) > maxLatest
	devices = devices[:min(len(devices), maxLatest)]
	listed := make([]string, len(devices))
	for i, d := range devices {
		listed[i] = d.ID
	}
	latest, err := s.db.LatestMany(ctx, listed, streams)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var noted map[string]map[string]store.Attribute
	if len(attrs) > 0 {
		if noted, err = s.db.AttributesOf(ctx, listed, attrs); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	gate := s.gate(c)
	type row struct {
		Device  model.Resource         `json:"device"`
		Access  string                 `json:"access"`
		Streams map[string]store.Point `json:"streams"`
	}
	out := []row{}
	for _, d := range devices {
		rw := row{Device: d, Access: "owner", Streams: map[string]store.Point{}}
		if c.board != nil {
			rw.Device = model.Resource{ID: d.ID, Kind: d.Kind, Name: d.Name, Labels: c.board.labels(d)}
		}
		if _, ok := sharedBy[d.ID]; ok && c.board == nil && !c.visibleWorkspace(d.OwnerWorkspace) {
			rw.Access = "shared"
		}
		for st, p := range latest[d.ID] {
			ok, err := gate.allowed(ctx, d, st, p.TS)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if ok {
				rw.Streams[st] = p
			}
		}
		if len(attrs) > 0 {
			if err := gate.addAttributes(ctx, d, attrs, noted[d.ID], rw.Streams); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		out = append(out, rw)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "more": more})
}

// addAttributes puts the named attributes of d, which noted holds by
// "scope/key", into out as attr:<key>, as far as the caller may read them.
// When a key exists in several scopes, what the device reports wins over what
// it was told (shared), and that over what people noted (server). A position is
// the other way around, see model.IsPosition.
func (g *streamGate) addAttributes(ctx context.Context, d model.Resource, keys []string, noted map[string]store.Attribute, out map[string]store.Point) error {
	if g.c.link != nil { // a visitor only gets the attributes a tile shows
		keys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return g.c.board == nil || !g.c.board.attrs[d.ID][k] })
	}
	if len(keys) == 0 || len(noted) == 0 {
		return nil
	}
	scopes, err := g.attributeScopes(ctx, d)
	if err != nil {
		return err
	}
	for _, scope := range scopes { // the last one wins
		for _, k := range keys {
			if a, ok := noted[scope+"/"+k]; ok {
				if _, set := out[model.AttrPrefix+k]; set && model.IsPosition(k) {
					continue
				}
				out[model.AttrPrefix+k] = store.Point{TS: a.UpdatedAt, Value: a.Value, Scope: scope}
			}
		}
	}
	return nil
}

// mapSettings tells the web app where map tiles come from.
func (s *Server) mapSettings(w http.ResponseWriter, _ *http.Request, _ *caller) {
	writeJSON(w, http.StatusOK, map[string]string{"tiles": s.opts.MapTiles, "attribution": s.opts.MapAttribution})
}
