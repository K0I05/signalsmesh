package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/warning"
)

// warningResponse is what some equipment does, as people see it.
type warningResponse struct {
	Key          string     `json:"key"`
	AutomationID string     `json:"automationId,omitempty"` // once the engine made one
	Targets      []warnedAt `json:"targets"`
	Asks         bool       `json:"asks"` // false: it never needs a yes
	Automatic    bool       `json:"automatic"`
	SetBy        string     `json:"setBy,omitempty"`
	SetAt        *time.Time `json:"setAt,omitempty"`
	CanSet       bool       `json:"canSet"`
	LastRunAt    *time.Time `json:"lastRunAt,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
}

type warnedAt struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// loadWarned returns a system with its design to people of its workspace.
func (s *Server) loadWarned(w http.ResponseWriter, r *http.Request, c *caller, edit bool) (store.WarnedSystem, bool) {
	y, ok := s.loadSystem(w, r, c, edit)
	if !ok {
		return store.WarnedSystem{}, false
	}
	if !c.visibleWorkspace(y.OwnerWorkspace) {
		// It is shared with them. How it works is not.
		writeError(w, http.StatusForbidden, "the warning is only for people of the system's workspace")
		return store.WarnedSystem{}, false
	}
	out, err := s.db.WarnedSystem(r.Context(), y.ID)
	if err != nil {
		s.fail(w, r, err)
		return out, false
	}
	return out, true
}

func (s *Server) getWarning(w http.ResponseWriter, r *http.Request, c *caller) {
	if y, ok := s.loadWarned(w, r, c, false); ok {
		s.showWarning(w, r, c, y)
	}
}

// showWarning answers with a system's warning: its logic, what the last look
// at the readings came to, and what each response does and may do.
func (s *Server) showWarning(w http.ResponseWriter, r *http.Request, c *caller, y store.WarnedSystem) {
	ctx, now := r.Context(), s.now()
	out := struct {
		Mode      string              `json:"mode"`
		Own       bool                `json:"own"`      // false: it follows the template
		Template  *warning.Spec       `json:"template"` // of the design, which it follows or could
		Warning   *warning.Spec       `json:"warning"`
		Now       json.RawMessage     `json:"now,omitempty"`
		Since     *time.Time          `json:"since,omitempty"`
		LookedAt  *time.Time          `json:"lookedAt,omitempty"`
		Problem   string              `json:"problem,omitempty"`
		Manual    *warning.Manual     `json:"manual,omitempty"`
		CanEdit   bool                `json:"canEdit"`
		CanLevel  bool                `json:"canLevel"`
		Responses []warningResponse   `json:"responses"`
		Changes   []store.LevelChange `json:"changes"`
	}{Mode: y.Spec.WarningMode, Own: y.Spec.Warning != nil, Template: y.Design.Warning, Warning: y.Spec.WarningOf(y.Design),
		CanEdit: c.can(y.OwnerWorkspace, "editor"), Responses: []warningResponse{}, Changes: []store.LevelChange{}}
	if out.Warning == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	st, err := s.db.GetWarningState(ctx, y.ID)
	if err == nil && !st.UpdatedAt.IsZero() && len(st.Outcome) > 2 {
		out.Now, out.Problem, out.LookedAt = st.Outcome, st.Problem, &st.UpdatedAt
		if !st.State.Since.IsZero() {
			out.Since = &st.State.Since
		}
	}
	if m := st.State.Manual; m != nil && now.Before(m.Until) {
		out.Manual = m
	}
	if err == nil {
		out.Changes, err = s.db.LevelChanges(ctx, y.ID, now.Add(-7*24*time.Hour), now, 50)
	}
	seen := map[string]bool{}
	if err == nil {
		out.Responses, err = s.responses(ctx, c, y, out.Warning, seen)
	}
	if err == nil {
		out.CanLevel, err = s.maySetLevel(ctx, c, y, out.Responses, seen)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out.Changes = nonNil(out.Changes)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) responses(ctx context.Context, c *caller, y store.WarnedSystem, spec *warning.Spec, seen map[string]bool) ([]warningResponse, error) {
	have, err := s.db.ResponsesOf(ctx, y.ID)
	if err != nil {
		return nil, err
	}
	targets, err := s.eng.ResponseTargets(ctx, y, spec)
	if err != nil {
		return nil, err
	}
	out := []warningResponse{}
	for _, x := range spec.Responses {
		v := warningResponse{Key: x.Key, Targets: []warnedAt{}, Asks: x.Asks()}
		for _, t := range targets[x.Key] {
			v.Targets = append(v.Targets, warnedAt{t.ID, t.Name})
		}
		if i := slices.IndexFunc(have, func(p store.Processor) bool { return p.Response == x.Key }); i >= 0 {
			p := have[i]
			v.AutomationID, v.LastRunAt, v.LastError = p.ID, p.LastRunAt, p.LastError
			set, err := s.db.AutomaticOf(ctx, p.ID)
			if err != nil {
				return nil, err
			}
			if a, ok := set[y.ID]; ok && v.Asks {
				v.Automatic, v.SetBy, v.SetAt = true, a.SetBy, &a.SetAt
			}
			if v.Asks {
				may, err := s.mayAutomate(ctx, c, y.OwnerWorkspace, targets[x.Key], seen)
				if err != nil {
					return nil, err
				}
				v.CanSet = may || v.Automatic && c.can(y.OwnerWorkspace, "editor")
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// maySetLevel reports whether the caller may set the level by hand: whoever may
// send commands to all equipment that then does something.
func (s *Server) maySetLevel(ctx context.Context, c *caller, y store.WarnedSystem, list []warningResponse, seen map[string]bool) (bool, error) {
	var a store.Approval
	for _, x := range list {
		for _, t := range x.Targets {
			a.Targets = append(a.Targets, store.ApprovalTarget{ID: t.ID})
		}
	}
	if len(a.Targets) == 0 {
		return c.can(y.OwnerWorkspace, "editor"), nil
	}
	return s.mayDecide(ctx, c, a, seen)
}

// setWarning changes the logic of a system's warning and whether it is on.
func (s *Server) setWarning(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadWarned(w, r, c, true)
	if !ok {
		return
	}
	var in struct {
		Mode    string        `json:"mode"`
		Warning *warning.Spec `json:"warning"` // null: that of the template
	}
	if !decode(w, r, &in) {
		return
	}
	was := y.Spec.WarningMode
	y.Spec.WarningMode, y.Spec.Warning = in.Mode, in.Warning
	next := systemInput{WorkspaceID: y.OwnerWorkspace, Name: y.Name, Labels: y.Labels, TemplateID: y.TemplateID, Spec: y.Spec}
	design, err := s.designFor(r.Context(), c, next)
	if err == nil {
		err = s.checkSystem(r.Context(), &next, design)
	}
	if !s.valid(w, r, err) {
		return
	}
	y.Spec = next.Spec
	if _, err := s.db.UpdateSystem(r.Context(), y.System); err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, y.OwnerWorkspace, "system.warning", "system:"+y.ID, nil, map[string]any{"mode": in.Mode, "before": was})
	s.showWarning(w, r, c, y)
}

// setWarningLevel has a person set the level for a while, or leave it to the
// readings again.
func (s *Server) setWarningLevel(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadWarned(w, r, c, false)
	if !ok {
		return
	}
	var in struct {
		Level  *string `json:"level"` // key, "none", or null for what the readings say
		For    string  `json:"for"`
		Reason string  `json:"reason"`
	}
	if !decode(w, r, &in) || !checkReason(w, &in.Reason) {
		return
	}
	spec := y.Spec.WarningOf(y.Design)
	if spec == nil || y.Spec.WarningMode == model.WarningOff {
		writeError(w, http.StatusConflict, "the warning is off")
		return
	}
	seen := map[string]bool{}
	list, err := s.responses(r.Context(), c, y, spec, seen)
	may := false
	if err == nil {
		may, err = s.maySetLevel(r.Context(), c, y, list, seen)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !may {
		writeError(w, http.StatusForbidden, "you may not send commands to every device of this warning")
		return
	}
	var m *warning.Manual
	detail := map[string]any{"level": nil, "reason": in.Reason}
	if in.Level != nil {
		if spec.Number(*in.Level) == 0 && *in.Level != warning.None {
			writeError(w, http.StatusBadRequest, "there is no such level")
			return
		}
		dur, ok := holdFor(w, in.For)
		if !ok {
			return
		}
		now := s.now().UTC()
		m = &warning.Manual{Level: *in.Level, Until: now.Add(dur), By: c.user.Email, Reason: in.Reason, SetAt: now}
		detail["level"], detail["until"] = m.Level, m.Until
	}
	if err := s.db.SetWarningLevel(r.Context(), y.ID, m, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, y.OwnerWorkspace, "system.warning_level", "system:"+y.ID, nil, detail)
	s.showWarning(w, r, c, y)
}

// tryWarning works a warning out for the readings of now, some of them
// replaced, and for those of the past. Nothing is kept or sent.
func (s *Server) tryWarning(w http.ResponseWriter, r *http.Request, c *caller) {
	y, ok := s.loadWarned(w, r, c, true)
	if !ok {
		return
	}
	var in struct {
		Warning *warning.Spec  `json:"warning"` // null: the one it has
		Hours   float64        `json:"hours"`
		Values  map[string]any `json:"values"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Hours < 0 || in.Hours > engine.MaxReplay.Hours() {
		writeError(w, http.StatusBadRequest, "hours is from 0 to 168")
		return
	}
	y.Spec.Warning, y.Spec.WarningMode = in.Warning, model.WarningWatch
	next := systemInput{WorkspaceID: y.OwnerWorkspace, Name: y.Name, Labels: y.Labels, TemplateID: y.TemplateID, Spec: y.Spec}
	design, err := s.designFor(r.Context(), c, next)
	if err == nil {
		err = s.checkSystem(r.Context(), &next, design)
	}
	if !s.valid(w, r, err) {
		return
	}
	y.Spec = next.Spec
	spec := y.Spec.WarningOf(y.Design)
	for k := range in.Values {
		if !slices.ContainsFunc(spec.Inputs, func(x warning.Input) bool { return x.Key == k }) {
			writeError(w, http.StatusBadRequest, "there is no input "+strings.ToValidUTF8(k, ""))
			return
		}
	}
	out, err := s.eng.TryWarning(r.Context(), y, spec, time.Duration(in.Hours*float64(time.Hour)), in.Values)
	if !s.valid(w, r, err) {
		return
	}
	// What it would do now, with the readings filled in.
	does := []map[string]any{}
	targets, err := s.eng.ResponseTargets(r.Context(), y, spec)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	env := map[string]any{"level": spec.LevelName(out.Now.Level)}
	for k, v := range out.Now.Inputs {
		env[k] = v.Value
	}
	for _, x := range spec.Responses {
		if !slices.Contains(spec.At(x), out.Now.Level) {
			continue
		}
		to := []warnedAt{}
		for _, t := range targets[x.Key] {
			to = append(to, warnedAt{t.ID, t.Name})
		}
		text := x.Text
		if t, err := expr.ParseTemplate(x.Text); err == nil {
			if v, err := t.Value(env); err == nil {
				text = fmt.Sprint(v)
			}
		}
		does = append(does, map[string]any{"key": x.Key, "targets": to, "text": text})
	}
	writeJSON(w, http.StatusOK, struct {
		engine.WarningTrial
		Does []map[string]any `json:"does"`
	}{out, does})
}
