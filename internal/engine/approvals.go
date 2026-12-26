package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/store"
)

// errEnded ends a run early without a failure.
var errEnded = errors.New("ended")

// approval carries out a command that a person decides on. The first time it
// asks and has the run wait; when the run goes on, it looks for the answer.
// The command itself is sent by the answer, in the person's name (see
// store.Decide), so nothing here can send one that was not approved.
func (x *executor) approval(ctx context.Context, n int, s Step) error {
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	now := x.e.Now().UTC()
	a, err := x.e.db.ApprovalOf(ctx, x.run.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		return x.propose(ctx, n, s, now)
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
		x.st.Done = n + 1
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
			return x.propose(ctx, n, s, now)
		}
	}
	return errEnded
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

func (x *executor) propose(ctx context.Context, n int, s Step, now time.Time) error {
	raw, rs, err := x.prepare(ctx, s)
	if err != nil {
		return err
	}
	note, err := x.fill(s.Approval.Note)
	if err != nil {
		return err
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
		return Permanent(err)
	}
	a := store.Approval{WorkspaceID: x.a.WorkspaceID, AutomationID: &x.a.ID, AutomationName: x.a.Name, Step: n,
		ResourceID: &x.res.ID, ResourceName: x.res.Name, Note: trimDetail(expr.Text(note)), Values: vals, Command: s.Command, Params: raw,
		TTL: s.TTL.D(), CreatedAt: now, ExpiresAt: now.Add(s.Approval.Within.D())}
	for _, r := range rs {
		a.Targets = append(a.Targets, store.ApprovalTarget{ID: r.ID, Name: r.Name})
	}
	x.note(fmt.Sprintf("asked for approval to send %s %s to %s", s.Command, raw, names(rs)))
	x.waitUntil(a.ExpiresAt)
	err = x.e.db.Propose(ctx, a, *x.run, x.a.when != nil && x.a.spec.On == OnData)
	switch {
	case err == nil:
		return errWaiting
	case errors.Is(err, store.ErrConflict):
		x.log = x.log[:len(x.log)-1]
		x.note("the same question already waits for an answer")
		return errEnded
	case errors.Is(err, store.ErrNotFound):
		x.log = x.log[:len(x.log)-1]
		x.note("no longer needed: the condition ended")
		if err := x.e.db.ForgetFired(ctx, x.a.ID, x.res.ID); err != nil {
			return err
		}
		return errEnded
	}
	x.log = x.log[:len(x.log)-1]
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
