package api

import (
	"context"
	"fmt"
	"slices"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

type bundleTemplate struct {
	Name   string             `json:"name"`
	Design model.SystemDesign `json:"design"`
}

// bundleSystem names its template, of this workspace or of one it is in, and
// has its equipment as "@name".
type bundleSystem struct {
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels,omitempty"`
	Template string            `json:"template,omitempty"`
	Spec     model.SystemSpec  `json:"spec"`
}

// mapMembers replaces the equipment picked by hand with fn's result, also that
// which the system's own warning names.
func mapMembers(spec model.SystemSpec, fn func(string) (string, error)) (model.SystemSpec, error) {
	each := func(ids []string) ([]string, error) {
		if ids == nil {
			return nil, nil
		}
		out := make([]string, len(ids))
		for i, id := range ids {
			v, err := fn(id)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	if spec.Warning != nil {
		w := *spec.Warning
		w.Inputs, w.Responses = slices.Clone(w.Inputs), slices.Clone(w.Responses)
		if err := w.EachDevice(each); err != nil {
			return spec, err
		}
		spec.Warning = &w
	}
	if len(spec.Members) == 0 {
		return spec, nil
	}
	out := map[string][]string{}
	for key, ids := range spec.Members {
		var err error
		if out[key], err = each(ids); err != nil {
			return spec, err
		}
	}
	spec.Members = out
	return spec, nil
}

// bundleSystems adds the system templates and systems of a workspace.
func (s *Server) bundleSystems(ctx context.Context, ws string, b *Bundle, toName func(string) (string, error)) error {
	templates, err := s.db.SystemTemplates(ctx, []string{ws})
	if err != nil {
		return err
	}
	for _, t := range templates {
		b.SystemTemplates = append(b.SystemTemplates, bundleTemplate{Name: t.Name, Design: t.Design})
	}
	systems, err := s.db.Systems(ctx, []string{ws})
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, y := range systems {
		spec, err := mapMembers(y.Spec, toName)
		if err != nil {
			return err
		}
		out := bundleSystem{Name: y.Name, Labels: y.Labels, Spec: spec}
		if y.TemplateID != nil {
			if names[*y.TemplateID] == "" {
				t, err := s.db.GetSystemTemplate(ctx, *y.TemplateID)
				if err != nil {
					return err
				}
				names[t.ID] = t.Name
			}
			out.Template = names[*y.TemplateID]
		}
		b.Systems = append(b.Systems, out)
	}
	return nil
}

// planSystems plans the system templates and systems of a bundle.
func (s *Server) planSystems(ctx context.Context, c *caller, ws string, b Bundle, checkName func(kind, name string) error,
	resolve func(where string) func(string) (string, error), add func(kind, name, action string, step applyStep)) error {
	if len(b.SystemTemplates)+len(b.Systems) == 0 {
		return nil
	}
	// The nearest one of a name counts: of the bundle, of the workspace, or
	// of one it is in. Those that are made now get their ID on the way.
	known := map[string]*model.SystemTemplate{}
	for _, id := range slices.Backward(c.chain(ws)) {
		list, err := s.db.SystemTemplates(ctx, []string{id})
		if err != nil {
			return err
		}
		for _, t := range list {
			known[t.Name] = &t
		}
	}
	for _, bt := range b.SystemTemplates {
		if err := checkName("system template", bt.Name); err != nil {
			return err
		}
		if err := checkDesign(&bt.Design); err != nil {
			return prefixInvalid(fmt.Sprintf("system template %q", bt.Name), err)
		}
		t := known[bt.Name]
		if t == nil || t.OwnerWorkspace != ws {
			t = &model.SystemTemplate{Resource: model.Resource{OwnerWorkspace: ws, Name: bt.Name}, Design: bt.Design}
			known[bt.Name] = t
			add("systemTemplate", bt.Name, "create", func(ctx context.Context, db *store.Store) error {
				made, err := db.CreateSystemTemplate(ctx, *t)
				t.ID = made.ID
				return err
			})
			continue
		}
		action := "unchanged"
		if !sameJSON(t.Design, bt.Design) {
			action = "update"
		}
		t.Design = bt.Design
		add("systemTemplate", bt.Name, action, func(ctx context.Context, db *store.Store) error {
			_, err := db.UpdateSystemTemplate(ctx, *t)
			return err
		})
	}
	have, err := s.db.Systems(ctx, []string{ws})
	if err != nil {
		return err
	}
	for _, bs := range b.Systems {
		if err := checkName("system", bs.Name); err != nil {
			return err
		}
		where := fmt.Sprintf("system %q", bs.Name)
		spec, err := mapMembers(bs.Spec, resolve(where))
		if err != nil {
			return err
		}
		in := systemInput{WorkspaceID: ws, Name: bs.Name, Labels: bs.Labels, Spec: spec}
		var t *model.SystemTemplate
		var design *model.SystemDesign
		if bs.Template != "" {
			if t = known[bs.Template]; t == nil {
				return invalid("%s: no system template named %q", where, bs.Template)
			}
			design = &t.Design
		}
		if err := s.checkSystem(ctx, &in, design); err != nil {
			return prefixInvalid(where, err)
		}
		if in.Labels == nil {
			in.Labels = map[string]string{}
		}
		follow := func(y model.System) model.System {
			y.TemplateID = nil
			if t != nil {
				y.TemplateID = &t.ID
			}
			y.Labels, y.Spec = in.Labels, in.Spec
			return y
		}
		i := slices.IndexFunc(have, func(y model.System) bool { return y.Name == bs.Name })
		if i < 0 {
			y := model.System{Resource: model.Resource{OwnerWorkspace: ws, Name: in.Name}}
			add("system", bs.Name, "create", func(ctx context.Context, db *store.Store) error {
				_, err := db.CreateSystem(ctx, follow(y))
				return err
			})
			continue
		}
		y, action := have[i], "unchanged"
		same := (y.TemplateID == nil) == (t == nil) && (t == nil || *y.TemplateID == t.ID)
		if !same || !sameJSON(y.Labels, in.Labels) || !sameJSON(y.Spec, in.Spec) {
			action = "update"
		}
		add("system", bs.Name, action, func(ctx context.Context, db *store.Store) error {
			_, err := db.UpdateSystem(ctx, follow(y))
			return err
		})
	}
	return nil
}
