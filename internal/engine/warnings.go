package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/warning"
)

const (
	// warningBeat is how often a level is written again while nothing changes.
	// Its automations look at that, and what is older no longer counts there.
	warningBeat = time.Minute
	warningAge  = 5 * time.Minute
	// warningRetry is after how long a response is tried again on a device
	// that did not take it.
	warningRetry = 5 * time.Minute

	maxWarningPoints = 20000 // per device and input
	replaySteps      = 3000
	replayStep       = 30 * time.Second
	// MaxReplay is how far back a warning can be tried.
	MaxReplay = 7 * 24 * time.Hour
)

// InputNow is an input as people see it.
type InputNow struct {
	Value   any        `json:"value"`
	At      *time.Time `json:"at,omitempty"`
	From    int        `json:"from"`    // devices with a reading that counts
	Devices int        `json:"devices"` // all that could have one
}

// WarningNow is what the last look at a warning came to.
type WarningNow struct {
	warning.Outcome
	Inputs map[string]InputNow `json:"inputs"`
}

func nowOf(o warning.Outcome, values map[string]warning.Value) WarningNow {
	n := WarningNow{Outcome: o, Inputs: map[string]InputNow{}}
	for k, v := range values {
		in := InputNow{Value: v.Text(), From: v.From, Devices: v.Devices}
		if !v.At.IsZero() {
			in.At = &v.At
		}
		n.Inputs[k] = in
	}
	return n
}

// runWarnings looks at one part of the warnings of systems.
func (e *Engine) runWarnings(ctx context.Context, part, parts int) error {
	list, err := e.db.WarnedSystems(ctx, part, parts)
	if err != nil || len(list) == 0 {
		return err
	}
	b, err := e.newLookup(ctx)
	if err != nil {
		return err
	}
	for _, y := range list {
		if err := e.warn(ctx, b, y); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil {
			// The others must not suffer from one.
			slog.Error("warning not worked out", "system", y.ID, "err", err)
		}
	}
	return nil
}

// RunWarnings looks at all of them once.
func (e *Engine) RunWarnings(ctx context.Context) error { return e.runWarnings(ctx, 0, 1) }

// warn works out the level of one system and keeps its responses up to date.
func (e *Engine) warn(ctx context.Context, b *batch, y store.WarnedSystem) error {
	now := e.Now().UTC().Truncate(time.Millisecond)
	spec := y.Spec.WarningOf(y.Design)
	if spec == nil || y.Spec.WarningMode == model.WarningOff {
		return e.endWarning(ctx, y.ID, now)
	}
	kept, err := e.db.GetWarningState(ctx, y.ID)
	if err != nil {
		return err
	}
	logic, err := warning.Compile(*spec)
	if err != nil {
		return err
	}
	parts, err := b.equipment(ctx, y)
	if err != nil {
		return err
	}
	values, err := e.readInputs(ctx, spec, parts, now)
	if err != nil {
		return err
	}
	manual := kept.State.Manual
	outcome := logic.Step(&kept.State, values, now)
	state := nowOf(outcome, values)

	problem := ""
	if err := e.syncResponses(ctx, y, spec, parts, outcome.Level, now); err != nil {
		if taken(err) || store.Unavailable(err) {
			return err
		}
		problem = err.Error()
	}

	var before WarningNow
	_ = json.Unmarshal(kept.Outcome, &before)
	news := before.Level != state.Level || len(before.Missing) != len(state.Missing)
	for k, v := range state.Inputs {
		news = news || !reflect.DeepEqual(before.Inputs[k].Value, v.Value)
	}
	if news || kept.WrittenAt == nil || now.Sub(*kept.WrittenAt) >= warningBeat {
		out := map[string]any{warning.StreamLevel: float64(outcome.Level), warning.StreamName: spec.LevelName(outcome.Level),
			warning.StreamMissing: float64(len(outcome.Missing))}
		for k, v := range state.Inputs {
			if v.Value != nil {
				out[k] = v.Value
			}
		}
		// Written first: when saving fails, it is worked out again from before.
		if err := e.db.WritePoints(ctx, y.ID, now, out); err != nil {
			return err
		}
		kept.WrittenAt = &now
	}
	if kept.Outcome, err = json.Marshal(state); err != nil {
		return err
	}
	kept.Problem, kept.UpdatedAt = problem, now
	if err := e.db.SaveWarningState(ctx, y.ID, kept, manual); err != nil {
		return err
	}
	if y.Spec.WarningMode != model.WarningOn {
		return nil
	}
	return e.db.RetryResponses(ctx, y.ID, now.Add(-warningRetry), now)
}

// equipment returns what a system is made of, by the key of the part. The map
// goes by the same rules, see overview.System.
func (b *batch) equipment(ctx context.Context, y store.WarnedSystem) (map[string][]model.Resource, error) {
	var here []model.Resource
	if len(y.Spec.Site) > 0 || y.Spec.Whole {
		for _, kind := range []model.Kind{model.KindDevice, model.KindAsset} {
			list, err := b.find(ctx, y.OwnerWorkspace, string(kind), y.Spec.Site)
			if err != nil {
				return nil, err
			}
			here = append(here, list...)
		}
	}
	out, in := map[string][]model.Resource{}, map[string]bool{}
	add := func(part string, r model.Resource) {
		if !slices.ContainsFunc(out[part], func(x model.Resource) bool { return x.ID == r.ID }) {
			out[part] = append(out[part], r)
			in[r.ID] = true
		}
	}
	for _, p := range y.Design.Parts {
		for _, id := range y.Spec.Members[p.Key] {
			r, err := b.resource(ctx, id)
			if err != nil {
				return nil, err
			}
			if r != nil && b.inWorkspace(r.OwnerWorkspace, y.OwnerWorkspace) {
				add(p.Key, *r)
			}
		}
		for _, r := range here {
			if len(p.Labels) > 0 && labelsMatch(r.Labels, p.Labels) {
				add(p.Key, r)
			}
		}
	}
	var rest []model.Resource
	for _, r := range here {
		if !in[r.ID] {
			rest = append(rest, r)
		}
	}
	for _, p := range y.Design.Parts {
		if len(p.Labels) == 0 {
			for _, r := range rest {
				add(p.Key, r)
			}
		}
	}
	return out, nil
}

// only keeps the devices that were chosen, all if none were.
func only(rs []model.Resource, ids []string, labels map[string]string) []model.Resource {
	return slices.DeleteFunc(slices.Clone(rs), func(r model.Resource) bool {
		return len(ids) > 0 && !slices.Contains(ids, r.ID) || !labelsMatch(r.Labels, labels)
	})
}

// readInputs reads the inputs as they are now.
func (e *Engine) readInputs(ctx context.Context, spec *warning.Spec, parts map[string][]model.Resource, now time.Time) (map[string]warning.Value, error) {
	var ids, streams []string
	for _, in := range spec.Inputs {
		if in.Over == 0 && !in.SkipSuspect {
			ids = append(ids, resourceIDs(only(parts[in.Part], in.Devices, nil))...)
			streams = append(streams, in.Stream)
		}
	}
	latest := map[string]map[string]store.RawPoint{}
	if len(ids) > 0 {
		slices.Sort(ids)
		var err error
		if latest, err = e.db.LatestOf(ctx, slices.Compact(ids), streams); err != nil {
			return nil, err
		}
	}
	out := map[string]warning.Value{}
	for _, in := range spec.Inputs {
		var all [][]warning.Reading
		for _, r := range only(parts[in.Part], in.Devices, nil) {
			var list []warning.Reading
			if in.Over == 0 && !in.SkipSuspect {
				if p, ok := latest[r.ID][in.Stream]; ok && !p.Bad() {
					list = append(list, reading(p, now))
				}
			} else {
				pts, err := e.db.RecentPoints(ctx, r.ID, in.Stream, now.Add(-lookback(in)), now, maxWarningPoints)
				if err != nil {
					return nil, err
				}
				for _, p := range pts {
					list = append(list, reading(p, now))
				}
			}
			all = append(all, list)
		}
		out[in.Key] = in.Read(all, now)
	}
	return out, nil
}

func lookback(in warning.Input) time.Duration { return max(in.Over.D(), in.MaxAge.D()) }

// reading takes over a point. A clock that runs ahead does not make it count
// for less.
func reading(p store.RawPoint, now time.Time) warning.Reading {
	r := warning.Reading{TS: p.TS, Value: p.Value(), Suspect: p.Suspect()}
	if r.TS.After(now) {
		r.TS = now
	}
	return r
}

// ---- responses ----

// syncResponses keeps an automation for each response, with the devices it
// goes to now. Those send the commands, or ask a person about them.
func (e *Engine) syncResponses(ctx context.Context, y store.WarnedSystem, spec *warning.Spec, parts map[string][]model.Resource, level int, now time.Time) error {
	have, err := e.db.ResponsesOf(ctx, y.ID)
	if err != nil {
		return err
	}
	on := y.Spec.WarningMode == model.WarningOn
	var problems []error
	for i, r := range spec.Responses {
		k := slices.IndexFunc(have, func(p store.Processor) bool { return p.Response == r.Key })
		raw, err := responseSpec(y, spec, i, parts)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", responseName(r), err))
			continue
		}
		if raw == nil { // nothing to send to
			continue
		}
		name := fmt.Sprintf("%s: %s", y.Name, responseName(r))
		if k < 0 {
			_, err := e.db.CreateResponse(ctx, store.Processor{WorkspaceID: y.OwnerWorkspace, Name: name, Spec: raw, Enabled: on, SystemID: &y.ID, Response: r.Key})
			if err != nil {
				return err
			}
			continue
		}
		p := have[k]
		have = slices.Delete(have, k, k+1)
		same := sameJSON(p.Spec, raw)
		if same && p.Enabled == on && p.Name == name {
			continue
		}
		// What it put up stays while it is still meant to be there. A change
		// of the words replaces it.
		if !on || !same && (!slices.Contains(spec.At(r), level) || dropsDevice(p.Spec, raw)) {
			if err := e.endResponse(ctx, p.ID, "the warning was changed", now); err != nil {
				return err
			}
		}
		p.Name, p.Spec, p.Enabled = name, raw, on
		if _, err := e.db.UpdateProcessor(ctx, store.Automations, p); err != nil {
			return err
		}
	}
	for _, p := range have {
		if err := e.dropResponse(ctx, p.ID, now); err != nil {
			return err
		}
	}
	return errors.Join(problems...)
}

func dropsDevice(old, now json.RawMessage) bool {
	var a, b AutomationSpec
	if json.Unmarshal(old, &a) != nil || json.Unmarshal(now, &b) != nil || len(a.Steps) == 0 || len(b.Steps) == 0 || a.Steps[0].To == nil || b.Steps[0].To == nil {
		return true
	}
	return slices.ContainsFunc(a.Steps[0].To.ResourceIDs, func(id string) bool { return !slices.Contains(b.Steps[0].To.ResourceIDs, id) })
}

// endResponse takes back what a response put up.
func (e *Engine) endResponse(ctx context.Context, automation, why string, now time.Time) error {
	live, err := e.db.LiveIDs(ctx, automation, now)
	if err != nil {
		return err
	}
	for _, id := range live {
		// A device with a tag keeps it until its time is up.
		if _, err := e.db.End(ctx, id, store.Override{Reason: why}, now); err != nil && !errors.Is(err, store.ErrNotFound) && !store.IsBlocked(err) {
			return err
		}
	}
	return nil
}

func (e *Engine) dropResponse(ctx context.Context, automation string, now time.Time) error {
	if err := e.endResponse(ctx, automation, "the warning was changed or switched off", now); err != nil {
		return err
	}
	if err := e.db.DeleteProcessor(ctx, store.Automations, automation); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

func (e *Engine) endWarning(ctx context.Context, system string, now time.Time) error {
	if st, err := e.db.GetWarningState(ctx, system); err != nil {
		return err
	} else if st.UpdatedAt.IsZero() { // it never ran, or was ended before
		return e.StopWarning(ctx, system)
	}
	if err := e.StopWarning(ctx, system); err != nil {
		return err
	}
	if err := e.db.WritePoints(ctx, system, now, map[string]any{warning.StreamLevel: 0.0, warning.StreamName: warning.None}); err != nil {
		return err
	}
	return e.db.ForgetWarning(ctx, system)
}

// StopWarning takes back all that a system's warning put up and drops its
// automations, before the system itself goes.
func (e *Engine) StopWarning(ctx context.Context, system string) error {
	have, err := e.db.ResponsesOf(ctx, system)
	if err != nil {
		return err
	}
	for _, p := range have {
		if err := e.dropResponse(ctx, p.ID, e.Now().UTC()); err != nil {
			return err
		}
	}
	return nil
}

// formulaIn is a formula in a message, too long for a name.
var formulaIn = regexp.MustCompile(`\{\{.*?\}\}`)

func responseName(r warning.Response) string {
	if r.Name != "" {
		return r.Name
	}
	switch r.Action {
	case warning.ActMessage:
		return strings.Join(strings.Fields(formulaIn.ReplaceAllString(r.Text, "…")), " ")
	case warning.ActBeacon:
		return "Flash the beacons"
	case warning.ActCamera:
		return "Turn the cameras to " + r.Preset
	case warning.ActSnapshot:
		return "Take pictures"
	case warning.ActEmail:
		return "Email"
	}
	return "Command " + r.Command
}

// reasonOf is why a beacon flashes. Beacons list their reasons with commas.
func reasonOf(y store.WarnedSystem, r warning.Response) string {
	s := strings.ReplaceAll(y.Name+": "+responseName(r), ",", "")
	if len(s) > 100 {
		s = strings.ToValidUTF8(s[:100], "")
	}
	return s
}

// responseSpec writes a response as an automation on the system's level. It
// returns nil if there is no device for it.
func responseSpec(y store.WarnedSystem, spec *warning.Spec, i int, parts map[string][]model.Resource) (json.RawMessage, error) {
	r := spec.Responses[i]
	levels := spec.At(r)
	// The readings behind the level come along, for the messages and for the
	// person who is asked.
	inputs := map[string]Input{warning.StreamLevel: {Stream: warning.StreamLevel, MaxAge: Duration(warningAge)}, "level": {Stream: warning.StreamName, MaxAge: Duration(warningAge)}}
	for _, in := range spec.Inputs {
		inputs[in.Key] = Input{Stream: in.Key, MaxAge: Duration(warningAge)}
	}
	a := AutomationSpec{Source: Selector{ResourceID: y.ID, Kind: string(model.KindSystem)}, Inputs: inputs, Streams: []string{warning.StreamLevel},
		When: isOneOf(levels), Mode: ModeEvery, Cooldown: Duration(r.Repeat)}
	if r.Repeat == 0 {
		a.Mode = ModeChange
	}
	if r.Action == warning.ActEmail {
		s := Step{Type: StepEmail, Emails: r.Emails, Subject: r.Subject, Text: r.Text}
		if s.Subject == "" {
			s.Subject = "{{device.name}}: {{level}}"
		}
		if s.Text == "" {
			s.Text = "{{device.name}} is at the level {{level}}.\n"
			for _, in := range spec.Inputs {
				name := in.Name
				if name == "" {
					name = in.Key
				}
				s.Text += fmt.Sprintf("\n%s: {{%s}} %s", strings.NewReplacer("{{", "", "}}", "").Replace(name), in.Key, in.Unit)
			}
		}
		a.Steps = []Step{s}
		return compiled(a)
	}
	targets := devicesOf(r, parts)
	if len(targets) == 0 {
		return nil, nil
	}
	s := Step{Type: StepCommand, Command: "write", To: &Target{ResourceIDs: targets, Kind: string(model.KindDevice)},
		Approval: &Approval{Note: "{{device.name}} is at the level {{level}}."}}
	end := &End{When: endsAt(spec, i, parts)}
	switch r.Action {
	case warning.ActMessage:
		value := map[string]any{"text": r.Text, "minutes": r.Minutes, "priority": r.Priority}
		if r.Flash {
			value["beacon"] = true
		}
		s.Params = map[string]any{"stream": "message", "value": value}
	case warning.ActBeacon:
		s.Params = map[string]any{"stream": "beacon", "value": map[string]any{"on": true, "minutes": r.Minutes, "reason": plain(reasonOf(y, r))}}
	case warning.ActCamera:
		s.Command, s.Params = "ptz", map[string]any{"preset": plain(r.Preset)}
		end.Params = map[string]any{"preset": plain(r.EndPreset)}
		if r.EndPreset == "" {
			end = nil
		}
	case warning.ActSnapshot:
		// A picture changes nothing on the road, so nobody is asked.
		s.Command, s.Params, s.Approval, end = "snapshot", map[string]any{}, nil, nil
	case warning.ActCommand:
		s.Command, s.Params = r.Command, r.Params
		if s.Params == nil {
			s.Params = map[string]any{}
		}
		if end.Params = r.EndParams; r.EndParams == nil {
			end = nil
		}
	}
	s.End = end
	a.Steps = []Step{s}
	return compiled(a)
}

// plain keeps text from being read as a template.
func plain(s string) string { return strings.ReplaceAll(s, "{{", "{ {") }

func compiled(a AutomationSpec) (json.RawMessage, error) {
	raw, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	c, err := CompileAutomation(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(c.Spec())
}

func devicesOf(r warning.Response, parts map[string][]model.Resource) []string {
	list := only(parts[r.Part], r.Devices, r.Labels)
	ids := resourceIDs(slices.DeleteFunc(list, func(x model.Resource) bool { return x.Kind != model.KindDevice }))
	slices.Sort(ids)
	return ids
}

func isOneOf(levels []int) string {
	var out []string
	for _, n := range levels {
		out = append(out, fmt.Sprintf("%s == %d", warning.StreamLevel, n))
	}
	return strings.Join(out, " or ")
}

// endsAt says at which levels something is taken back: at all that are not its
// own, except worse ones where other responses do the same on each of its
// devices. There it stays until they replace it, so that a sign is not dark
// while somebody is still asked about the stronger message.
func endsAt(spec *warning.Spec, i int, parts map[string][]model.Resource) string {
	r := spec.Responses[i]
	levels := spec.At(r)
	var ends []int
	for n := 0; n <= len(spec.Levels); n++ {
		if slices.Contains(levels, n) {
			continue
		}
		var others []string
		for _, o := range spec.Responses {
			if o.Key != r.Key && o.Action == r.Action && slices.Contains(spec.At(o), n) {
				others = append(others, devicesOf(o, parts)...)
			}
		}
		alone := slices.ContainsFunc(devicesOf(r, parts), func(id string) bool { return !slices.Contains(others, id) })
		if n < levels[0] || alone {
			ends = append(ends, n)
		}
	}
	return isOneOf(ends)
}

// ResponseTargets returns the devices each response goes to, by its key.
func (e *Engine) ResponseTargets(ctx context.Context, y store.WarnedSystem, spec *warning.Spec) (map[string][]model.Resource, error) {
	b, err := e.newLookup(ctx)
	if err != nil {
		return nil, err
	}
	parts, err := b.equipment(ctx, y)
	if err != nil {
		return nil, err
	}
	out := map[string][]model.Resource{}
	for _, r := range spec.Responses {
		for _, id := range devicesOf(r, parts) {
			x, err := b.resource(ctx, id)
			if err != nil {
				return nil, err
			}
			if x != nil {
				out[r.Key] = append(out[r.Key], *x)
			}
		}
		slices.SortFunc(out[r.Key], func(a, b model.Resource) int { return strings.Compare(a.Name, b.Name) })
	}
	return out, nil
}

// ---- trying it ----

// WarningSpan is a time during which a warning would have been at a level.
type WarningSpan struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Level int       `json:"level"`
	Name  string    `json:"name"`
}

// WarningTrial is what a warning makes of readings. Nothing is kept or sent.
type WarningTrial struct {
	// Now is as if the readings had lasted long enough.
	Now   WarningNow    `json:"now"`
	From  time.Time     `json:"from"`
	To    time.Time     `json:"to"`
	Spans []WarningSpan `json:"spans"` // the oldest first, those without a level too
}

// TryWarning works out a warning for the readings of now, with some of them
// replaced by what if, and for those of the past.
func (e *Engine) TryWarning(ctx context.Context, y store.WarnedSystem, spec *warning.Spec, past time.Duration, whatIf map[string]any) (WarningTrial, error) {
	now := e.Now().UTC()
	t := WarningTrial{From: now, To: now, Spans: []WarningSpan{}}
	b, err := e.newLookup(ctx)
	if err != nil {
		return t, err
	}
	parts, err := b.equipment(ctx, y)
	if err != nil {
		return t, err
	}
	values, err := e.readInputs(ctx, spec, parts, now)
	if err != nil {
		return t, err
	}
	for k, v := range whatIf {
		x := warning.Value{At: now, From: 1, Devices: max(1, values[k].Devices)}
		switch v := v.(type) {
		case float64:
			x.V = v
		case string:
			x.V = []string{v}
		case nil:
			x = warning.Value{Devices: x.Devices}
		default:
			return t, &store.InvalidError{Msg: "try it with numbers and texts"}
		}
		values[k] = x
	}
	at := *spec
	at.Levels = slices.Clone(spec.Levels)
	for i := range at.Levels {
		at.Levels[i].RaiseAfter = 0
	}
	logic, err := warning.Compile(at)
	if err != nil {
		return t, err
	}
	t.Now = nowOf(logic.Step(&warning.State{}, values, now), values)
	if past <= 0 {
		return t, nil
	}
	if logic, err = warning.Compile(*spec); err != nil {
		return t, err
	}
	t.From = now.Add(-min(past, MaxReplay))
	history := map[string][][]warning.Reading{}
	for _, in := range spec.Inputs {
		for _, r := range only(parts[in.Part], in.Devices, nil) {
			pts, err := e.db.RecentPoints(ctx, r.ID, in.Stream, t.From.Add(-lookback(in)), now, maxWarningPoints)
			if err != nil {
				return t, err
			}
			if len(pts) == maxWarningPoints && pts[0].TS.Add(in.Over.D()).After(t.From) {
				t.From = pts[0].TS.Add(in.Over.D()) // the readings are too many to go back further
			}
			list := make([]warning.Reading, len(pts))
			for i, p := range pts {
				list[i] = reading(p, now)
			}
			history[in.Key] = append(history[in.Key], list)
		}
	}
	step := max(replayStep, now.Sub(t.From)/replaySteps)
	var st warning.State
	values = maps.Clone(values)
	for at := t.From; !at.After(now); at = at.Add(step) {
		if err := ctx.Err(); err != nil {
			return t, err
		}
		for _, in := range spec.Inputs {
			values[in.Key] = in.Read(history[in.Key], at)
		}
		n := logic.Step(&st, values, at).Level
		if last := len(t.Spans) - 1; last >= 0 && t.Spans[last].Level == n {
			t.Spans[last].To = at
		} else {
			if last >= 0 {
				t.Spans[last].To = at
			}
			t.Spans = append(t.Spans, WarningSpan{From: at, To: at, Level: n, Name: spec.LevelName(n)})
		}
	}
	return t, nil
}
