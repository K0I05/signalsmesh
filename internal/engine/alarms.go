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
	"github.com/K0I05/signalsmesh/internal/store"
)

// Condition compares a stream value with a threshold.
type Condition struct {
	Op    string  `json:"op"` // gt, gte, lt, lte, eq, ne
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
	Webhook string   `json:"webhook,omitempty"`
	Emails  []string `json:"emails,omitempty"`
}

// AlarmSpec is an alarm rule. The stream may be a raw stream or the output of
// a flow, so rules on aggregates (such as a 15 minute average) work the same.
type AlarmSpec struct {
	Source    FlowSource  `json:"source"`
	Condition Condition   `json:"condition"`
	For       Duration    `json:"for,omitempty"`
	Severity  string      `json:"severity"`
	Notify    AlarmNotify `json:"notify"`
}

var severities = []string{"info", "warning", "minor", "major", "critical"}

// Validate checks a rule spec and fills defaults.
func (s *AlarmSpec) Validate() error {
	if (s.Source.DeviceID == "") == (len(s.Source.Labels) == 0) {
		return errors.New("source needs either deviceId or labels")
	}
	if !ingest.ValidStream(s.Source.Stream) {
		return errors.New("source.stream is not a valid stream name")
	}
	if !slices.Contains([]string{"gt", "gte", "lt", "lte", "eq", "ne"}, s.Condition.Op) {
		return errors.New("condition.op must be one of gt, gte, lt, lte, eq, ne")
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
// alarm clears as soon as the condition stops holding.
func (e *Engine) RunAlarmRule(ctx context.Context, r store.AlarmRule) error {
	spec, err := DecodeAlarmSpec(r.Spec)
	if err != nil {
		return err
	}
	now := e.Now().UTC()
	devs, err := e.sources(ctx, r.WorkspaceID, spec.Source.DeviceID, spec.Source.Labels)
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
	for _, d := range devs {
		latest, err := e.db.Latest(ctx, d.ID)
		if err != nil {
			return err
		}
		p, ok := latest[spec.Source.Stream]
		v, isNum := toFloat(p.Value)
		holds := ok && isNum && spec.Condition.Holds(v)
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
		raised, err := e.db.RaiseAlarm(ctx, r, d.ID, spec.Severity, now, &v)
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
	if e.Notify == nil {
		return
	}
	if err := e.Notify.Notify(ctx, spec.Notify, ev); err != nil {
		slog.Warn("alarm notification failed", "alarm", ev.Alarm.ID, "err", err)
	}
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
