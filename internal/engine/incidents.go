package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Unattended is how long what incidents do to devices is kept up without
// anyone writing or doing something about them.
const Unattended = 12 * time.Hour

// Severities of incidents, the least first. Traffic agencies tell them apart
// by how long lanes will be blocked: up to half an hour, up to two, longer.
var Severities = []string{"minor", "intermediate", "major"}

var incidentKind = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidIncidentKind reports whether s names a kind of incident, like "crash".
func ValidIncidentKind(s string) bool { return incidentKind.MatchString(s) }

const (
	maxPlanActions = 50
	maxPlanTasks   = 100
)

// PlanSpec is a prepared response to incidents.
type PlanSpec struct {
	About string `json:"about,omitempty"`
	// Kinds and From say for which incidents the plan is suggested: those of
	// one of the kinds (empty: any) and at least that severity.
	Kinds    []string      `json:"kinds,omitempty"`
	From     string        `json:"from,omitempty"`
	Actions  []PlanAction  `json:"actions,omitempty"`
	Tasks    []string      `json:"tasks,omitempty"`
	Contacts []PlanContact `json:"contacts,omitempty"`
}

// PlanAction is a command for the devices around an incident. Texts in
// Params may contain {{ expression }} with incident, labels (the
// incident's), device and attributes (the device's).
type PlanAction struct {
	Title   string         `json:"title"`
	To      *Target        `json:"to"` // as seen from the incident, by its labels
	Command string         `json:"command"`
	Params  map[string]any `json:"params,omitempty"`
	// Undo are the params of the command that takes it back. Sign messages
	// and timing plans need none.
	Undo map[string]any `json:"undo,omitempty"`
	TTL  Duration       `json:"ttl,omitempty"`
}

// PlanContact is someone to call.
type PlanContact struct {
	Name  string `json:"name"`
	Role  string `json:"role,omitempty"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
}

var planVars = []string{"incident", "labels", "device", "attributes"}

// DecodePlan parses and validates a plan, filling defaults.
func DecodePlan(raw json.RawMessage) (PlanSpec, error) {
	var p PlanSpec
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("invalid plan: %w", err)
	}
	if len(p.About) > 2000 {
		return p, errors.New("about is at most 2000 characters")
	}
	for _, k := range p.Kinds {
		if !ValidIncidentKind(k) {
			return p, fmt.Errorf("kind %q: use lower-case letters, digits and -", k)
		}
	}
	if p.From != "" && !slices.Contains(Severities, p.From) {
		return p, errors.New("from is minor, intermediate or major")
	}
	if len(p.Actions)+len(p.Tasks)+len(p.Contacts) == 0 {
		return p, errors.New("give at least one action, task or contact")
	}
	if len(p.Actions) > maxPlanActions || len(p.Tasks) > maxPlanTasks || len(p.Contacts) > maxPlanTasks {
		return p, fmt.Errorf("a plan has at most %d actions, %d tasks and %d contacts", maxPlanActions, maxPlanTasks, maxPlanTasks)
	}
	for i := range p.Actions {
		if err := p.Actions[i].check(); err != nil {
			return p, fmt.Errorf("action %d: %w", i+1, err)
		}
	}
	for i, t := range p.Tasks {
		if p.Tasks[i] = strings.TrimSpace(t); p.Tasks[i] == "" || len(t) > 300 {
			return p, fmt.Errorf("task %d: give a text of at most 300 characters", i+1)
		}
	}
	for i, c := range p.Contacts {
		if err := c.Check(); err != nil {
			return p, fmt.Errorf("contact %d: %w", i+1, err)
		}
	}
	return p, nil
}

func (a *PlanAction) check() error {
	if a.Title = strings.TrimSpace(a.Title); a.Title == "" || len(a.Title) > 200 {
		return errors.New("title is required (max 200 characters)")
	}
	if !model.ValidCommandName(a.Command) {
		return errors.New("command needs the command's name")
	}
	if a.Command == OTACommand {
		return errors.New("firmware updates are sent with a rollout")
	}
	if a.To == nil {
		return errors.New("to says which devices it goes to")
	}
	if a.To.Kind == "" {
		a.To.Kind = string(model.KindDevice)
	}
	if err := a.To.validate(); err != nil {
		return err
	}
	if a.To.Kind != string(model.KindDevice) {
		return errors.New("commands go to devices")
	}
	if a.TTL == 0 {
		a.TTL = Duration(5 * time.Minute)
	}
	if a.TTL.D() < 10*time.Second || a.TTL.D() > 7*24*time.Hour {
		return errors.New("ttl must be between 10s and 168h")
	}
	for _, params := range []map[string]any{a.Params, a.Undo} {
		vars, err := expr.CheckTemplates(params)
		if err != nil {
			return err
		}
		for _, v := range vars {
			if !slices.Contains(planVars, v) {
				return fmt.Errorf("unknown name %q: use %s", v, strings.Join(planVars, ", "))
			}
		}
	}
	return nil
}

// Check validates a contact.
func (c PlanContact) Check() error {
	if strings.TrimSpace(c.Name) == "" || len(c.Name) > 200 || len(c.Role) > 200 || len(c.Phone) > 50 {
		return errors.New("name is required; name and role are at most 200 characters, phone 50")
	}
	if c.Email != "" {
		if _, err := mail.ParseAddress(c.Email); err != nil {
			return fmt.Errorf("%q is not an email address", c.Email)
		}
	}
	return nil
}

// Fits reports whether the plan is suggested for an incident.
func (p PlanSpec) Fits(i store.Incident) bool {
	return (len(p.Kinds) == 0 || slices.Contains(p.Kinds, i.Kind)) && slices.Index(Severities, i.Severity) >= slices.Index(Severities, p.From)
}

// ProposedAction is an action of a plan for one device, as it would be sent.
// With a Problem it can't be.
type ProposedAction struct {
	Title   string          `json:"title"`
	Device  *model.Resource `json:"-"` // nil when no device fits
	Command string          `json:"command"`
	Params  json.RawMessage `json:"params,omitempty"`
	Undo    json.RawMessage `json:"undo,omitempty"`
	TTL     Duration        `json:"ttl"`
	Problem string          `json:"problem,omitempty"`
}

// Surroundings is what a plan can reach from an incident.
type Surroundings interface {
	// Device returns a device by its ID, nil when it is out of reach.
	Device(ctx context.Context, id string) (*model.Resource, error)
	// Devices lists those with all the labels.
	Devices(ctx context.Context, labels map[string]string) ([]model.Resource, error)
	Attributes(ctx context.Context, d model.Resource) ([]store.Attribute, error)
}

// Propose works out what a plan would send for an incident.
func (p PlanSpec) Propose(ctx context.Context, i store.Incident, near Surroundings) ([]ProposedAction, error) {
	out := []ProposedAction{}
	for _, a := range p.Actions {
		found, lacks, err := a.To.around(ctx, i.Labels, near)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			out = append(out, ProposedAction{Title: a.Title, Command: a.Command, TTL: a.TTL, Problem: lacks})
		}
		for _, d := range found {
			q := ProposedAction{Title: a.Title, Device: &d, Command: a.Command, TTL: a.TTL}
			attrs := map[string]any{}
			list, err := near.Attributes(ctx, d)
			if err != nil {
				return nil, err
			}
			for _, scope := range []string{store.ScopeClient, store.ScopeShared, store.ScopeServer} { // ours win over the device's own
				for _, x := range list {
					if x.Scope == scope {
						attrs[x.Key] = attrValue(x.Value)
					}
				}
			}
			env := map[string]any{"labels": i.Labels, "attributes": attrs, "device": map[string]any{"name": d.Name, "labels": d.Labels},
				"incident": map[string]any{"number": float64(i.Number), "title": i.Title, "kind": i.Kind, "severity": i.Severity, "location": i.Location, "lanes": i.Lanes}}
			fill := func(v map[string]any) json.RawMessage {
				if v == nil || q.Problem != "" {
					return nil
				}
				var raw json.RawMessage
				full, err := fillWhole(v, env)
				if err == nil {
					raw, err = json.Marshal(full)
				}
				if err != nil {
					q.Problem = err.Error()
				}
				return raw
			}
			q.Params, q.Undo = fill(a.Params), fill(a.Undo)
			if q.Params == nil && q.Problem == "" {
				q.Params = json.RawMessage(`{}`)
			}
			out = append(out, q)
		}
	}
	return out, nil
}

// around finds the devices t means for something with the labels. Without
// any, it says what is missing.
func (t *Target) around(ctx context.Context, labels map[string]string, near Surroundings) (found []model.Resource, lacks string, err error) {
	if t.ResourceID != "" {
		d, err := near.Device(ctx, t.ResourceID)
		if err != nil || d == nil {
			return nil, "the device is gone, or out of reach of this workspace", err
		}
		return []model.Resource{*d}, "", nil
	}
	v, ok := labels[t.Label]
	if !ok {
		return nil, fmt.Sprintf("the incident has no label %s to find the devices by", t.Label), nil
	}
	want := map[string]string{}
	maps.Copy(want, t.Labels)
	want[t.Label] = v
	var words []string
	for _, k := range slices.Sorted(maps.Keys(want)) {
		words = append(words, k+"="+want[k])
	}
	found, err = near.Devices(ctx, want)
	return found, "no device has the labels " + strings.Join(words, ", "), err
}

// fillWhole fills templates in, and fails when one has no value: a command
// with a gap in it must not be sent.
func fillWhole(v any, env map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		rest := x
		for {
			_, after, ok := strings.Cut(rest, "{{")
			if !ok {
				break
			}
			inner, after, _ := strings.Cut(after, "}}")
			t, err := expr.Fill("{{"+inner+"}}", env)
			if err != nil {
				return nil, err
			}
			if t == nil || t == "" {
				return nil, fmt.Errorf("%s is not set", strings.TrimSpace(inner))
			}
			rest = after
		}
		return expr.Fill(x, env)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			var err error
			if out[i], err = fillWhole(x[i], env); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for _, k := range slices.Sorted(maps.Keys(x)) {
			var err error
			if out[k], err = fillWhole(x[k], env); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}
