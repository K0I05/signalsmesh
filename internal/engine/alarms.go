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
	"strings"
	"sync"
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
	// CallList names the list of people to text and call one after the
	// other: one of the workspace, or of the nearest above it.
	CallList string `json:"callList,omitempty"`
}

// AlarmSpec is an alarm rule. The stream may be a raw stream or the output of
// a flow, so rules on aggregates (such as a 15 minute average) work the same.
type AlarmSpec struct {
	Source FlowSource `json:"source"`
	// Except leaves out the devices that have all of these labels, out of
	// those Source.Labels picks.
	Except map[string]string `json:"except,omitempty"`
	// Assets has the rule watch assets with the labels too, such as
	// stretches of road.
	Assets    bool        `json:"assets,omitempty"`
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
	if len(s.Except) > 0 && s.Source.DeviceID != "" {
		return errors.New("except only works with source.labels")
	}
	if s.Assets && s.Source.DeviceID != "" {
		return errors.New("assets only works with source.labels")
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
	if s.Notify.CallList = strings.TrimSpace(s.Notify.CallList); len([]rune(s.Notify.CallList)) > MaxCallListName {
		return fmt.Errorf("the name of a call list is at most %d characters", MaxCallListName)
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

// alarmSources lists the devices a rule watches, and assets if it says so.
func (e *Engine) alarmSources(ctx context.Context, ws string, spec AlarmSpec) ([]model.Resource, error) {
	devs, err := e.sources(ctx, ws, spec.Source.DeviceID, spec.Source.Labels)
	if err == nil && spec.Assets {
		var tree []string
		if tree, err = e.workspaceTree(ctx, ws); err != nil {
			return nil, err
		}
		var assets []model.Resource
		assets, err = e.db.ListDevices(ctx, store.DeviceFilter{Workspaces: tree, Labels: spec.Source.Labels, Kind: model.KindAsset})
		devs = append(devs, assets...)
	}
	if err != nil || len(spec.Except) == 0 {
		return devs, err
	}
	return slices.DeleteFunc(devs, func(d model.Resource) bool { return labelsMatch(d.Labels, spec.Except) }), nil
}

// RunAlarms evaluates every enabled rule once and sends what is to be told.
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
	_, err = e.SendNotices(ctx)
	return err
}

// RunAlarmRule checks the latest value of each matching device. A condition
// must hold for the rule's "for" duration before an alarm is raised; the
// alarm clears as soon as the condition stops holding, or the rule no longer
// covers the device. While the latest value is bad, nothing changes. Silence
// raises nothing just after the server started or woke up.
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
		return err == nil && !((spec.Assets || d.Kind != model.KindAsset || spec.Source.DeviceID != "") && labelsMatch(d.Labels, spec.Source.Labels) && (len(spec.Except) == 0 || !labelsMatch(d.Labels, spec.Except))), err
	}
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	latest, err := e.db.LatestOf(ctx, ids, []string{spec.Source.Stream})
	if err != nil {
		return err
	}
	var forget, clear []string // devices whose condition or alarm is over
	type begin struct {
		device string
		since  time.Time
	}
	var begins []begin
	type raise struct {
		device  string
		value   *float64
		suspect bool
	}
	var raises []raise
	for id := range pending {
		gone, err := dropped(id)
		if err != nil {
			return err
		}
		if gone {
			forget = append(forget, id)
		}
	}
	for id := range open {
		gone, err := dropped(id)
		if err != nil {
			return err
		}
		if gone {
			clear = append(clear, id)
		}
	}
	tooSoon := spec.Condition.Op == opSilent && !e.member.listening.long(now)
	for _, d := range devs {
		p, ok := latest[d.ID][spec.Source.Stream]
		if p.Bad() && spec.Condition.Op != opSilent {
			continue // it tells nothing: what is on stays on, and nothing starts
		}
		v, isNum := toFloat(p.Value())
		holds := ok && isNum && spec.Condition.Holds(v)
		if spec.Condition.Op == opSilent {
			// One that never sent anything is not silent but not set up yet.
			holds, isNum = ok && now.Sub(p.TS) >= spec.For.D(), false
		}
		_, isOpen := open[d.ID]
		since, isPending := pending[d.ID]
		if !holds {
			if isPending {
				forget = append(forget, d.ID)
			}
			if isOpen {
				clear = append(clear, d.ID)
			}
			continue
		}
		if tooSoon {
			continue
		}
		if !isPending {
			since = p.TS
			if since.After(now) {
				since = now
			}
			begins = append(begins, begin{d.ID, since})
		}
		if isOpen || now.Sub(since) < spec.For.D() {
			continue
		}
		value := &v
		if !isNum {
			value = nil
		}
		raises = append(raises, raise{d.ID, value, isNum && p.Suspect()})
	}
	if len(forget)+len(clear)+len(begins)+len(raises) == 0 {
		return nil
	}
	// All of it or nothing: an alarm, what it tells people and what it starts
	// are saved together, so none is lost or doubled when a server stops.
	return e.db.InTx(ctx, func(tx *store.Store) error {
		for _, id := range forget {
			if err := tx.ClearPending(ctx, r.ID, id); err != nil {
				return err
			}
		}
		for _, b := range begins {
			if err := tx.SetPending(ctx, r.ID, b.device, b.since); err != nil {
				return err
			}
		}
		for _, id := range clear {
			cleared, err := tx.ClearAlarm(ctx, open[id].ID, now)
			if errors.Is(err, store.ErrConflict) {
				continue
			} else if err != nil {
				return err
			}
			if err := e.tell(ctx, tx, spec, Event{Kind: "cleared", Alarm: cleared}); err != nil {
				return err
			}
		}
		for _, x := range raises {
			raised, err := tx.RaiseAlarm(ctx, r, x.device, spec.Severity, now, x.value, x.suspect)
			if errors.Is(err, store.ErrConflict) {
				continue
			} else if err != nil {
				return err
			}
			if err := e.tell(ctx, tx, spec, Event{Kind: "raised", Alarm: raised}); err != nil {
				return err
			}
		}
		return nil
	})
}

// tell queues an alarm event for the automations and for the people and
// systems that the rule notifies.
func (e *Engine) tell(ctx context.Context, tx *store.Store, spec AlarmSpec, ev Event) error {
	now := e.Now().UTC()
	vals := map[string]any{"kind": ev.Kind, "alarm": ev.Alarm.RuleName, "severity": ev.Alarm.Severity, "value": nil, "suspect": ev.Alarm.Suspect}
	if ev.Alarm.RaiseValue != nil {
		vals["value"] = *ev.Alarm.RaiseValue
	}
	if err := tx.QueueAlarm(ctx, ev.Alarm.ResourceID, now, vals); err != nil {
		return err
	}
	// Automations still run: setting an alarm aside only keeps it quiet.
	if hushed, err := tx.Hushed(ctx, ev.Alarm); err != nil || hushed {
		return err
	}
	return e.tellPeople(ctx, tx, spec, ev)
}

// EndShelves takes alarms off the shelf when their time is over. People hear
// about those that came up meanwhile and are still on. What they are told is
// saved together with the end of the shelf, so that it is said once.
func (e *Engine) EndShelves(ctx context.Context) error {
	return e.db.InTx(ctx, func(tx *store.Store) error {
		list, err := tx.EndShelves(ctx, e.Now().UTC())
		if err != nil {
			return err
		}
		for _, a := range list {
			r, err := tx.GetAlarmRule(ctx, a.RuleID)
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
			if err := e.tellPeople(ctx, tx, spec, Event{Kind: "raised", Alarm: a}); err != nil {
				return err
			}
		}
		return nil
	})
}

// tellPeople queues an alarm event for the people and systems that the rule
// notifies.
func (e *Engine) tellPeople(ctx context.Context, tx *store.Store, spec AlarmSpec, ev Event) error {
	if spec.Notify.CallList != "" && ev.Kind == "raised" {
		if err := e.callPeople(ctx, tx, spec.Notify.CallList, ev.Alarm); err != nil {
			return err
		}
	}
	now := e.Now().UTC()
	if spec.Notify.Webhook == "" && len(spec.Notify.Emails) == 0 {
		return nil
	}
	if ev.Kind == "raised" {
		if err := e.explain(ctx, tx, &ev); err != nil {
			return err
		}
	}
	event, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	// One for each way, so that trying one again does not repeat the other.
	ways := map[string]AlarmNotify{}
	if spec.Notify.Webhook != "" {
		ways["webhook"] = AlarmNotify{Webhook: spec.Notify.Webhook, Headers: spec.Notify.Headers}
	}
	if len(spec.Notify.Emails) > 0 {
		ways["email"] = AlarmNotify{Emails: spec.Notify.Emails}
	}
	for channel, to := range ways {
		target, err := json.Marshal(to)
		if err != nil {
			return err
		}
		if err := tx.QueueNotice(ctx, store.Notice{AlarmID: ev.Alarm.ID, Channel: channel, Target: target, Event: event}, now); err != nil {
			return err
		}
	}
	return nil
}

// noticeLease is how long sending one notification may take before another
// server tries.
const noticeLease = 90 * time.Second

// noticeLoop sends alarm notifications as they come.
func (e *Engine) noticeLoop(ctx context.Context) {
	for ctx.Err() == nil {
		n := 0
		if e.member.id.Load() != 0 {
			var err error
			if n, err = e.SendNotices(ctx); err != nil && ctx.Err() == nil {
				slog.Error("alarm notifications not sent", "err", err)
				n = 0
			}
		}
		if n == 0 {
			pause(ctx, queueIdle)
		}
	}
}

// SendNotices sends the alarm notifications that are due and returns how
// many it tried.
func (e *Engine) SendNotices(ctx context.Context) (int, error) {
	total := 0
	for {
		// A few at a time: what is taken waits for this server.
		ns, err := e.db.TakeNotices(ctx, e.Now().UTC(), noticeLease, noticeSlots)
		if err != nil || len(ns) == 0 {
			return total, err
		}
		total += len(ns)
		var wg sync.WaitGroup
		errs := make([]error, len(ns))
		for i, n := range ns {
			wg.Go(func() { errs[i] = e.sendNotice(ctx, n) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return total, err
		}
	}
}

// sendNotice sends one notification. A failure is tried again a few times;
// only database problems are returned.
func (e *Engine) sendNotice(ctx context.Context, n store.Notice) error {
	// One that is being sent is finished also when this server stops.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), noticeLease)
	defer cancel()
	var to AlarmNotify
	var ev Event
	err := errors.Join(json.Unmarshal(n.Target, &to), json.Unmarshal(n.Event, &ev))
	if err == nil {
		// The same for every attempt, so receivers can ignore repeats.
		ev.Key = fmt.Sprintf("%s-%s-%d", n.AlarmID, ev.Kind, n.ID)
		if to, err = e.expandNotify(ctx, n.WorkspaceID, to); err == nil && e.Notify != nil {
			if err = e.Notify.Notify(ctx, to, ev); err == nil {
				if merr := e.db.CountNotification(ctx, n.WorkspaceID); merr != nil {
					slog.Warn("notification metering failed", "err", merr)
				}
			}
		}
	}
	if err == nil {
		// Not noting that it was sent would send it again, so try harder.
		for range 3 {
			if err = e.db.FinishNotice(ctx, n.ID); err == nil {
				break
			}
		}
		return err
	}
	if n.Attempts > len(runRetries) {
		slog.Error("alarm notification given up", "alarm", n.AlarmID, "channel", n.Channel, "attempts", n.Attempts, "err", err)
		return e.db.FinishNotice(ctx, n.ID)
	}
	slog.Warn("alarm notification failed; it is tried again", "alarm", n.AlarmID, "channel", n.Channel, "err", err)
	return e.db.RetryNotice(ctx, n.ID, e.Now().UTC().Add(runRetries[n.Attempts-1]))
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
