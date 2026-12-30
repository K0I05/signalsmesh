package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// maxBoardDevices is the most devices a public dashboard shows.
const maxBoardDevices = 500

// What a public dashboard shows follows its tiles, so whoever changes them
// decides what is public. That is for admins, like making the link.
const publicBoardMsg = "this dashboard has a public link, so only an admin of its workspace can change it"

// linkBoard is what a public link to a dashboard opens: its layout and,
// for each device on it, the streams and attributes its tiles show. Nothing
// else of the workspace can be read through the link.
type linkBoard struct {
	name      string
	spec      model.DashboardSpec // without commands
	devices   []boardDevice
	grants    []access.Grant             // one per device, so the usual checks apply
	attrs     map[string]map[string]bool // device ID -> attribute keys shown
	keys      map[string]bool            // label keys the dashboard itself uses
	cameras   map[string]bool            // device IDs whose pictures a camera tile shows
	truncated bool
}

type boardDevice struct {
	ID     string            `json:"id"`
	Kind   model.Kind        `json:"kind,omitempty"` // only set for assets
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

// labels returns the labels of d the dashboard filters, picks or groups by.
func (b *linkBoard) labels(d model.Resource) map[string]string {
	out := map[string]string{}
	for k, v := range d.Labels {
		if b.keys[k] {
			out[k] = v
		}
	}
	return out
}

// linkBoard works out what grant g on dashboard d opens right now.
func (s *Server) linkBoard(ctx context.Context, g access.Grant, d model.Dashboard) (*linkBoard, error) {
	b := &linkBoard{name: d.Name, attrs: map[string]map[string]bool{}, keys: map[string]bool{},
		cameras: map[string]bool{}, devices: []boardDevice{}}
	type shown struct {
		device  model.Resource
		streams map[string]bool
		all     bool
	}
	found := map[string]*shown{}
	var order []*shown
	add := func(r model.Resource) *shown {
		x := found[r.ID]
		if x == nil {
			x = &shown{device: r, streams: map[string]bool{}}
			found[r.ID] = x
			order = append(order, x)
		}
		return x
	}

	// matching returns the devices labels can stand for, whatever a visitor
	// picks. Only the dashboard's own workspace counts: devices other
	// workspaces share with it are not its to publish.
	values := map[string]map[string]bool{} // variable -> label values it offers
	matching := func(kind model.Kind, labels map[string]string) ([]model.Resource, error) {
		refs := model.LabelRefs(labels, d.Spec.Variables)
		fixed, open := map[string]string{}, map[string]string{}
		for k, v := range labels {
			b.keys[k] = true
			if name, ok := strings.CutPrefix(v, "$"); ok && slices.Contains(refs, name) {
				open[k] = name
			} else {
				fixed[k] = v
			}
		}
		list, err := s.db.ListDevices(ctx, store.DeviceFilter{Kind: kind, Workspaces: []string{d.OwnerWorkspace}, Labels: fixed, Max: maxListed})
		return slices.DeleteFunc(list, func(r model.Resource) bool {
			for k, name := range open {
				if v := r.Labels[k]; v == "" || !values[name][v] {
					return true
				}
			}
			return false
		}), err
	}
	picked := map[string][]model.Resource{}
	for _, v := range d.Spec.Variables {
		list, err := matching(model.KindDevice, v.Labels)
		if err != nil {
			return nil, err
		}
		picked[v.Name] = list
		if v.By == "" {
			continue
		}
		b.keys[v.By] = true
		values[v.Name] = map[string]bool{}
		for _, r := range list {
			if val := r.Labels[v.By]; val != "" {
				values[v.Name][val] = true
			}
		}
	}
	for _, w := range d.Spec.Widgets {
		var list []model.Resource
		var err error
		switch {
		case w.Type == model.WidgetControl:
			continue
		case w.Source.DeviceID != "":
			var r model.Resource
			r, err = s.db.GetResource(ctx, w.Source.DeviceID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if r.Kind == model.KindDevice && r.OwnerWorkspace == d.OwnerWorkspace {
				list = []model.Resource{r}
			}
		case w.Source.Variable != "":
			list = picked[w.Source.Variable]
		case len(w.Source.Labels) > 0:
			list, err = matching(model.KindDevice, w.Source.Labels)
			if on, _ := w.Options["assets"].(bool); err == nil && on && (w.Type == model.WidgetMap || w.Type == model.WidgetTable) {
				var assets []model.Resource
				assets, err = matching(model.KindAsset, w.Source.Labels)
				list = append(list, assets...)
			}
		}
		if err != nil {
			return nil, err
		}
		if by, _ := w.Options["groupBy"].(string); by != "" {
			b.keys[by] = true
		}
		names, all := w.Readings()
		for _, r := range list {
			x := add(r)
			x.all = x.all || all
			if w.Type == model.WidgetCamera {
				b.cameras[r.ID] = true
			}
			for _, n := range names {
				if key, ok := strings.CutPrefix(n, model.AttrPrefix); !ok {
					x.streams[n] = true
				} else if len(g.Streams) == 0 && slices.Contains(g.Permissions, access.PermReadData) {
					if b.attrs[r.ID] == nil {
						b.attrs[r.ID] = map[string]bool{}
					}
					b.attrs[r.ID][key] = true
				}
			}
		}
	}
	if b.truncated = len(order) > maxBoardDevices; b.truncated {
		order = order[:maxBoardDevices]
	}
	for _, x := range order {
		bd := boardDevice{ID: x.device.ID, Name: x.device.Name, Labels: b.labels(x.device)}
		if x.device.Kind == model.KindAsset {
			bd.Kind = model.KindAsset
		}
		b.devices = append(b.devices, bd)
		dg := access.Grant{ID: g.ID, OwnerWorkspace: d.OwnerWorkspace, ResourceID: x.device.ID, GranteeKind: access.GranteePublic,
			Permissions: []access.Permission{access.PermView}, DataFrom: g.DataFrom, ExpiresAt: g.ExpiresAt, RevokedAt: g.RevokedAt}
		if x.all {
			dg.Streams = g.Streams
		} else {
			for st := range x.streams {
				if len(g.Streams) == 0 || slices.Contains(g.Streams, st) {
					dg.Streams = append(dg.Streams, st)
				}
			}
		}
		// An empty stream list on a grant means every stream, so a device
		// with nothing to show must not get to read at all.
		if x.all || len(dg.Streams) > 0 || len(b.attrs[x.device.ID]) > 0 {
			if len(dg.Streams) == 0 && !x.all {
				dg.Streams = []string{model.AttrPrefix} // attributes only; no stream has this name
			}
			if slices.Contains(g.Permissions, access.PermReadData) {
				dg.Permissions = append(dg.Permissions, access.PermReadData)
			}
		}
		b.grants = append(b.grants, dg)
	}
	b.spec = visitorSpec(d.Spec)
	return b, nil
}

// visitorSpec is the layout as a visitor gets it: controls and commands are
// left out.
func visitorSpec(spec model.DashboardSpec) model.DashboardSpec {
	spec.Widgets = slices.Clone(spec.Widgets)
	for i := range spec.Widgets {
		w := &spec.Widgets[i]
		switch w.Type {
		case model.WidgetControl:
			w.Options, w.Source = nil, model.WidgetSource{}
		case model.WidgetLoop:
			opts := maps.Clone(w.Options)
			if l, ok := opts["loop"].(map[string]any); ok {
				l = maps.Clone(l)
				delete(l, "change")
				delete(l, "reason")
				opts["loop"] = l
			}
			w.Options = opts
		case model.WidgetDiagram:
			opts := map[string]any{}
			for k, v := range w.Options {
				opts[k] = v
			}
			clicks := []any{}
			old, _ := w.Options["clicks"].([]any)
			for _, c := range old {
				if m, ok := c.(map[string]any); ok && m["page"] != nil && m["page"] != "" {
					clicks = append(clicks, map[string]any{"element": m["element"], "page": m["page"], "set": m["set"]})
				}
			}
			opts["clicks"] = clicks
			w.Options = opts
		}
	}
	return spec
}

// boardLatest is /api/v1/latest for a public dashboard. Filtering by a label
// the dashboard does not use would let visitors guess at it.
func (s *Server) boardLatest(w http.ResponseWriter, r *http.Request, c *caller) {
	if c.board == nil {
		writeError(w, http.StatusNotFound, "this link does not show a dashboard")
		return
	}
	labels, _ := parseLabelQuery(r)
	for k := range labels {
		if !c.board.keys[k] {
			writeError(w, http.StatusBadRequest, "the dashboard does not use the label "+k)
			return
		}
	}
	s.latestMany(w, r, c)
}

// boardAlarms lists open alarms on what a public dashboard shows, if it has
// an alarm tile.
func (s *Server) boardAlarms(w http.ResponseWriter, r *http.Request, c *caller) {
	if c.board == nil || !slices.ContainsFunc(c.board.spec.Widgets, func(w model.Widget) bool { return w.Type == model.WidgetAlarms }) {
		writeError(w, http.StatusNotFound, "this link does not show alarms")
		return
	}
	ctx := r.Context()
	alarms, err := s.db.Alarms(ctx, store.AlarmFilter{Workspace: c.link.OwnerWorkspace, OpenOnly: true, Limit: 1000})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rules, err := s.db.AlarmRules(ctx, c.link.OwnerWorkspace)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	watched := map[string]string{}
	for _, rule := range rules {
		var spec struct {
			Source struct {
				Stream string `json:"stream"`
			} `json:"source"`
		}
		if json.Unmarshal(rule.Spec, &spec) == nil {
			watched[rule.ID] = spec.Source.Stream
		}
	}
	type item struct {
		ID           string     `json:"id"`
		RuleName     string     `json:"ruleName"`
		ResourceName string     `json:"resourceName"`
		Severity     string     `json:"severity"`
		RaisedAt     time.Time  `json:"raisedAt"`
		AckedAt      *time.Time `json:"ackedAt"`
		Suspect      bool       `json:"suspect,omitempty"`
		Unsure       bool       `json:"unsure,omitempty"`
	}
	out := []item{}
	gate := &streamGate{s: s, c: c, grants: map[string][]access.Grant{}}
	for _, a := range alarms {
		if a.Shelved != nil {
			continue
		}
		stream := watched[a.RuleID]
		if stream == "" {
			continue
		}
		ok, err := gate.allowed(ctx, model.Resource{ID: a.ResourceID, Kind: model.KindDevice, OwnerWorkspace: c.link.OwnerWorkspace}, stream, a.RaisedAt)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if ok {
			out = append(out, item{a.ID, a.RuleName, a.ResourceName, a.Severity, a.RaisedAt, a.AckedAt, a.Suspect, a.Unsure})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
