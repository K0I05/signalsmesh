package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// BundleVersion names the bundle format.
const BundleVersion = "signalsmesh/v1"

// Bundle is a workspace's configuration as text: device types, flows,
// calculations, automations, alarm rules, response plans, dashboards, system
// templates and systems, matched by name. Devices and assets are referenced as "@name" so a bundle can be applied to another workspace,
// which is how templates work.
type Bundle struct {
	APIVersion    string       `json:"apiVersion"`
	DeviceTypes   []bundleType `json:"deviceTypes,omitempty"`
	Flows         []bundleRule `json:"flows,omitempty"`
	Calculations  []bundleRule `json:"calculations,omitempty"`
	Automations   []bundleRule `json:"automations,omitempty"`
	AlarmRules    []bundleRule `json:"alarmRules,omitempty"`
	ResponsePlans []bundleRule `json:"responsePlans,omitempty"`
	Dashboards    []bundleDash `json:"dashboards,omitempty"`
	// The systems of a template can be in the same bundle.
	SystemTemplates []bundleTemplate `json:"systemTemplates,omitempty"`
	Systems         []bundleSystem   `json:"systems,omitempty"`
}

type bundleType struct {
	Name        string               `json:"name"`
	Description string               `json:"description,omitempty"`
	Spec        model.DeviceTypeSpec `json:"spec"`
}

type bundleRule struct {
	Name    string          `json:"name"`
	Enabled *bool           `json:"enabled,omitempty"`
	Spec    json.RawMessage `json:"spec"`
}

type bundleDash struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Spec   json.RawMessage   `json:"spec"`
}

// PlanItem is one change an apply makes (or would make, in a dry run).
type PlanItem struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"` // create, update, unchanged
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// refKeys are the spec fields that point at a device or asset.
var refKeys = []string{"deviceId", "resourceId"}

// fixWidgetY restores the row of dashboard widgets. YAML 1.1 reads a bare
// y as the boolean true, so "y: 3" reaches us as the key "true".
func fixWidgetY(raw json.RawMessage) json.RawMessage {
	var spec map[string]any
	if json.Unmarshal(raw, &spec) != nil {
		return raw // reported when the spec is validated
	}
	widgets, _ := spec["widgets"].([]any)
	fixed := false
	for _, w := range widgets {
		m, _ := w.(map[string]any)
		row, bare := m["true"]
		if _, quoted := m["y"]; bare && !quoted {
			m["y"] = row
			delete(m, "true")
			fixed = true
		}
	}
	if !fixed {
		return raw
	}
	out, err := json.Marshal(spec)
	if err != nil {
		return raw
	}
	return out
}

// rewriteRefs walks JSON and replaces reference values with fn's result.
func rewriteRefs(raw json.RawMessage, fn func(string) (string, error)) (json.RawMessage, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	var walk func(any) error
	walk = func(x any) error {
		switch t := x.(type) {
		case map[string]any:
			for k, val := range t {
				if s, ok := val.(string); ok && s != "" && slices.Contains(refKeys, k) {
					out, err := fn(s)
					if err != nil {
						return err
					}
					t[k] = out
					continue
				}
				if err := walk(val); err != nil {
					return err
				}
			}
		case []any:
			for _, val := range t {
				if err := walk(val); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// exportWorkspace writes the workspace's configuration as YAML (or JSON
// with ?format=json).
func (s *Server) exportWorkspace(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	b, err := s.buildBundle(ctx, ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, http.StatusOK, b)
		return
	}
	out, err := yaml.Marshal(b)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(out)
}

func (s *Server) buildBundle(ctx context.Context, ws string) (Bundle, error) {
	b := Bundle{APIVersion: BundleVersion}
	names := map[string]string{}
	toName := func(id string) (string, error) {
		if !uuidRe.MatchString(id) {
			return id, nil
		}
		if n, ok := names[id]; ok {
			return n, nil
		}
		res, err := s.db.GetResource(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return id, nil
		} else if err != nil {
			return "", err
		}
		names[id] = "@" + res.Name
		return names[id], nil
	}
	types, err := s.db.DeviceTypes(ctx, ws)
	if err != nil {
		return b, err
	}
	for _, t := range types {
		b.DeviceTypes = append(b.DeviceTypes, bundleType{Name: t.Name, Description: t.Description, Spec: t.Spec})
	}
	flows, err := s.db.Flows(ctx, ws)
	if err != nil {
		return b, err
	}
	for _, f := range flows {
		spec, err := rewriteRefs(f.Spec, toName)
		if err != nil {
			return b, err
		}
		en := f.Enabled
		b.Flows = append(b.Flows, bundleRule{Name: f.Name, Enabled: &en, Spec: spec})
	}
	for _, x := range []struct {
		p   processing
		out *[]bundleRule
	}{{s.calculations(), &b.Calculations}, {s.automations(), &b.Automations}} {
		items, err := s.db.Processors(ctx, x.p.kind, ws)
		if err != nil {
			return b, err
		}
		for _, it := range items {
			spec, err := rewriteRefs(it.Spec, toName)
			if err != nil {
				return b, err
			}
			en := it.Enabled
			*x.out = append(*x.out, bundleRule{Name: it.Name, Enabled: &en, Spec: spec})
		}
	}
	rules, err := s.db.AlarmRules(ctx, ws)
	if err != nil {
		return b, err
	}
	for _, a := range rules {
		spec, err := rewriteRefs(a.Spec, toName)
		if err != nil {
			return b, err
		}
		en := a.Enabled
		b.AlarmRules = append(b.AlarmRules, bundleRule{Name: a.Name, Enabled: &en, Spec: spec})
	}
	plans, err := s.db.ResponsePlans(ctx, []string{ws})
	if err != nil {
		return b, err
	}
	for _, p := range plans {
		spec, err := rewriteRefs(p.Spec, toName)
		if err != nil {
			return b, err
		}
		en := p.Enabled
		b.ResponsePlans = append(b.ResponsePlans, bundleRule{Name: p.Name, Enabled: &en, Spec: spec})
	}
	dashes, err := s.db.ListDashboards(ctx, []string{ws}, nil)
	if err != nil {
		return b, err
	}
	for _, d := range dashes {
		raw, _ := json.Marshal(d.Spec)
		spec, err := rewriteRefs(raw, toName)
		if err != nil {
			return b, err
		}
		b.Dashboards = append(b.Dashboards, bundleDash{Name: d.Name, Labels: d.Labels, Spec: spec})
	}
	return b, s.bundleSystems(ctx, ws, &b, toName)
}

// applyBundle creates or updates everything in a bundle, matched by name.
// Everything is checked before anything is written; ?dryRun=true only
// returns the plan. Items missing from the bundle are left alone.
func (s *Server) applyBundle(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bundle is too large (4 MiB max)")
		return
	}
	s.applyBundleText(w, r, c, ws, body, "bundle.apply")
}

// applyBundleText applies (or with ?dryRun=true plans) a bundle in YAML or JSON.
func (s *Server) applyBundleText(w http.ResponseWriter, r *http.Request, c *caller, ws string, body []byte, action string) {
	ctx := r.Context()
	js, err := yamlToJSON(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "not valid YAML or JSON: "+err.Error())
		return
	}
	var b Bundle
	if err := yaml.UnmarshalStrict(js, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid bundle: "+err.Error())
		return
	}
	if b.APIVersion != BundleVersion {
		writeError(w, http.StatusBadRequest, "apiVersion must be "+BundleVersion)
		return
	}
	for i := range b.Dashboards {
		b.Dashboards[i].Spec = fixWidgetY(b.Dashboards[i].Spec)
	}
	plan, apply, err := s.planBundle(ctx, c, ws, b)
	var inv *store.InvalidError
	if errors.As(err, &inv) {
		writeError(w, http.StatusBadRequest, inv.Msg)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	creates := map[string]int{}
	for _, p := range plan {
		if p.Action == "create" {
			kind := p.Kind
			if kind == "calculation" || kind == "automation" {
				kind = "flow" // they share the flow quota
			}
			creates[kind]++
		}
	}
	for _, kind := range []string{"flow", "dashboard"} {
		if creates[kind] > 0 && !s.checkCapacity(w, r, ws, kind, creates[kind]) {
			return
		}
	}
	dry := r.URL.Query().Get("dryRun") == "true"
	if !dry {
		// Every change lands, or none does.
		err := s.db.InTx(ctx, func(tx *store.Store) error {
			for _, step := range apply {
				if err := step(ctx, tx); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "a name changed while applying; nothing was changed, run apply again")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		s.lookout.forget()
		s.audit(r, c, ws, action, "workspace:"+ws, nil, map[string]any{"changes": countChanges(plan)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"dryRun": dry, "plan": plan})
}

func countChanges(plan []PlanItem) int {
	n := 0
	for _, p := range plan {
		if p.Action != "unchanged" {
			n++
		}
	}
	return n
}

type applyStep func(context.Context, *store.Store) error

func invalid(format string, a ...any) error {
	return &store.InvalidError{Msg: fmt.Sprintf(format, a...)}
}

// sameJSON compares two JSON documents by value.
func sameJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	var va, vb any
	_ = json.Unmarshal(ja, &va)
	_ = json.Unmarshal(jb, &vb)
	x, _ := json.Marshal(va)
	y, _ := json.Marshal(vb)
	return string(x) == string(y)
}

func (s *Server) planBundle(ctx context.Context, c *caller, ws string, b Bundle) ([]PlanItem, []applyStep, error) {
	plan := []PlanItem{}
	steps := []applyStep{}
	add := func(kind, name, action string, step applyStep) {
		plan = append(plan, PlanItem{Kind: kind, Name: name, Action: action})
		if action != "unchanged" {
			steps = append(steps, step)
		}
	}
	seen := map[string]bool{}
	checkName := func(kind, name string) error {
		name = strings.TrimSpace(name)
		if name == "" || len(name) > 200 {
			return invalid("%s: every item needs a name (max 200 characters)", kind)
		}
		if seen[kind+"/"+name] {
			return invalid("%s %q appears twice", kind, name)
		}
		seen[kind+"/"+name] = true
		return nil
	}

	// Resolve "@name" references against devices and assets owned in the
	// workspace and its children.
	tree, err := s.eng.Tree(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	byName := map[string][]string{}
	res, err := s.db.ResourcesIn(ctx, tree, model.KindDevice, model.KindAsset)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range res {
		byName[r.Name] = append(byName[r.Name], r.ID)
	}
	resolve := func(where string) func(string) (string, error) {
		return func(v string) (string, error) {
			name, ok := strings.CutPrefix(v, "@")
			if !ok {
				return v, nil // a plain ID, checked below like any spec
			}
			switch ids := byName[name]; len(ids) {
			case 0:
				return "", invalid("%s: no device or asset named %q in this workspace", where, name)
			case 1:
				return ids[0], nil
			default:
				return "", invalid("%s: more than one device or asset is named %q", where, name)
			}
		}
	}

	types, err := s.db.DeviceTypes(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	for _, bt := range b.DeviceTypes {
		if err := checkName("device type", bt.Name); err != nil {
			return nil, nil, err
		}
		if err := bt.Spec.Validate(); err != nil {
			return nil, nil, invalid("device type %q: %v", bt.Name, err)
		}
		if err := checkProfile(bt.Spec.Connection); err != nil {
			return nil, nil, invalid("device type %q: %v", bt.Name, err)
		}
		i := slices.IndexFunc(types, func(t model.DeviceType) bool { return t.Name == bt.Name })
		if i < 0 {
			t := model.DeviceType{WorkspaceID: ws, Name: bt.Name, Description: bt.Description, Spec: bt.Spec}
			add("deviceType", bt.Name, "create", func(ctx context.Context, db *store.Store) error { _, err := db.CreateDeviceType(ctx, t); return err })
			continue
		}
		t := types[i]
		if bt.Spec.Connection == nil {
			bt.Spec.Connection = t.Spec.Connection // set up here since
		}
		action := "unchanged"
		if t.Description != bt.Description || !sameJSON(t.Spec, bt.Spec) {
			action = "update"
		}
		t.Description, t.Spec = bt.Description, bt.Spec
		add("deviceType", bt.Name, action, func(ctx context.Context, db *store.Store) error { _, err := db.UpdateDeviceType(ctx, t); return err })
	}

	flows, err := s.db.Flows(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	for _, bf := range b.Flows {
		if err := checkName("flow", bf.Name); err != nil {
			return nil, nil, err
		}
		raw, err := rewriteRefs(bf.Spec, resolve(fmt.Sprintf("flow %q", bf.Name)))
		if err != nil {
			return nil, nil, err
		}
		spec, err := engine.DecodeFlowSpec(raw)
		if err != nil {
			return nil, nil, invalid("flow %q: %v", bf.Name, err)
		}
		if err := s.eng.CheckFlowScope(ctx, ws, spec); err != nil {
			return nil, nil, prefixInvalid(fmt.Sprintf("flow %q", bf.Name), err)
		}
		norm, _ := json.Marshal(spec)
		en := bf.Enabled == nil || *bf.Enabled
		i := slices.IndexFunc(flows, func(f store.Flow) bool { return f.Name == bf.Name })
		if i < 0 {
			f := store.Flow{WorkspaceID: ws, Name: bf.Name, Spec: norm, Enabled: en}
			add("flow", bf.Name, "create", func(ctx context.Context, db *store.Store) error { _, err := db.CreateFlow(ctx, f); return err })
			continue
		}
		f := flows[i]
		action := "unchanged"
		if f.Enabled != en || !sameJSON(f.Spec, json.RawMessage(norm)) {
			action = "update"
		}
		f.Spec, f.Enabled = norm, en
		add("flow", bf.Name, action, func(ctx context.Context, db *store.Store) error { _, err := db.UpdateFlow(ctx, f); return err })
	}

	for _, x := range []struct {
		p  processing
		in []bundleRule
	}{{s.calculations(), b.Calculations}, {s.automations(), b.Automations}} {
		have, err := s.db.Processors(ctx, x.p.kind, ws)
		if err != nil {
			return nil, nil, err
		}
		for _, bp := range x.in {
			if err := checkName(x.p.noun, bp.Name); err != nil {
				return nil, nil, err
			}
			where := fmt.Sprintf("%s %q", x.p.noun, bp.Name)
			raw, err := rewriteRefs(bp.Spec, resolve(where))
			if err != nil {
				return nil, nil, err
			}
			norm, sec, err := x.p.checkSpec(ctx, ws, raw)
			if err != nil {
				return nil, nil, prefixInvalid(where, err)
			}
			if sec && !c.can(ws, "admin") {
				return nil, nil, invalid("%s uses ${secret:...}; only workspace admins can apply it", where)
			}
			kind := x.p.kind
			en := bp.Enabled == nil || *bp.Enabled
			i := slices.IndexFunc(have, func(h store.Processor) bool { return h.Name == bp.Name })
			if i < 0 {
				n := store.Processor{WorkspaceID: ws, Name: bp.Name, Spec: norm, Enabled: en}
				add(x.p.noun, bp.Name, "create", func(ctx context.Context, db *store.Store) error {
					_, err := db.CreateProcessor(ctx, kind, n)
					return err
				})
				continue
			}
			h := have[i]
			action := "unchanged"
			if h.Enabled != en || !sameJSON(h.Spec, norm) {
				action = "update"
			}
			h.Spec, h.Enabled = norm, en
			add(x.p.noun, bp.Name, action, func(ctx context.Context, db *store.Store) error {
				_, err := db.UpdateProcessor(ctx, kind, h)
				return err
			})
		}
	}

	rules, err := s.db.AlarmRules(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	for _, ba := range b.AlarmRules {
		if err := checkName("alarm rule", ba.Name); err != nil {
			return nil, nil, err
		}
		raw, err := rewriteRefs(ba.Spec, resolve(fmt.Sprintf("alarm rule %q", ba.Name)))
		if err != nil {
			return nil, nil, err
		}
		spec, err := engine.DecodeAlarmSpec(raw)
		if err != nil {
			return nil, nil, invalid("alarm rule %q: %v", ba.Name, err)
		}
		if usesSecrets(spec) && !c.can(ws, "admin") {
			return nil, nil, invalid("alarm rule %q uses ${secret:...}; only workspace admins can apply it", ba.Name)
		}
		if err := s.eng.CheckScope(ctx, ws, spec.Source.DeviceID); err != nil {
			return nil, nil, prefixInvalid(fmt.Sprintf("alarm rule %q", ba.Name), err)
		}
		norm, _ := json.Marshal(spec)
		en := ba.Enabled == nil || *ba.Enabled
		i := slices.IndexFunc(rules, func(a store.AlarmRule) bool { return a.Name == ba.Name })
		if i < 0 {
			a := store.AlarmRule{WorkspaceID: ws, Name: ba.Name, Spec: norm, Enabled: en}
			add("alarmRule", ba.Name, "create", func(ctx context.Context, db *store.Store) error { _, err := db.CreateAlarmRule(ctx, a); return err })
			continue
		}
		a := rules[i]
		action := "unchanged"
		if a.Enabled != en || !sameJSON(a.Spec, json.RawMessage(norm)) {
			action = "update"
		}
		a.Spec, a.Enabled = norm, en
		add("alarmRule", ba.Name, action, func(ctx context.Context, db *store.Store) error { _, err := db.UpdateAlarmRule(ctx, a); return err })
	}

	plans, err := s.db.ResponsePlans(ctx, []string{ws})
	if err != nil {
		return nil, nil, err
	}
	for _, bp := range b.ResponsePlans {
		if err := checkName("response plan", bp.Name); err != nil {
			return nil, nil, err
		}
		where := fmt.Sprintf("response plan %q", bp.Name)
		raw, err := rewriteRefs(bp.Spec, resolve(where))
		if err != nil {
			return nil, nil, err
		}
		norm, err := s.checkPlan(ctx, ws, raw)
		if err != nil {
			return nil, nil, prefixInvalid(where, err)
		}
		en := bp.Enabled == nil || *bp.Enabled
		i := slices.IndexFunc(plans, func(p store.ResponsePlan) bool { return p.Name == bp.Name })
		if i < 0 {
			p := store.ResponsePlan{WorkspaceID: ws, Name: bp.Name, Spec: norm, Enabled: en}
			add("responsePlan", bp.Name, "create", func(ctx context.Context, db *store.Store) error { _, err := db.CreateResponsePlan(ctx, p); return err })
			continue
		}
		p := plans[i]
		action := "unchanged"
		if p.Enabled != en || !sameJSON(p.Spec, norm) {
			action = "update"
		}
		p.Spec, p.Enabled = norm, en
		add("responsePlan", bp.Name, action, func(ctx context.Context, db *store.Store) error { _, err := db.UpdateResponsePlan(ctx, p); return err })
	}

	dashes, err := s.db.ListDashboards(ctx, []string{ws}, nil)
	if err != nil {
		return nil, nil, err
	}
	for _, bd := range b.Dashboards {
		if err := checkName("dashboard", bd.Name); err != nil {
			return nil, nil, err
		}
		raw, err := rewriteRefs(bd.Spec, resolve(fmt.Sprintf("dashboard %q", bd.Name)))
		if err != nil {
			return nil, nil, err
		}
		in := dashboardInput{Name: bd.Name, Labels: bd.Labels}
		if err := json.Unmarshal(raw, &in.Spec); err != nil {
			return nil, nil, invalid("dashboard %q: %v", bd.Name, err)
		}
		if msg := in.check(); msg != "" {
			return nil, nil, invalid("dashboard %q: %s", bd.Name, msg)
		}
		for _, wd := range in.Spec.Widgets {
			if err := s.eng.CheckScope(ctx, ws, wd.Source.DeviceID); err != nil {
				return nil, nil, prefixInvalid(fmt.Sprintf("dashboard %q", bd.Name), err)
			}
		}
		if in.Labels == nil {
			in.Labels = map[string]string{}
		}
		i := slices.IndexFunc(dashes, func(d model.Dashboard) bool { return d.Name == bd.Name })
		if i < 0 {
			d := model.Dashboard{Resource: model.Resource{OwnerWorkspace: ws, Name: in.Name, Labels: in.Labels}, Spec: in.Spec}
			add("dashboard", bd.Name, "create", func(ctx context.Context, db *store.Store) error { _, err := db.CreateDashboard(ctx, d); return err })
			continue
		}
		d := dashes[i]
		action := "unchanged"
		if !sameJSON(d.Labels, in.Labels) || !sameJSON(d.Spec, in.Spec) {
			action = "update"
			if public, err := s.db.HasPublicLink(ctx, d.ID, s.now()); err != nil {
				return nil, nil, err
			} else if public && !c.can(ws, "admin") {
				return nil, nil, invalid("dashboard %q: %s", bd.Name, publicBoardMsg)
			}
		}
		d.Labels, d.Spec = in.Labels, in.Spec
		add("dashboard", bd.Name, action, func(ctx context.Context, db *store.Store) error {
			_, err := db.UpdateDashboard(ctx, d, nil)
			return err
		})
	}
	return plan, steps, s.planSystems(ctx, c, ws, b, checkName, resolve, add)
}

func prefixInvalid(where string, err error) error {
	var inv *store.InvalidError
	if errors.As(err, &inv) {
		return invalid("%s: %s", where, inv.Msg)
	}
	return err
}
