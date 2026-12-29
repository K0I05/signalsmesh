package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	runSlots     = 16              // automation runs at once per server
	runLease     = 3 * time.Minute // renewed after every step
	stepTimeout  = 90 * time.Second
	runRetention = 7 * 24 * time.Hour
	maxLogDetail = 500
	maxBody      = 256 << 10
)

// runRetries are the waits before a failed run is tried again.
var runRetries = []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// AI answers the AI step of automations.
type AI interface {
	// Ask returns the fields, or {"text": answer} when there are none. An
	// error made with Permanent is not tried again.
	Ask(ctx context.Context, ws, model, prompt string, fields []AIField) (map[string]any, error)
}

type permanentError struct{ error }

func (p permanentError) Unwrap() error { return p.error }

// Permanent marks an error that trying again cannot fix.
func Permanent(err error) error { return permanentError{err} }

// ---- Deciding to run ----

// consider checks an automation's condition for one change and queues a
// run when it should fire.
func (b *batch) consider(ctx context.Context, a *automation, r *model.Resource, it store.QueueItem) error {
	fresh := freshOf(it)
	active, firedAt, retryAt, err := b.e.db.AutomationActive(ctx, a.ID, r.ID)
	if err != nil {
		return err
	}
	if a.when != nil {
		env, err := b.env(ctx, a.WorkspaceID, r, it.TS, fresh, a.inputs, a.whenVars)
		if err != nil {
			return err
		}
		if it.Kind == "alarm" {
			env["event"] = it.Values
		}
		v, err := a.when.Eval(env)
		if err != nil {
			b.count(store.Automations, a.ID, 0, fmt.Errorf("%s: when: %w", r.Name, err))
			return nil
		}
		if !expr.Truthy(v) {
			if active {
				return b.e.db.EndCondition(ctx, a.ID, r.ID, b.now)
			}
			return nil
		}
	}
	// A hold that kept it from acting is over: it need not wait any longer.
	retry := retryAt != nil && !b.now.Before(*retryAt)
	if a.spec.Mode == ModeChange && active && !retry {
		return nil
	}
	if firedAt != nil && b.now.Sub(*firedAt) < a.spec.Cooldown.D() && !retry {
		// Not marked active: if the condition still holds after the
		// cooldown, it fires then.
		return nil
	}
	n, err := b.e.db.RunsSince(ctx, a.ID, b.now.Add(-time.Hour))
	if err != nil {
		return err
	}
	if n >= a.spec.MaxPerHour {
		b.count(store.Automations, a.ID, 0, fmt.Errorf("limit of %d runs per hour reached; runs are being skipped", a.spec.MaxPerHour))
		return nil
	}
	env, err := b.env(ctx, a.WorkspaceID, r, it.TS, fresh, a.inputs, nil)
	if err != nil {
		return err
	}
	if it.Kind == "alarm" {
		env["event"] = it.Values
	}
	st := runState{Vars: packVars(env), TS: it.TS}
	state, err := json.Marshal(st)
	if err != nil {
		return err
	}
	spec, _ := json.Marshal(a.spec)
	err = b.e.db.CreateRun(ctx, store.Run{AutomationID: a.ID, ResourceID: r.ID, TS: it.TS, Spec: spec, State: state,
		Trail: append(slices.Clone(it.Trail.IDs), a.ID)}, it.ID, b.now)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted meanwhile
	}
	if err == nil {
		b.count(store.Automations, a.ID, 1, nil)
	}
	return err
}

// ---- Running ----

// runState is a run's memory between attempts. Steps are numbered in the
// order they are reached; those before Done are not repeated.
type runState struct {
	Vars     map[string]any `json:"vars"`
	TS       time.Time      `json:"ts"`
	Done     int            `json:"done"`
	Branches []bool         `json:"branches,omitempty"` // what the finished if steps decided
	Waited   bool           `json:"waited,omitempty"`   // read the inputs again before going on
	// SentTo are the devices that the step after Done went to without asking,
	// while it still waits for an answer about others.
	SentTo []string `json:"sentTo,omitempty"`
}

// packVars prepares variables for JSON. Lists of samples keep their times.
func packVars(env map[string]any) map[string]any {
	out := make(map[string]any, len(env))
	for k, v := range env {
		if s, ok := v.(expr.Series); ok {
			pts := make([][2]any, len(s))
			for i, p := range s {
				pts[i] = [2]any{p.TS.UnixMilli(), p.Value}
			}
			v = map[string]any{"$series": pts}
		}
		out[k] = v
	}
	return out
}

func unpackVars(vars map[string]any) map[string]any {
	out := make(map[string]any, len(vars))
	for k, v := range vars {
		if m, ok := v.(map[string]any); ok {
			if pts, ok := m["$series"].([]any); ok {
				s := make(expr.Series, 0, len(pts))
				for _, p := range pts {
					if xy, ok := p.([]any); ok && len(xy) == 2 {
						ms, _ := xy[0].(float64)
						s = append(s, expr.Point{TS: time.UnixMilli(int64(ms)).UTC(), Value: xy[1]})
					}
				}
				v = s
			}
		}
		out[k] = v
	}
	return out
}

// logEntry is one line of a run's log.
type logEntry struct {
	At     time.Time `json:"at"`
	Step   string    `json:"step"`
	Detail string    `json:"detail,omitempty"`
	Error  string    `json:"error,omitempty"`
}

// runLoop starts due automation runs. Every server does this; the database
// hands each run to one of them.
func (e *Engine) runLoop(ctx context.Context) {
	slots := make(chan struct{}, runSlots)
	var wg sync.WaitGroup
	defer wg.Wait()
	for ctx.Err() == nil {
		if free := runSlots - len(slots); free > 0 && e.member.id.Load() != 0 {
			runs, err := e.db.TakeRuns(ctx, e.member.id.Load(), e.Now().UTC(), runLease, free)
			if err != nil && ctx.Err() == nil {
				slog.Error("automation runs not loaded", "err", err)
				e.member.renew.Store(true)
			}
			for _, r := range runs {
				slots <- struct{}{}
				wg.Go(func() {
					defer func() { <-slots }()
					e.run(ctx, r)
				})
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(queueIdle):
		}
	}
}

// RunDue carries out every automation run that is due and waits for them.
func (e *Engine) RunDue(ctx context.Context) (int, error) {
	runs, err := e.db.TakeRuns(ctx, e.member.id.Load(), e.Now().UTC(), runLease, 1000)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	for _, r := range runs {
		wg.Add(1)
		go func() { defer wg.Done(); e.run(ctx, r) }()
	}
	wg.Wait()
	return len(runs), nil
}

// errWaiting stops a run at a wait step.
var errWaiting = errors.New("waiting")

// executor walks a run's steps.
type executor struct {
	e    *Engine
	b    *batch
	a    *automation
	res  *model.Resource
	run  *store.Run
	st   runState
	env  map[string]any
	log  []logEntry
	seq  int  // number of the step being looked at
	dry  bool // only describe what would happen
	last string

	branches int // if steps passed so far
}

func (e *Engine) run(ctx context.Context, r store.Run) {
	x := &executor{e: e, run: &r}
	err := x.resume(ctx)
	if ctx.Err() != nil || taken(err) {
		return // shutting down, or given up; another server goes on
	}
	now := e.Now().UTC()
	switch {
	case errors.Is(err, errWaiting):
		// saved by the wait step
		return
	case err == nil, errors.Is(err, errEnded):
		r.Status, r.Error, r.FinishedAt = "done", "", &now
	default:
		x.log = append(x.log, logEntry{At: now, Step: x.last, Error: trimDetail(err.Error())})
		r.Error = trimDetail(err.Error())
		r.Attempts++
		var p permanentError
		if errors.As(err, &p) || r.Attempts > len(runRetries) {
			r.Status, r.FinishedAt = "failed", &now
		} else {
			r.Status, r.NextAt = "queued", now.Add(runRetries[r.Attempts-1])
		}
	}
	x.pack()
	if err = e.db.SaveRun(ctx, r); store.Unavailable(err) {
		err = e.db.SaveRun(ctx, r)
	}
	if taken(err) {
		return
	} else if err != nil && ctx.Err() == nil {
		slog.Error("automation run not saved", "run", r.ID, "err", err)
		e.member.renew.Store(true)
	}
	if r.Status == "failed" {
		if err := e.db.CountRuns(ctx, store.Automations, r.AutomationID, 0, now, r.ResourceName+": "+r.Error); err != nil {
			slog.Error("automation error not saved", "run", r.ID, "err", err)
		}
	}
}

func (x *executor) resume(ctx context.Context) error {
	a, err := CompileAutomation(x.run.Spec)
	if err != nil {
		return Permanent(err)
	}
	x.a = a
	if err := json.Unmarshal(x.run.State, &x.st); err != nil {
		return Permanent(err)
	}
	_ = json.Unmarshal(x.run.Log, &x.log)
	p, err := x.e.db.GetProcessor(ctx, store.Automations, x.run.AutomationID)
	if err != nil {
		return err
	}
	a.Processor = p
	if !p.Enabled {
		return Permanent(errors.New("the automation was paused before this run finished"))
	}
	if x.b, err = x.e.newLookup(ctx); err != nil {
		return err
	}
	if x.res, err = x.b.resource(ctx, x.run.ResourceID); err != nil {
		return err
	}
	if x.res == nil || !x.b.inWorkspace(x.res.OwnerWorkspace, a.WorkspaceID) {
		return Permanent(errors.New("the device is gone"))
	}
	x.env = unpackVars(x.st.Vars)
	if x.st.Waited {
		if err := x.refresh(ctx); err != nil {
			return err
		}
	}
	if x.st.Done == 0 && len(x.log) == 0 && x.suspect() {
		x.log = append(x.log, logEntry{At: x.e.Now().UTC(), Step: "readings", Detail: "The quality checks marked a reading that started this as suspect"})
	}
	return x.steps(ctx, a.spec.Steps)
}

// suspect reports whether what started the run may be wrong.
func (x *executor) suspect() bool {
	if doubtful(x.env) {
		return true
	}
	event, _ := x.env["event"].(map[string]any)
	return event["suspect"] == true
}

// newLookup is a batch without calculations or automations.
func (e *Engine) newLookup(ctx context.Context) (*batch, error) {
	parents, err := e.db.WorkspaceParents(ctx)
	return &batch{e: e, now: e.Now().UTC(), parents: parents, res: map[string]*model.Resource{}, trees: map[string][]string{},
		labelled: map[string][]model.Resource{}, stats: map[string]*runStats{}}, err
}

// refresh reads the inputs again after a wait, so that later steps see how
// things are now.
func (x *executor) refresh(ctx context.Context) error {
	x.st.TS = x.b.now
	env, err := x.b.env(ctx, x.a.WorkspaceID, x.res, x.st.TS, fresh{}, x.a.inputs, nil)
	if err != nil {
		return err
	}
	for k, v := range env {
		x.env[k] = v
	}
	x.st.Waited = false
	return nil
}

func (x *executor) pack() {
	if x.env != nil {
		x.st.Vars = packVars(x.env)
	}
	if raw, err := json.Marshal(x.st); err == nil {
		x.run.State = raw
	}
	if len(x.log) > 100 {
		x.log = x.log[len(x.log)-100:]
	}
	x.run.Log, _ = json.Marshal(x.log)
}

// save stores progress and renews the claim.
func (x *executor) save(ctx context.Context) error {
	x.run.NextAt = x.e.Now().UTC().Add(runLease)
	x.pack()
	return x.e.db.SaveRun(ctx, *x.run)
}

func trimDetail(s string) string {
	if r := []rune(s); len(r) > maxLogDetail {
		return string(r[:maxLogDetail]) + "…"
	}
	return s
}

func (x *executor) steps(ctx context.Context, steps []Step) error {
	for _, s := range steps {
		n := x.seq
		x.seq++
		if s.Type == StepIf {
			yes, err := x.branch(n, s)
			if err != nil {
				return err
			}
			next := s.Else
			if yes {
				next = s.Then
			}
			if err := x.steps(ctx, next); err != nil {
				return err
			}
			continue
		}
		if n < x.st.Done {
			continue
		}
		x.last = s.Type
		if s.Approval != nil && !x.dry {
			if err := x.approval(ctx, n, s); err != nil {
				return err
			}
			continue
		}
		if s.Type == StepCommand && !x.dry {
			if err := x.command(ctx, n, s); err != nil {
				return err
			}
			continue
		}
		detail, err := x.step(ctx, s)
		waiting := errors.Is(err, errWaiting)
		if err != nil && !waiting {
			return err
		}
		x.st.Done = n + 1
		x.log = append(x.log, logEntry{At: x.e.Now().UTC(), Step: s.Type, Detail: trimDetail(detail)})
		if x.dry {
			continue
		}
		if waiting {
			x.st.Waited = true
			x.run.Status = "waiting"
			x.run.NextAt = x.e.Now().UTC().Add(s.For.D())
			x.pack()
			if err := x.e.db.SaveRun(ctx, *x.run); err != nil {
				return err
			}
			return errWaiting
		}
		if s.Type != StepSet {
			if err := x.save(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *executor) branch(n int, s Step) (bool, error) {
	if n < x.st.Done && x.branches < len(x.st.Branches) {
		// Decided in an earlier attempt; values may have changed since.
		yes := x.st.Branches[x.branches]
		x.branches++
		return yes, nil
	}
	x.last = StepIf
	v, err := x.eval(s.When)
	if err != nil {
		return false, err
	}
	yes := expr.Truthy(v)
	x.st.Branches = append(x.st.Branches, yes)
	x.branches++
	x.st.Done = n + 1
	word := "no"
	if yes {
		word = "yes"
	}
	x.log = append(x.log, logEntry{At: x.e.Now().UTC(), Step: StepIf, Detail: trimDetail(s.When + ": " + word)})
	return yes, nil
}

func (x *executor) eval(src string) (any, error) {
	p, err := expr.Parse(src)
	if err != nil {
		return nil, Permanent(err)
	}
	v, err := p.Eval(x.env)
	if err != nil {
		return nil, Permanent(err)
	}
	return v, nil
}

func (x *executor) fill(v any) (any, error) {
	out, err := expr.Fill(v, x.env)
	if err != nil {
		return nil, Permanent(err)
	}
	return out, nil
}

func (x *executor) step(ctx context.Context, s Step) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	switch s.Type {
	case StepSet:
		v, err := x.eval(s.Expr)
		if err != nil {
			return "", err
		}
		x.env[s.Name] = v
		return s.Name + " = " + show(v), nil
	case StepWait:
		return "for " + s.For.D().String(), errWaiting
	case StepAI:
		return x.ask(ctx, s)
	case StepWrite:
		return x.write(ctx, s)
	case StepCommand:
		return x.tryCommand(ctx, s)
	case StepWebhook:
		return x.webhook(ctx, s)
	case StepEmail:
		return x.email(ctx, s)
	}
	return "", Permanent(fmt.Errorf("unknown step %q", s.Type))
}

func show(v any) string {
	if v == nil {
		return "null"
	}
	return expr.Text(v)
}

func (x *executor) ask(ctx context.Context, s Step) (string, error) {
	prompt, err := x.fill(s.Prompt)
	if err != nil {
		return "", err
	}
	if x.dry {
		none := map[string]any{"text": nil}
		for _, f := range s.Fields {
			none[f.Name] = nil
		}
		x.env[s.Name] = none
		return "would ask: " + expr.Text(prompt), nil
	}
	if x.e.AI == nil {
		return "", Permanent(errors.New("AI is not set up on this server"))
	}
	ans, err := x.e.AI.Ask(ctx, x.a.WorkspaceID, s.Model, expr.Text(prompt), s.Fields)
	if err != nil {
		return "", err
	}
	x.env[s.Name] = ans
	return s.Name + " = " + show(ans), nil
}

func names(rs []model.Resource) string {
	var out []string
	for i, r := range rs {
		if i == 5 {
			out = append(out, fmt.Sprintf("and %d more", len(rs)-5))
			break
		}
		out = append(out, r.Name)
	}
	return strings.Join(out, ", ")
}

func (x *executor) targets(ctx context.Context, t *Target) ([]model.Resource, error) {
	rs, err := x.b.targets(ctx, x.a.WorkspaceID, t, x.res)
	if err == nil && len(rs) == 0 {
		err = Permanent(errors.New("no device or asset matches the target"))
	}
	return rs, err
}

func (x *executor) write(ctx context.Context, s Step) (string, error) {
	v, err := x.eval(s.Expr)
	if err != nil {
		return "", err
	}
	out := Output{Stream: s.Stream, Attribute: s.Attribute, Scope: s.Scope}
	if v == nil {
		return out.name() + " skipped: no value", nil
	}
	o := results{suspect: x.suspect()}
	if err := o.add(out, v); err != nil {
		return "", Permanent(err)
	}
	rs, err := x.targets(ctx, s.To)
	if err != nil {
		return "", err
	}
	detail := fmt.Sprintf("%s = %s on %s", out.name(), show(v), names(rs))
	if x.dry {
		return "would write " + detail, nil
	}
	err = x.e.write(store.WithTrail(ctx, store.Trail{IDs: x.run.Trail}), rs, x.st.TS, o)
	var bad evalError
	if errors.As(err, &bad) {
		err = Permanent(err)
	}
	return detail, err
}

// prepare fills in a command and finds the devices it goes to.
func (x *executor) prepare(ctx context.Context, s Step) (json.RawMessage, []model.Resource, error) {
	params := any(map[string]any{})
	if s.Params != nil {
		given, err := x.knownLines(s)
		if err != nil {
			return nil, nil, err
		}
		if params, err = x.fill(given); err != nil {
			return nil, nil, err
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, nil, Permanent(err)
	}
	if len(raw) > 64<<10 {
		return nil, nil, Permanent(errors.New("params are larger than 64 KiB"))
	}
	rs, err := x.targets(ctx, s.To)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rs {
		if r.Kind != model.KindDevice {
			return nil, nil, Permanent(fmt.Errorf("%s is not a device", r.Name))
		}
		if r.DeviceTypeID == nil {
			continue
		}
		t, err := x.e.db.GetDeviceType(ctx, *r.DeviceTypeID)
		if err != nil {
			return nil, nil, err
		}
		if len(t.Spec.Commands) > 0 && !slices.ContainsFunc(t.Spec.Commands, func(c model.CommandSpec) bool { return c.Name == s.Command }) {
			return nil, nil, Permanent(fmt.Errorf("device type %s does not declare the command %s", t.Name, s.Command))
		}
	}
	return raw, rs, nil
}

// knownLines returns the params of a command. From the text for a message sign
// it takes out the lines with a value that is not known now, because "FOG  M"
// tells drivers nothing.
func (x *executor) knownLines(s Step) (any, error) {
	value, _ := s.Params["value"].(map[string]any)
	text, _ := value["text"].(string)
	if s.Command != "write" || s.Params["stream"] != "message" || !strings.Contains(text, "{{") {
		return s.Params, nil
	}
	if _, err := expr.ParseTemplate(text); err != nil {
		return nil, Permanent(err)
	}
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		t, err := expr.ParseTemplate(line)
		if err != nil {
			return s.Params, nil // an expression over several lines
		}
		if t.Known(x.env) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return nil, Permanent(errors.New("every line of the message has a value that is not known now"))
	}
	value, params := maps.Clone(value), maps.Clone(s.Params)
	value["text"] = strings.Join(lines, "\n")
	params["value"] = value
	return params, nil
}

// tryCommand says what a command step would do.
func (x *executor) tryCommand(ctx context.Context, s Step) (string, error) {
	raw, rs, err := x.prepare(ctx, s)
	if err != nil {
		return "", err
	}
	detail := fmt.Sprintf("%s %s to %s", s.Command, raw, names(rs))
	if s.Approval != nil {
		return "would ask for approval to send " + detail, nil
	}
	return "would send " + detail, nil
}

// command carries out a command step. All devices get the command, or none
// and the step is tried again. That the step is done is saved together with
// the commands, so that they are not sent twice when this server stops here.
func (x *executor) command(ctx context.Context, n int, s Step) error {
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	raw, rs, err := x.prepare(ctx, s)
	if err != nil {
		return err
	}
	detail := fmt.Sprintf("%s %s to %s", s.Command, raw, names(rs))
	holds, err := x.e.db.Holds(ctx, resourceIDs(rs), x.e.Now().UTC())
	if err != nil {
		return err
	}
	if len(holds) > 0 {
		rs = slices.DeleteFunc(rs, func(r model.Resource) bool { _, held := holds[r.ID]; return held })
		if detail = "nothing sent: " + heldText(holds); len(rs) > 0 {
			detail = fmt.Sprintf("%s %s to %s; not sent: %s", s.Command, raw, names(rs), heldText(holds))
		}
	}
	if len(rs) > 0 {
		var blocked string
		if rs, blocked, err = x.unblocked(ctx, s, raw, rs); err != nil {
			return err
		}
		if blocked != "" {
			if detail = "nothing sent: " + blocked; len(rs) > 0 {
				detail = fmt.Sprintf("%s %s to %s; not sent: %s", s.Command, raw, names(rs), blocked)
			}
			if len(holds) > 0 {
				detail += "; " + heldText(holds)
			}
		}
	}
	done, lines := x.st.Done, len(x.log)
	x.st.Done = n + 1
	x.note(detail)
	x.run.NextAt = x.e.Now().UTC().Add(runLease)
	x.pack()
	err = x.e.db.InTx(ctx, func(tx *store.Store) error {
		for _, r := range rs {
			if _, err := tx.CreateCommand(ctx, store.Command{ResourceID: r.ID, Name: s.Command, Params: raw}, s.TTL.D()); err != nil {
				return err
			}
		}
		return tx.SaveRun(ctx, *x.run)
	})
	if err != nil {
		x.st.Done, x.log = done, x.log[:lines]
	}
	return err
}

func (x *executor) webhook(ctx context.Context, s Step) (string, error) {
	body := s.Body
	if body == nil {
		vals := map[string]any{}
		for k := range x.a.inputs {
			vals[k] = "{{" + k + "}}"
		}
		body = map[string]any{"automation": x.a.Name, "ts": "{{ts}}", "device": "{{device}}", "values": vals}
		if x.a.spec.On == OnAlarm {
			body.(map[string]any)["event"] = "{{event}}"
		}
	}
	filled, err := x.fill(body)
	if err != nil {
		return "", err
	}
	var raw []byte
	ctype := "application/json"
	if text, ok := filled.(string); ok {
		raw, ctype = []byte(text), "text/plain; charset=utf-8"
	} else if raw, err = json.Marshal(filled); err != nil {
		return "", Permanent(err)
	}
	if len(raw) > maxBody {
		return "", Permanent(errors.New("the body is larger than 256 KiB"))
	}
	if x.dry {
		return fmt.Sprintf("would %s to %s: %s", s.Method, s.URL, raw), nil
	}
	// Secrets go into the address and headers only, and never into a
	// template, so device data cannot name one.
	target, err := x.e.Secrets.Expand(ctx, x.a.WorkspaceID, s.URL)
	if err != nil {
		return "", Permanent(err)
	}
	req, err := http.NewRequestWithContext(ctx, s.Method, target, bytes.NewReader(raw))
	if err != nil {
		return "", Permanent(errors.New("the address is not valid"))
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "SignalsMesh")
	// The same for every attempt, so receivers can ignore repeats.
	req.Header.Set("Idempotency-Key", fmt.Sprintf("%s-%d", x.run.ID, x.seq))
	for k, v := range s.Headers {
		if v, err = x.e.Secrets.Expand(ctx, x.a.WorkspaceID, v); err != nil {
			return "", Permanent(err)
		}
		req.Header.Set(k, v)
	}
	c := x.e.HTTP
	if c == nil {
		c = defaultHTTP
	}
	res, err := c.Do(req)
	if err != nil {
		var ue interface{ Unwrap() error }
		if errors.As(err, &ue) { // without the address, which may hold a secret
			err = ue.Unwrap()
		}
		return "", fmt.Errorf("webhook failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	x.meter(ctx)
	if res.StatusCode >= 300 {
		err := fmt.Errorf("webhook answered %s", res.Status)
		if res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout && res.StatusCode != http.StatusTooManyRequests {
			err = Permanent(err)
		}
		return "", err
	}
	return s.Method + " answered " + res.Status, nil
}

func (x *executor) email(ctx context.Context, s Step) (string, error) {
	filled, err := x.fill([]any{s.Subject, s.Text})
	if err != nil {
		return "", err
	}
	parts := filled.([]any)
	m := Mail{To: s.Emails, Subject: expr.Text(parts[0]), Text: expr.Text(parts[1])}
	detail := fmt.Sprintf("%q to %s", m.Subject, strings.Join(m.To, ", "))
	if x.dry {
		return "would send " + detail, nil
	}
	if err := x.e.sendMail(x.a.WorkspaceID, m); err != nil {
		return "", err
	}
	x.meter(ctx)
	return detail, nil
}

func (x *executor) meter(ctx context.Context) {
	if err := x.e.db.CountNotification(ctx, x.a.WorkspaceID); err != nil {
		slog.Warn("notification metering failed", "err", err)
	}
}

// ---- Trying things out ----

// Trial is what a calculation or automation would do for a device now.
type Trial struct {
	TS         time.Time      `json:"ts"`
	Inputs     map[string]any `json:"inputs"`
	Holds      bool           `json:"holds"` // the condition is true, or there is none
	Members    *int           `json:"members,omitempty"`
	Streams    map[string]any `json:"streams,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
	Targets    []string       `json:"targets,omitempty"`
	Steps      []logEntry     `json:"steps,omitempty"`
	Error      string         `json:"error,omitempty"`
	// Quality is what quality checks make of the last days' readings.
	Quality *quality.Report `json:"quality,omitempty"`
}

// replayed is how far back quality checks are tried, and with how many
// values at most.
const (
	replayed    = 7 * 24 * time.Hour
	replayedMax = 200_000
)

// replay runs quality checks over the stored readings of a device, as if
// they came in now. Neighbours are left out, as are the decisions of people.
func (e *Engine) replay(ctx context.Context, spec *quality.Spec, resourceID string, now time.Time) (*quality.Report, error) {
	attrs, err := e.db.AttributesOf(ctx, []string{resourceID}, []string{quality.LimitsKey})
	if err != nil {
		return nil, err
	}
	p := &quality.Profile{Spec: spec}
	if a, ok := attrs[resourceID][store.ScopeServer+"/"+quality.LimitsKey]; ok {
		p.Changes, _ = quality.ParseChanges(a.Value) // the device page tells what is wrong with it
	}
	samples, cut, err := e.db.SamplesOf(ctx, resourceID, now.Add(-replayed), now, replayedMax)
	if err != nil {
		return nil, err
	}
	r := p.Replay(samples)
	r.From, r.To, r.Cut = now.Add(-replayed), now, cut
	if cut && len(samples) > 0 {
		r.From = samples[0].TS
	}
	return &r, nil
}

func (e *Engine) trialResource(ctx context.Context, ws, resourceID string) (*batch, *model.Resource, error) {
	b, err := e.newLookup(ctx)
	if err != nil {
		return nil, nil, err
	}
	r, err := b.resource(ctx, resourceID)
	if err != nil {
		return nil, nil, err
	}
	if r == nil || !b.inWorkspace(r.OwnerWorkspace, ws) {
		return nil, nil, &store.InvalidError{Msg: "resource " + resourceID + " is not in this workspace or its children"}
	}
	return b, r, nil
}

func (t *Trial) fail(err error) error {
	var bad evalError
	var perm permanentError
	if errors.As(err, &bad) || errors.As(err, &perm) {
		t.Error = err.Error()
		return nil
	}
	return err
}

// TryCalc works a calculation out for one of its sources with the values it
// has now, writing nothing.
func (e *Engine) TryCalc(ctx context.Context, ws string, c *calculation, resourceID string) (Trial, error) {
	t := Trial{}
	b, r, err := e.trialResource(ctx, ws, resourceID)
	if err != nil {
		return t, err
	}
	c.WorkspaceID = ws
	t.TS, t.Holds = b.now, true
	if c.spec.Kind == CalcQuality {
		t.Quality, err = e.replay(ctx, c.spec.Quality, resourceID, b.now)
		return t, err
	}
	targets, err := b.targets(ctx, ws, c.spec.To, r)
	if err != nil {
		return t, err
	}
	for _, x := range targets {
		t.Targets = append(t.Targets, x.Name)
	}
	var o results
	switch c.spec.Kind {
	case CalcRollup:
		if len(targets) == 0 {
			t.Error = "no device or asset matches the target"
			return t, nil
		}
		var n int
		o, t.TS, n, err = b.combineMembers(ctx, c, &targets[0])
		t.Members = &n
	case CalcGeofence:
		o, t.Inputs, err = b.geofence(ctx, c, r, t.TS, fresh{})
	case CalcLevels:
		o, t.Inputs, err = b.tryLevels(ctx, c, r, t.TS)
	default:
		o, t.Inputs, err = b.expressions(ctx, c, r, t.TS, fresh{})
		if c.when != nil && err == nil {
			v, _ := c.when.Eval(t.Inputs)
			t.Holds = expr.Truthy(v)
		}
		for k := range t.Inputs { // results feed later results; do not list them twice
			if _, ok := c.inputs[k]; !ok {
				delete(t.Inputs, k)
			}
		}
	}
	t.Inputs = plainInputs(t.Inputs)
	t.Streams = o.streams
	for scope, vals := range o.attrs {
		for k, v := range vals {
			if t.Attributes == nil {
				t.Attributes = map[string]any{}
			}
			t.Attributes[scope+"/"+k] = v
		}
	}
	return t, t.fail(err)
}

// TryAutomation shows whether an automation's condition holds for a device
// now and what each step would do. Nothing is sent or written.
func (e *Engine) TryAutomation(ctx context.Context, ws string, a *automation, resourceID string) (Trial, error) {
	t := Trial{}
	b, r, err := e.trialResource(ctx, ws, resourceID)
	if err != nil {
		return t, err
	}
	a.WorkspaceID = ws
	t.TS, t.Holds = b.now, true
	env, err := b.env(ctx, ws, r, t.TS, fresh{}, a.inputs, nil)
	if err != nil {
		return t, err
	}
	t.Inputs = plainInputs(env)
	if a.spec.On == OnAlarm {
		env["event"] = map[string]any{"kind": "raised", "alarm": "Example", "severity": "warning", "value": nil}
	}
	if a.when != nil {
		v, err := a.when.Eval(env)
		if err != nil {
			t.Error = "when: " + err.Error()
			return t, nil
		}
		t.Holds = expr.Truthy(v)
	}
	x := &executor{e: e, b: b, a: a, res: r, run: &store.Run{}, env: env, dry: true, st: runState{TS: t.TS}}
	err = x.steps(ctx, a.spec.Steps)
	t.Steps = x.log
	return t, t.fail(err)
}

func plainInputs(env map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range env {
		if k == "ts" || k == "device" || k == doubt {
			continue
		}
		if s, ok := v.(expr.Series); ok {
			vals := make([]any, len(s))
			for i, p := range s {
				vals[i] = p.Value
			}
			v = vals
		}
		out[k] = v
	}
	return out
}

// CheckRefs checks that every device or asset a compiled calculation or
// automation names belongs to the workspace or its children.
func (e *Engine) CheckRefs(ctx context.Context, ws string, p interface{ refs() []string }) error {
	return e.CheckScope(ctx, ws, p.refs()...)
}
