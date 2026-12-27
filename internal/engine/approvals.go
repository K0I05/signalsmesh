package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// errEnded ends a run early without a failure.
var errEnded = errors.New("ended")

// approval carries out a command that a person decides on. The first time it
// asks and has the run wait; when the run goes on, it looks for the answer.
// The command itself is sent by the answer, in the person's name (see
// store.Decide). Only store.SendAutomatic sends one that was not approved,
// and that checks that someone allowed it.
func (x *executor) approval(ctx context.Context, n int, s Step) error {
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	now := x.e.Now().UTC()
	a, err := x.e.db.ApprovalOf(ctx, x.run.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		return x.route(ctx, n, s, now)
	} else if err != nil {
		return err
	}
	if a.Status == store.ApprovalPending && now.Before(a.ExpiresAt) {
		x.waitUntil(a.ExpiresAt)
		if err := x.e.db.SaveRun(ctx, *x.run); err != nil {
			return err
		}
		return errWaiting
	}
	if a.Status == store.ApprovalPending {
		if _, err := x.e.db.ExpireApproval(ctx, a, now); err != nil {
			return err
		}
		// Someone may have answered at the last moment.
		if a, err = x.e.db.GetApproval(ctx, a.ID); err != nil {
			return err
		}
	}
	switch a.Status {
	case store.ApprovalApproved:
		by := "approved by " + a.DecidedByName
		if !sameJSON(a.Params, a.SentParams) {
			by += ", who changed it"
		}
		x.st.Done, x.st.SentTo = n+1, nil
		x.note(fmt.Sprintf("%s: %s %s to %s", by, a.Command, a.SentParams, targetNames(a.Targets)))
		return x.save(ctx)
	case store.ApprovalRejected:
		x.note("turned down by " + a.DecidedByName + reasonText(a.Reason))
	case store.ApprovalWithdrawn:
		x.note("no longer needed" + reasonText(a.Reason))
	default:
		x.note("nobody answered in time")
		held, err := x.holds()
		if err != nil {
			return err
		}
		if held && now.Sub(x.run.CreatedAt) < maxAnswerTime {
			return x.route(ctx, n, s, now)
		}
	}
	return x.unanswered(ctx, n)
}

// unanswered ends a run whose question got no yes. If the command went to
// other devices without asking, the run goes on.
func (x *executor) unanswered(ctx context.Context, n int) error {
	if len(x.st.SentTo) == 0 {
		return errEnded
	}
	x.st.Done, x.st.SentTo = n+1, nil
	return x.save(ctx)
}

// route sends the command at once where that is allowed, and asks a person
// about the rest. A device on hold gets nothing without a person's word: what
// was taken back there is not even asked again.
func (x *executor) route(ctx context.Context, n int, s Step, now time.Time) error {
	raw, all, err := x.prepare(ctx, s)
	if err != nil {
		return err
	}
	all, blocked, err := x.unblocked(ctx, s, raw, all)
	if err != nil {
		return err
	}
	if blocked != "" {
		x.note("not sent: " + blocked)
		if len(all) == 0 {
			return x.unanswered(ctx, n)
		}
	}
	for range 3 {
		auto, err := x.e.db.IsAutomatic(ctx, x.a.ID, x.res.ID)
		if err != nil {
			return err
		}
		holds, err := x.e.db.Holds(ctx, resourceIDs(all), now)
		if err != nil {
			return err
		}
		var free, ask []model.Resource
		var waits []string // what gets it by itself after a hold
		for _, r := range all {
			h, held := holds[r.ID]
			switch {
			case slices.Contains(x.st.SentTo, r.ID):
			case held && slices.Contains(h.Automations, x.a.ID):
				waits = append(waits, r.ID)
			case auto && !held:
				free = append(free, r)
			default:
				ask = append(ask, r)
				if held && auto {
					waits = append(waits, r.ID)
				}
			}
		}
		if len(free) > 0 {
			err := x.sendNow(ctx, n, s, raw, free, now)
			if errors.Is(err, store.ErrConflict) {
				continue // someone just changed what is allowed
			} else if err != nil {
				return err
			}
		}
		if len(waits) > 0 {
			if err := x.e.db.RetryAfterHolds(ctx, x.a.ID, x.res.ID, waits, now); err != nil {
				return err
			}
		}
		if len(ask) == 0 {
			if len(waits) > 0 {
				x.note("nothing sent: " + heldText(holds))
			}
			return x.unanswered(ctx, n)
		}
		if err = x.propose(ctx, n, s, raw, ask, now); errors.Is(err, errEnded) {
			return x.unanswered(ctx, n)
		}
		return err
	}
	return errors.New("what may be sent without asking keeps changing")
}

// unblocked leaves out the devices that take no such command now, because of a
// tag or an interlock, and says why. Nothing is sent to them later either: a
// tag that comes off must not start anything by itself.
func (x *executor) unblocked(ctx context.Context, s Step, raw json.RawMessage, rs []model.Resource) ([]model.Resource, string, error) {
	var free []model.Resource
	var whys []string
	for _, r := range rs {
		why, err := x.e.db.Blocked(ctx, r.ID, s.Command, raw)
		if err != nil {
			return nil, "", err
		}
		if why == "" {
			free = append(free, r)
		} else {
			whys = append(whys, why)
		}
	}
	return free, strings.Join(whys, "; "), nil
}

// sendNow sends the command without asking.
func (x *executor) sendNow(ctx context.Context, n int, s Step, raw json.RawMessage, rs []model.Resource, now time.Time) error {
	a, err := x.record(n, s, raw, rs, now)
	if err != nil {
		return err
	}
	before, lines := x.st.SentTo, len(x.log)
	x.st.SentTo = append(slices.Clone(before), resourceIDs(rs)...)
	x.note(fmt.Sprintf("sent without asking: %s %s to %s", s.Command, raw, names(rs)))
	x.run.NextAt = now.Add(runLease)
	x.pack()
	err = x.e.db.SendAutomatic(ctx, a, *x.run, x.whileHeld())
	if err == nil {
		return nil
	}
	x.st.SentTo, x.log = before, x.log[:lines]
	if errors.Is(err, store.ErrNotFound) {
		return x.tooLate(ctx)
	}
	return err
}

// whileHeld is whether what it does depends on the condition still holding.
func (x *executor) whileHeld() bool { return x.a.when != nil && x.a.spec.On == OnData }

// tooLate ends a run whose condition ended before it got to act.
func (x *executor) tooLate(ctx context.Context) error {
	x.note("no longer needed: the condition ended")
	if err := x.e.db.ForgetFired(ctx, x.a.ID, x.res.ID); err != nil {
		return err
	}
	return errEnded
}

func resourceIDs(rs []model.Resource) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.ID
	}
	return out
}

// heldText says which devices are on hold.
func heldText(holds map[string]store.Hold) string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(holds)) {
		h := holds[id]
		out = append(out, fmt.Sprintf("%s keeps automatic commands off %s until %s", h.SetBy, h.DeviceName, h.Until.UTC().Format("Jan 2 15:04 MST")))
	}
	return strings.Join(out, "; ")
}

// endLive takes back what an automation did about a device where its end has
// come.
func (b *batch) endLive(ctx context.Context, a *automation, r *model.Resource, it store.QueueItem) error {
	live, err := b.e.db.LiveOf(ctx, a.ID, r.ID, b.now)
	if err != nil {
		return err
	}
	for _, l := range live {
		inputs := maps.Clone(a.inputs)
		p, err := parseUsing(l.EndWhen, inputs)
		if err != nil {
			b.count(store.Automations, a.ID, 0, fmt.Errorf("%s: end.when: %w", r.Name, err))
			continue
		}
		var fresh map[string]any
		if it.Kind == "data" {
			fresh = it.Values
		}
		env, err := b.env(ctx, a.WorkspaceID, r, it.TS, fresh, inputs, p.Vars())
		if err != nil {
			return err
		}
		v, err := p.Eval(env)
		if err != nil {
			b.count(store.Automations, a.ID, 0, fmt.Errorf("%s: end.when: %w", r.Name, err))
			continue
		}
		if !expr.Truthy(v) {
			continue
		}
		if _, err := b.e.db.End(ctx, l.ID, store.Override{Reason: "no longer needed"}, b.now); store.IsBlocked(err) {
			// It stays in effect, and is tried again with the next reading.
			b.count(store.Automations, a.ID, 0, fmt.Errorf("not taken back: %w", err))
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// holds reports whether the automation's condition is true for the values
// the inputs have now. Without a condition there is nothing to go by.
func (x *executor) holds() (bool, error) {
	if x.a.when == nil || x.a.spec.On == OnAlarm {
		return false, nil
	}
	v, err := x.a.when.Eval(x.env)
	if err != nil {
		return false, Permanent(err)
	}
	return expr.Truthy(v), nil
}

// record is a command as it is kept, whether it is asked or sent.
func (x *executor) record(n int, s Step, raw json.RawMessage, rs []model.Resource, now time.Time) (store.Approval, error) {
	note, err := x.fill(s.Approval.Note)
	if err != nil {
		return store.Approval{}, err
	}
	values := plainInputs(x.env)
	for k, v := range values {
		if _, input := x.a.inputs[k]; !input {
			delete(values, k)
		} else if _, list := v.([]any); list {
			delete(values, k)
		}
	}
	vals, err := json.Marshal(values)
	if err != nil {
		return store.Approval{}, Permanent(err)
	}
	a := store.Approval{WorkspaceID: x.a.WorkspaceID, AutomationID: &x.a.ID, AutomationName: x.a.Name, Step: n,
		ResourceID: &x.res.ID, ResourceName: x.res.Name, Note: trimDetail(expr.Text(note)), Values: vals, Command: s.Command, Params: raw,
		TTL: s.TTL.D(), CreatedAt: now, ExpiresAt: now.Add(s.Approval.Within.D())}
	for _, r := range rs {
		a.Targets = append(a.Targets, store.ApprovalTarget{ID: r.ID, Name: r.Name})
	}
	if s.End != nil {
		a.EndWhen = s.End.When
		if s.End.Params != nil {
			undo, err := x.fill(s.End.Params)
			if err != nil {
				return a, err
			}
			if a.Undo, err = json.Marshal(undo); err != nil {
				return a, Permanent(err)
			}
		}
	}
	return a, nil
}

func (x *executor) propose(ctx context.Context, n int, s Step, raw json.RawMessage, rs []model.Resource, now time.Time) error {
	a, err := x.record(n, s, raw, rs, now)
	if err != nil {
		return err
	}
	lines := len(x.log)
	x.note(fmt.Sprintf("asked for approval to send %s %s to %s", s.Command, raw, names(rs)))
	x.waitUntil(a.ExpiresAt)
	if err = x.e.db.Propose(ctx, a, *x.run, x.whileHeld()); err == nil {
		return errWaiting
	}
	x.log = x.log[:lines]
	switch {
	case errors.Is(err, store.ErrConflict):
		x.note("the same question already waits for an answer")
		return errEnded
	case errors.Is(err, store.ErrNotFound):
		return x.tooLate(ctx)
	}
	return err
}

// waitUntil prepares the run to be saved as waiting. The step stays undone.
func (x *executor) waitUntil(t time.Time) {
	x.st.Waited = true
	x.run.Status, x.run.NextAt = "waiting", t
	x.pack()
}

func (x *executor) note(detail string) {
	x.log = append(x.log, logEntry{At: x.e.Now().UTC(), Step: StepCommand, Detail: trimDetail(detail)})
}

func reasonText(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}

func targetNames(ts []store.ApprovalTarget) string {
	out := ""
	for i, t := range ts {
		if i > 0 {
			out += ", "
		}
		out += t.Name
	}
	return out
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

// Asker is an automation with commands that need approval, for one of the
// devices or assets it runs on.
type Asker struct {
	Source  model.Resource
	Targets []model.Resource // where all of its commands go now
}

// Askers lists what an automation runs on, with where the commands go that
// it asks about.
func (e *Engine) Askers(ctx context.Context, p store.Processor) ([]Asker, AutomationSpec, error) {
	a, err := CompileAutomation(p.Spec)
	if err != nil {
		return nil, AutomationSpec{}, err
	}
	steps := a.spec.Asks()
	if len(steps) == 0 {
		return nil, a.spec, nil
	}
	b, err := e.newLookup(ctx)
	if err != nil {
		return nil, a.spec, err
	}
	src := a.spec.Source
	var on []model.Resource
	if src.ResourceID != "" {
		r, err := b.resource(ctx, src.ResourceID)
		if err != nil {
			return nil, a.spec, err
		}
		if r != nil && b.inWorkspace(r.OwnerWorkspace, p.WorkspaceID) {
			on = append(on, *r)
		}
	} else if on, err = b.find(ctx, p.WorkspaceID, src.Kind, src.Labels); err != nil {
		return nil, a.spec, err
	}
	out := make([]Asker, len(on))
	for i, r := range on {
		out[i].Source = r
		for _, s := range steps {
			ts, err := b.targets(ctx, p.WorkspaceID, s.To, &r)
			if err != nil {
				return nil, a.spec, err
			}
			for _, t := range ts {
				if !slices.ContainsFunc(out[i].Targets, func(x model.Resource) bool { return x.ID == t.ID }) {
					out[i].Targets = append(out[i].Targets, t)
				}
			}
		}
	}
	return out, a.spec, nil
}
