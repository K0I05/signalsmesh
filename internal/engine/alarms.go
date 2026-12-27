package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// opSilent holds when a stream that had values has had none for the rule's
// "for" time. It has no threshold.
const opSilent = "silent"

// Condition compares a stream value with a threshold.
type Condition struct {
	Op    string  `json:"op"` // gt, gte, lt, lte, eq, ne, or silent
	Value float64 `json:"value"`
}

// Holds reports whether v meets the condition.
func (c Condition) Holds(v float64) bool {
	switch c.Op {
	case "gt":
		return v > c.Value
	case "gte":
		return v >= c.Value
	case "lt":
		return v < c.Value
	case "lte":
		return v <= c.Value
	case "eq":
		return v == c.Value
	case "ne":
		return v != c.Value
	}
	return false
}

// AlarmNotify says where alarm events go.
type AlarmNotify struct {
	Webhook string            `json:"webhook,omitempty"` // may use ${secret:NAME}
	Headers map[string]string `json:"headers,omitempty"` // sent with the webhook; values may use ${secret:NAME}
	Emails  []string          `json:"emails,omitempty"`
}

// AlarmSpec is an alarm rule. The stream may be a raw stream or the output of
// a flow, so rules on aggregates (such as a 15 minute average) work the same.
type AlarmSpec struct {
	Source FlowSource `json:"source"`
	// Except leaves out the devices that have all of these labels, out of
	// those Source.Labels picks.
	Except    map[string]string `json:"except,omitempty"`
	Condition Condition         `json:"condition"`
	For       Duration          `json:"for,omitempty"`
	Severity  string            `json:"severity"`
	Notify    AlarmNotify       `json:"notify"`
}

var severities = []string{"info", "warning", "minor", "major", "critical"}

// Validate checks a rule spec and fills defaults.
func (s *AlarmSpec) Validate() error {
	if (s.Source.DeviceID == "") == (len(s.Source.Labels) == 0) {
		return errors.New("source needs either deviceId or labels")
	}
	if len(s.Except) > 0 && s.Source.DeviceID != "" {
		return errors.New("except only works with source.labels")
	}
	for k, v := range s.Except {
		if k == "" || v == "" {
			return errors.New("except needs a name and a value for each label")
		}
	}
	if !ingest.ValidStream(s.Source.Stream) {
		return errors.New("source.stream is not a valid stream name")
	}
	if !slices.Contains([]string{"gt", "gte", "lt", "lte", "eq", "ne", opSilent}, s.Condition.Op) {
		return errors.New("condition.op must be one of gt, gte, lt, lte, eq, ne, silent")
	}
	if s.Condition.Op == opSilent && s.For.D() < time.Minute {
		return errors.New("condition.op silent needs for, how long nothing may have come, of at least 1m")
	}
	if s.For < 0 || s.For.D() > 7*24*time.Hour {
		return errors.New("for must be between 0 and 7 days")
	}
	if s.Severity == "" {
		s.Severity = "warning"
	}
	if !slices.Contains(severities, s.Severity) {
		return fmt.Errorf("severity must be one of %v", severities)
	}
	if len(s.Notify.Emails) > 20 {
		return errors.New("at most 20 notify emails")
	}
	for _, m := range s.Notify.Emails {
		if a, err := mail.ParseAddress(m); err != nil || a.Address != m {
			return fmt.Errorf("notify email %q is not a plain address", m)
		}
	}
	if s.Notify.Webhook != "" {
		u, err := url.Parse(s.Notify.Webhook)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("notify.webhook must be an http(s) URL")
		}
	}
	return nil
}

// DecodeAlarmSpec parses and validates a stored rule spec.
func DecodeAlarmSpec(raw json.RawMessage) (AlarmSpec, error) {
	var s AlarmSpec
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("invalid alarm spec: %w", err)
	}
	return s, s.Validate()
}

// alarmSources lists the devices a rule watches.
func (e *Engine) alarmSources(ctx context.Context, ws string, spec AlarmSpec) ([]model.Resource, error) {
	devs, err := e.sources(ctx, ws, spec.Source.DeviceID, spec.Source.Labels)
	if err != nil || len(spec.Except) == 0 {
		return devs, err
	}
	return slices.DeleteFunc(devs, func(d model.Resource) bool { return labelsMatch(d.Labels, spec.Except) }), nil
}

// RunAlarms evaluates every enabled rule once.
func (e *Engine) RunAlarms(ctx context.Context) error {
	rules, err := e.db.EnabledAlarmRules(ctx)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if err := e.RunAlarmRule(ctx, r); err != nil {
			slog.Warn("alarm rule failed", "rule", r.ID, "err", err)
		}
	}
	return nil
}

// RunAlarmRule checks the latest value of each matching device. A condition
// must hold for the rule's "for" duration before an alarm is raised; the
// alarm clears as soon as the condition stops holding, or the rule no longer
// covers the device.
func (e *Engine) RunAlarmRule(ctx context.Context, r store.AlarmRule) error {
	spec, err := DecodeAlarmSpec(r.Spec)
	if err != nil {
		return err
	}
	now := e.Now().UTC()
	devs, err := e.alarmSources(ctx, r.WorkspaceID, spec)
	if err != nil {
		return err
	}
	pending, err := e.db.Pending(ctx, r.ID)
	if err != nil {
		return err
	}
	open, err := e.db.OpenAlarms(ctx, r.ID)
	if err != nil {
		return err
	}
	watched := make(map[string]bool, len(devs))
	for _, d := range devs {
		watched[d.ID] = true
	}
	// Labels may have changed since the list was read, so look at a missing
	// device's own labels before giving up its alarm.
	dropped := func(id string) (bool, error) {
		if watched[id] {
			return false, nil
		}
		d, err := e.db.GetResource(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil // deleted just now, and its alarms with it
		}
		return err == nil && !(labelsMatch(d.Labels, spec.Source.Labels) && (len(spec.Except) == 0 || !labelsMatch(d.Labels, spec.Except))), err
	}
	for id := range pending {
		gone, err := dropped(id)
		if err != nil {
			return err
		}
		if gone {
			if err := e.db.ClearPending(ctx, r.ID, id); err != nil {
				return err
			}
		}
	}
	for id, a := range open {
		gone, err := dropped(id)
		if err != nil {
			return err
		}
		if gone {
			cleared, err := e.db.ClearAlarm(ctx, a.ID, now)
			if err != nil {
				return err
			}
			e.notify(ctx, spec, Event{Kind: "cleared", Alarm: cleared})
		}
	}
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	latest, err := e.db.LatestOf(ctx, ids, []string{spec.Source.Stream})
	if err != nil {
		return err
	}
	for _, d := range devs {
		p, ok := latest[d.ID][spec.Source.Stream]
		v, isNum := toFloat(p.Value())
		holds := ok && isNum && spec.Condition.Holds(v)
		if spec.Condition.Op == opSilent {
			// One that never sent anything is not silent but not set up yet.
			holds, isNum = ok && now.Sub(p.TS) >= spec.For.D(), false
		}
		a, isOpen := open[d.ID]
		if !holds {
			if _, ok := pending[d.ID]; ok {
				if err := e.db.ClearPending(ctx, r.ID, d.ID); err != nil {
					return err
				}
			}
			if isOpen {
				cleared, err := e.db.ClearAlarm(ctx, a.ID, now)
				if err != nil {
					return err
				}
				e.notify(ctx, spec, Event{Kind: "cleared", Alarm: cleared})
			}
			continue
		}
		since, ok := pending[d.ID]
		if !ok {
			since = p.TS
			if since.After(now) {
				since = now
			}
			if err := e.db.SetPending(ctx, r.ID, d.ID, since); err != nil {
				return err
			}
		}
		if isOpen || now.Sub(since) < spec.For.D() {
			continue
		}
		value := &v
		if !isNum {
			value = nil
		}
		raised, err := e.db.RaiseAlarm(ctx, r, d.ID, spec.Severity, now, value)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			return err
		}
		e.notify(ctx, spec, Event{Kind: "raised", Alarm: raised})
	}
	return nil
}

func (e *Engine) notify(ctx context.Context, spec AlarmSpec, ev Event) {
	vals := map[string]any{"kind": ev.Kind, "alarm": ev.Alarm.RuleName, "severity": ev.Alarm.Severity, "value": nil}
	if ev.Alarm.RaiseValue != nil {
		vals["value"] = *ev.Alarm.RaiseValue
	}
	if err := e.db.QueueAlarm(ctx, ev.Alarm.ResourceID, e.Now().UTC(), vals); err != nil {
		slog.Warn("alarm not passed to automations", "alarm", ev.Alarm.ID, "err", err)
	}
	// Automations still run: setting an alarm aside only keeps it quiet.
	if hushed, err := e.db.Hushed(ctx, ev.Alarm); err != nil {
		slog.Warn("alarm shelves not read", "alarm", ev.Alarm.ID, "err", err)
	} else if hushed {
		return
	}
	e.tell(ctx, spec, ev)
}

// EndShelves takes alarms off the shelf when their time is over. People hear
// about those that came up meanwhile and are still on.
func (e *Engine) EndShelves(ctx context.Context) error {
	list, err := e.db.EndShelves(ctx, e.Now().UTC())
	if err != nil {
		return err
	}
	for _, a := range list {
		r, err := e.db.GetAlarmRule(ctx, a.RuleID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		spec, err := DecodeAlarmSpec(r.Spec)
		if err != nil {
			slog.Warn("alarm rule failed", "rule", r.ID, "err", err)
			continue
		}
		e.tell(ctx, spec, Event{Kind: "raised", Alarm: a})
	}
	return nil
}

// tell sends an alarm event to people.
func (e *Engine) tell(ctx context.Context, spec AlarmSpec, ev Event) {
	if e.Notify == nil {
		return
	}
	to, err := e.expandNotify(ctx, ev.Alarm.WorkspaceID, spec.Notify)
	if err != nil {
		slog.Warn("alarm notification not sent", "alarm", ev.Alarm.ID, "err", err)
		return
	}
	if err := e.Notify.Notify(ctx, to, ev); err != nil {
		slog.Warn("alarm notification failed", "alarm", ev.Alarm.ID, "err", err)
	}
	if to.Webhook != "" || len(to.Emails) > 0 {
		if err := e.db.CountNotification(ctx, ev.Alarm.WorkspaceID); err != nil {
			slog.Warn("notification metering failed", "err", err)
		}
	}
}

// expandNotify fills in ${secret:NAME} references from the rule's workspace.
func (e *Engine) expandNotify(ctx context.Context, ws string, n AlarmNotify) (AlarmNotify, error) {
	out := AlarmNotify{Emails: n.Emails}
	var err error
	if out.Webhook, err = e.Secrets.Expand(ctx, ws, n.Webhook); err != nil {
		return out, err
	}
	if len(n.Headers) > 0 {
		out.Headers = map[string]string{}
		for k, v := range n.Headers {
			if out.Headers[k], err = e.Secrets.Expand(ctx, ws, v); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
