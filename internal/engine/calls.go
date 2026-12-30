package engine

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/phone"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	// MaxCallListName is how long the name of a call list may be.
	MaxCallListName = 60

	callSlots    = 8
	callLease    = 2 * time.Minute  // how long one look at a run may take before another server tries
	callLook     = 4 * time.Second  // how often to look for answers while people are told
	callLookLate = 30 * time.Second // and afterwards, until the alarms are over
	callRetry    = 15 * time.Second // when the service cannot be reached
	callGiveUp   = 10 * time.Minute // how long the status of a text may take
	callAnswers  = 24 * time.Hour   // how long an answer still counts when nobody answered
	callTestFor  = 3 * time.Minute
	callsKept    = 365 * 24 * time.Hour
)

// CallPerson is somebody on a call list.
type CallPerson struct {
	Name  string `json:"name"`
	Phone string `json:"phone"` // +19025550123
	Text  bool   `json:"text"`
	Call  bool   `json:"call"`
}

// CallListSpec says whom to tell, and when it is the next one's turn.
type CallListSpec struct {
	People  []CallPerson `json:"people"`
	Wait    Duration     `json:"wait"`    // for an answer, before the next person is told
	Rounds  int          `json:"rounds"`  // how often to go through the list
	PerHour int          `json:"perHour"` // most texts and calls in an hour
}

// Validate checks and tidies a list and fills defaults.
func (l *CallListSpec) Validate() error {
	if len(l.People) == 0 || len(l.People) > 20 {
		return errors.New("a call list has 1 to 20 people")
	}
	seen := map[string]bool{}
	for i := range l.People {
		p := &l.People[i]
		p.Name, p.Phone = strings.TrimSpace(p.Name), phone.CleanNumber(p.Phone)
		if p.Name == "" || len([]rune(p.Name)) > 60 {
			return errors.New("each person needs a name of at most 60 characters")
		}
		if !phone.ValidNumber(p.Phone) {
			return fmt.Errorf("the number of %s needs + and its country code, like +19025550123", p.Name)
		}
		if seen[p.Phone] {
			return fmt.Errorf("the number %s is on the list twice", p.Phone)
		}
		seen[p.Phone] = true
		if !p.Text && !p.Call {
			return fmt.Errorf("choose a text message, a call or both for %s", p.Name)
		}
	}
	if l.Wait == 0 {
		l.Wait = Duration(5 * time.Minute)
	}
	if l.Wait.D() < time.Minute || l.Wait.D() > 2*time.Hour {
		return errors.New("the wait for an answer is 1 minute to 2 hours")
	}
	if l.Rounds = cmp.Or(l.Rounds, 3); l.Rounds < 1 || l.Rounds > 10 {
		return errors.New("a list is gone through 1 to 10 times")
	}
	if l.PerHour = cmp.Or(l.PerHour, 40); l.PerHour < 5 || l.PerHour > 500 {
		return errors.New("the limit is 5 to 500 texts and calls in an hour")
	}
	return nil
}

// DecodeCallList parses and checks a stored list.
func DecodeCallList(raw json.RawMessage) (CallListSpec, error) {
	var l CallListSpec
	if err := json.Unmarshal(raw, &l); err != nil {
		return l, fmt.Errorf("invalid call list: %w", err)
	}
	return l, l.Validate()
}

// callPeople has the call list of a rule told about an alarm, together with
// the other alarms of that list that people are being told about.
func (e *Engine) callPeople(ctx context.Context, tx *store.Store, name string, a store.Alarm) error {
	l, err := tx.FindCallList(ctx, a.WorkspaceID, name)
	if errors.Is(err, store.ErrNotFound) {
		slog.Warn("an alarm rule names a call list that does not exist", "rule", a.RuleID, "list", name)
		return nil
	} else if err != nil {
		return err
	}
	return tx.CallAbout(ctx, l.ID, a.ID, e.Now().UTC())
}

func (e *Engine) callLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if e.member.id.Load() != 0 {
			if err := e.Calls(ctx); err != nil && ctx.Err() == nil {
				slog.Error("call lists not worked on", "err", err)
			}
		}
		pause(ctx, queueIdle)
	}
}

// Calls looks at the call runs that are due: whether somebody answered, and
// whether it is the next person's turn.
func (e *Engine) Calls(ctx context.Context) error {
	runs, err := e.db.TakeCallRuns(ctx, e.Now().UTC(), callLease, callSlots)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, r := range runs {
		wg.Go(func() {
			// What was begun is finished also when this server stops.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callLease)
			defer cancel()
			wait, err := e.callStep(ctx, r)
			if err != nil {
				slog.Error("call run failed", "run", r.ID, "err", err)
				wait = callRetry
			}
			if err := e.db.LookAtCallRun(ctx, r.ID, e.Now().UTC().Add(wait)); err != nil {
				slog.Error("call run failed", "run", r.ID, "err", err)
			}
		})
	}
	wg.Wait()
	return nil
}

// phoneClient returns the service that a workspace texts and calls with.
func (e *Engine) phoneClient(ctx context.Context, ws string) (*phone.Client, error) {
	svc, err := e.db.PhoneService(ctx, ws)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errors.New("no phone service is set up")
	} else if err != nil {
		return nil, err
	}
	if e.Secrets == nil {
		return nil, errors.New("this server keeps no secrets")
	}
	token, err := e.Secrets.Get(ctx, svc.WorkspaceID, phone.SecretName)
	if err != nil {
		return nil, errors.New("the token of the phone service is missing")
	}
	return &phone.Client{Service: svc.Service, Token: token, HTTP: e.HTTP}, nil
}

// callStep looks at one run once and returns when to look again.
func (e *Engine) callStep(ctx context.Context, r store.CallRun) (time.Duration, error) {
	l, err := e.db.GetCallList(ctx, r.ListID)
	if errors.Is(err, store.ErrNotFound) {
		return callLook, nil // deleted just now
	} else if err != nil {
		return 0, err
	}
	spec, err := DecodeCallList(l.Spec)
	if err != nil {
		return 0, err
	}
	client, cerr := e.phoneClient(ctx, l.WorkspaceID)
	if cerr == nil {
		// Answers first, so that nobody is woken after one.
		if err := e.callAnswers(ctx, client, r); err != nil {
			cerr = err
		}
	}
	if err := e.db.InTx(ctx, func(tx *store.Store) error { return e.callPlan(ctx, tx, l, spec, r.ID) }); err != nil {
		return 0, err
	}
	if client != nil {
		if err := e.callSend(ctx, client, l, r.ID); err != nil {
			cerr = err
		}
	}
	return e.callRest(ctx, r.ID, spec, cerr)
}

// callAnswers reads the text messages that people sent back.
func (e *Engine) callAnswers(ctx context.Context, c *phone.Client, r store.CallRun) error {
	if r.State != store.RunCalling && r.State != store.RunNobody || e.Now().Sub(r.StartedAt) > callAnswers {
		return nil
	}
	ms, err := e.db.CallMessages(ctx, r.ID)
	if err != nil {
		return err
	}
	// Since when an answer counts, by the clock of the service, which only
	// tells whole seconds.
	since := map[string]store.CallMessage{}
	var first time.Time
	for _, m := range ms {
		if m.TheirAt == nil {
			continue
		}
		if _, ok := since[m.Phone]; !ok {
			since[m.Phone] = m
		}
		if first.IsZero() || m.TheirAt.Before(first) {
			first = m.TheirAt.Truncate(time.Second)
		}
	}
	if first.IsZero() {
		return nil
	}
	list, err := c.Replies(ctx, first)
	if err != nil {
		return err
	}
	for _, x := range slices.Backward(list) {
		m, ok := since[x.From]
		if !ok || x.At.Before(m.TheirAt.Truncate(time.Second)) || !phone.Takes(x.Body) {
			continue
		}
		_, err := e.AnswerCall(ctx, m, "text message")
		return err
	}
	return nil
}

// AnswerCall records that somebody takes care of what a text or call told
// them. The run it returns says who does, which can be somebody who was faster.
func (e *Engine) AnswerCall(ctx context.Context, m store.CallMessage, how string) (store.CallRun, error) {
	var run store.CallRun
	answer := func() error {
		return e.db.InTx(ctx, func(tx *store.Store) error {
			now := e.Now().UTC()
			r, err := tx.LockCallRun(ctx, m.RunID)
			if err != nil {
				return err
			}
			run = r
			if r.State != store.RunCalling && r.State != store.RunNobody {
				return nil
			}
			alarms, told, err := tx.CallRunAlarms(ctx, r.ID)
			if err != nil {
				return err
			}
			if r.Test == "" && !slices.ContainsFunc(alarms, callable) {
				return nil // over just now, which the next look finds
			}
			if err := tx.CallMessageAnswered(ctx, m.ID, now); err != nil {
				return err
			}
			r.State, r.TakenBy, r.TakenAt, r.Note = store.RunTaken, m.Person, &now, ""
			if err := tx.SaveCallRun(ctx, r); err != nil {
				return err
			}
			run = r
			for _, a := range alarms {
				switch {
				case !callable(a):
				case told[a.ID]:
					err = tx.AckAlarmByPhone(ctx, a.ID, m.Person, "Answered by "+how, now)
				default: // it came up after they were told, so somebody has to hear of it
					err = tx.CallAbout(ctx, r.ListID, a.ID, now)
				}
				if err != nil {
					return err
				}
			}
			if err := e.callTaken(ctx, tx, r, m.Phone, how == "text message", alarms, told); err != nil {
				return err
			}
			return tx.LookAtCallRun(ctx, r.ID, now)
		})
	}
	// An alarm that changes at the same moment can get in the way.
	err := answer()
	for range 2 {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			break
		}
		err = answer()
	}
	return run, err
}

// callTaken tells those who were told before that somebody has it.
func (e *Engine) callTaken(ctx context.Context, tx *store.Store, r store.CallRun, by string, confirm bool, alarms []store.Alarm, told map[string]bool) error {
	if r.Test != "" {
		if !confirm {
			return nil
		}
		return e.tellCalled(ctx, tx, r, "taken", "Thank you. The test worked.", func(string) bool { return true })
	}
	about := callAbout(slices.DeleteFunc(slices.Clone(alarms), func(a store.Alarm) bool { return !told[a.ID] }))
	if err := e.tellCalled(ctx, tx, r, "taken", fmt.Sprintf("%s takes care of it: %s", r.TakenBy, about), func(p string) bool { return p != by }); err != nil || !confirm {
		return err
	}
	return e.tellCalled(ctx, tx, r, "taken", "Thank you. The others know that you take care of it: "+about, func(p string) bool { return p == by })
}

// tellCalled queues a text message to those of a run who get text messages
// and were told before.
func (e *Engine) tellCalled(ctx context.Context, tx *store.Store, r store.CallRun, kind, body string, to func(phone string) bool) error {
	ms, err := tx.CallMessages(ctx, r.ID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, m := range ms {
		if m.Way != "text" || m.SID == "" || seen[m.Phone] || phone.Failed(m.Status) || !to(m.Phone) {
			continue
		}
		seen[m.Phone] = true
		if err := e.queueCall(ctx, tx, r, CallPerson{Name: m.Person, Phone: m.Phone}, "text", kind, body); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) queueCall(ctx context.Context, tx *store.Store, r store.CallRun, p CallPerson, way, kind, body string) error {
	key := make([]byte, 24)
	_, _ = rand.Read(key)
	return tx.AddCallMessage(ctx, store.CallMessage{ListID: r.ListID, RunID: r.ID, Person: p.Name, Phone: p.Phone, Way: way, Kind: kind, Turn: r.Turn, Body: body,
		Key: hex.EncodeToString(key), SentAt: e.Now().UTC()})
}

// callable reports whether people still need to hear about an alarm.
func callable(a store.Alarm) bool {
	return a.ClearedAt == nil && a.AckedAt == nil && a.Shelved == nil
}

// callAbout names alarms in a few words.
func callAbout(alarms []store.Alarm) string {
	const most = 3
	// The worst first.
	list := slices.Clone(alarms)
	slices.SortStableFunc(list, func(a, b store.Alarm) int {
		return cmp.Compare(slices.Index(severities, b.Severity), slices.Index(severities, a.Severity))
	})
	var parts []string
	for _, a := range list[:min(len(list), most)] {
		parts = append(parts, fmt.Sprintf("%s on %s", a.RuleName, a.ResourceName))
	}
	out := strings.Join(parts, ", ")
	if n := len(list) - most; n > 0 {
		out += fmt.Sprintf(" and %d more", n)
	}
	return out + "."
}

func callText(alarms []store.Alarm, now time.Time) string {
	what := "Alarm"
	if len(alarms) > 1 {
		what = fmt.Sprintf("%d alarms", len(alarms))
	}
	out := fmt.Sprintf("%s at %s: %s", what, alarms[0].WorkspaceName, callAbout(alarms))
	if age := now.Sub(alarms[0].RaisedAt); age >= 2*time.Minute {
		out += fmt.Sprintf(" It has lasted %s.", spoken(age))
	}
	return out
}

func spoken(d time.Duration) string {
	if d < 2*time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
	return fmt.Sprintf("%d hours", int(d.Hours()))
}

const replyWith = " Reply 1 if you take care of it."

// callPlan decides what a run does next and queues the texts and calls for it.
func (e *Engine) callPlan(ctx context.Context, tx *store.Store, l store.CallList, spec CallListSpec, id string) error {
	now := e.Now().UTC()
	r, err := tx.LockCallRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if r.EndedAt != nil {
		return nil
	}
	ms, err := tx.CallMessages(ctx, id)
	if err != nil {
		return err
	}
	if r.Test != "" {
		return e.callTestPlan(ctx, tx, spec, r, len(ms) > 0)
	}
	alarms, told, err := tx.CallRunAlarms(ctx, id)
	if err != nil {
		return err
	}
	var live, untold []store.Alarm
	for _, a := range alarms {
		if callable(a) {
			if live = append(live, a); !told[a.ID] {
				untold = append(untold, a)
			}
		}
	}
	on := slices.ContainsFunc(alarms, func(a store.Alarm) bool { return a.ClearedAt == nil })
	about := callAbout(alarms)
	switch {
	case r.State == store.RunOver:
		return nil
	case !on:
		r.State = store.RunOver
		if err := tx.SaveCallRun(ctx, r); err != nil || len(alarms) == 0 {
			return err
		}
		return e.tellCalled(ctx, tx, r, "over", "It is over: "+about, func(string) bool { return true })
	case r.State == store.RunTaken:
		return nil
	case len(live) == 0: // acknowledged or set aside in the app
		who, does := "", " takes care of it: "
		for _, a := range alarms {
			if a.ClearedAt == nil && a.AckedAt != nil {
				who = cmp.Or(a.AckedByName, "Somebody")
			} else if a.Shelved != nil && who == "" {
				who, does = a.Shelved.SetBy, " set it aside: "
			}
		}
		r.State, r.TakenBy, r.TakenAt, r.Note = store.RunTaken, who, &now, ""
		if err := tx.SaveCallRun(ctx, r); err != nil {
			return err
		}
		return e.tellCalled(ctx, tx, r, "taken", who+does+about, func(string) bool { return true })
	case r.State == store.RunNobody:
		return nil
	}

	waiting := slices.ContainsFunc(ms, func(m store.CallMessage) bool { return m.SID == "" && !m.Done && m.Kind == "alarm" })
	if waiting {
		return nil // the service cannot be reached, so passing it on would not help
	}
	due := !now.Before(r.NextAt) || r.Turn > 0 && callFailed(ms, r.Turn)
	switch {
	case due && r.Turn >= len(spec.People)*spec.Rounds:
		r.State, r.Note = store.RunNobody, ""
		return tx.SaveCallRun(ctx, r)
	case due:
		if ok, err := e.callAllowed(ctx, tx, l, spec.PerHour, now); err != nil {
			return err
		} else if !ok {
			r.Note = fmt.Sprintf("the limit of %d texts and calls in an hour is reached", spec.PerHour)
			return tx.SaveCallRun(ctx, r)
		}
		p := spec.People[r.Turn%len(spec.People)]
		r.Turn, r.NextAt, r.Note = r.Turn+1, now.Add(spec.Wait.D()), ""
		if err := tx.SaveCallRun(ctx, r); err != nil {
			return err
		}
		if err := e.callPerson(ctx, tx, r, p, "alarm", callText(live, now)); err != nil {
			return err
		}
		if err := tx.ToldAlarms(ctx, r.ID, alarmIDs(live)); err != nil {
			return err
		}
		if len(untold) == 0 || len(told) == 0 {
			return nil
		}
		return e.callMore(ctx, tx, l, spec, r, ms, untold, p.Phone)
	case len(untold) > 0:
		return e.callMore(ctx, tx, l, spec, r, ms, untold, "")
	}
	return nil
}

func alarmIDs(list []store.Alarm) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.ID
	}
	return out
}

func (e *Engine) callAllowed(ctx context.Context, tx *store.Store, l store.CallList, most int, now time.Time) (bool, error) {
	n, err := tx.CountCallMessages(ctx, l.ID, now.Add(-time.Hour))
	return n < most, err
}

// callPerson tells one person in the ways they chose.
func (e *Engine) callPerson(ctx context.Context, tx *store.Store, r store.CallRun, p CallPerson, kind, body string) error {
	if p.Text {
		if err := e.queueCall(ctx, tx, r, p, "text", kind, body+replyWith); err != nil {
			return err
		}
	}
	if p.Call {
		return e.queueCall(ctx, tx, r, p, "call", kind, body)
	}
	return nil
}

// callMore tells those who had their turn about alarms that came up since, so
// that their answer is for these too. A third of the hourly limit is kept for
// turns.
func (e *Engine) callMore(ctx context.Context, tx *store.Store, l store.CallList, spec CallListSpec, r store.CallRun, ms []store.CallMessage, alarms []store.Alarm, except string) error {
	now := e.Now().UTC()
	if ok, err := e.callAllowed(ctx, tx, l, spec.PerHour*2/3, now); err != nil || !ok {
		return err // the next turn tells of them
	}
	body := "Also: " + callText(alarms, now)
	seen := map[string]bool{except: true}
	for _, m := range ms {
		if m.Kind != "alarm" || seen[m.Phone] {
			continue
		}
		seen[m.Phone] = true
		// By text message to those who get them, and by call to the others.
		way := "text"
		if !slices.ContainsFunc(ms, func(x store.CallMessage) bool { return x.Phone == m.Phone && x.Way == "text" }) {
			way = "call"
		}
		text := body
		if way == "text" {
			text += replyWith
		}
		if err := e.queueCall(ctx, tx, r, CallPerson{Name: m.Person, Phone: m.Phone}, way, "more", text); err != nil {
			return err
		}
	}
	return tx.ToldAlarms(ctx, r.ID, alarmIDs(alarms))
}

// callFailed reports whether nothing reached the person whose turn it is, so
// that waiting for them is pointless.
func callFailed(ms []store.CallMessage, turn int) bool {
	n := 0
	for _, m := range ms {
		if m.Turn == turn && m.Kind == "alarm" {
			if !m.Done || !phone.Failed(m.Status) {
				return false
			}
			n++
		}
	}
	return n > 0
}

func (e *Engine) callTestPlan(ctx context.Context, tx *store.Store, spec CallListSpec, r store.CallRun, sent bool) error {
	now := e.Now().UTC()
	if r.State != store.RunCalling {
		return nil
	}
	if sent {
		if now.Before(r.NextAt) {
			return nil
		}
		r.State = store.RunNobody
		return tx.SaveCallRun(ctx, r)
	}
	i := slices.IndexFunc(spec.People, func(p CallPerson) bool { return p.Phone == r.Test })
	if i < 0 {
		r.State = store.RunNobody
		return tx.SaveCallRun(ctx, r)
	}
	r.NextAt = now.Add(callTestFor)
	if err := tx.SaveCallRun(ctx, r); err != nil {
		return err
	}
	p, body := spec.People[i], "This is a test of the alarm calls. Nothing is wrong."
	if p.Text {
		if err := e.queueCall(ctx, tx, r, p, "text", "test", body+" Reply 1 to try an answer."); err != nil {
			return err
		}
	}
	if p.Call {
		return e.queueCall(ctx, tx, r, p, "call", "test", body)
	}
	return nil
}

// pressAddress is where the phone service tells which key somebody pressed.
func (e *Engine) pressAddress(c *phone.Client, m store.CallMessage) string {
	if !c.Reachable || e.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(e.PublicURL, "/") + "/api/v1/calls/" + m.Key
}

// callSend sends what is queued and asks how the rest is doing. The error is
// one of the service that keeps everybody from being told.
func (e *Engine) callSend(ctx context.Context, c *phone.Client, l store.CallList, run string) error {
	r, err := e.db.LockCallRun(ctx, run)
	if err != nil {
		return err
	}
	ms, err := e.db.CallMessages(ctx, run)
	if err != nil {
		return err
	}
	var down error
	for _, m := range ms {
		now := e.Now().UTC()
		var s phone.Sent
		var err error
		first := m.SID == ""
		switch {
		case m.Done:
			continue
		case first && (m.Kind == "alarm" || m.Kind == "more") && r.State != store.RunCalling:
			m.Done, m.Status = true, "canceled" // it was answered before this was sent
		case first && m.Way == "text":
			s, err = c.Text(ctx, m.Phone, m.Body)
		case first:
			s, err = c.Call(ctx, m.Phone, m.Body, e.pressAddress(c, m))
		case now.Sub(m.SentAt) > callGiveUp:
			m.Done = true
		default:
			s, err = c.Look(ctx, m.Way, m.SID)
		}
		switch {
		case err == nil && s.SID != "":
			if first {
				m.SID, m.SentAt = s.SID, now
				if at := s.At; at.IsZero() {
					m.TheirAt = &now
				} else {
					m.TheirAt = &at
				}
				if err := e.db.CountNotification(ctx, l.WorkspaceID); err != nil {
					slog.Warn("notification metering failed", "err", err)
				}
			}
			m.Status, m.Error, m.Done = s.Status, s.Error, s.Over()
		case err != nil && phone.Final(err):
			m.Done, m.Error = true, err.Error()
			if first {
				m.Status = "failed"
			}
		case err != nil:
			down = err
			if first {
				m.Error = err.Error()
			}
		}
		if err := e.db.SaveCallMessage(ctx, m); err != nil {
			return err
		}
		if down != nil {
			return down
		}
	}
	return nil
}

// callRest ends a run with nothing left to do, and returns when to look at it
// again.
func (e *Engine) callRest(ctx context.Context, id string, spec CallListSpec, problem error) (time.Duration, error) {
	wait := callLook
	err := e.db.InTx(ctx, func(tx *store.Store) error {
		now := e.Now().UTC()
		r, err := tx.LockCallRun(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		ms, err := tx.CallMessages(ctx, id)
		if err != nil {
			return err
		}
		busy := slices.ContainsFunc(ms, func(m store.CallMessage) bool { return !m.Done })
		unsent := slices.ContainsFunc(ms, func(m store.CallMessage) bool { return !m.Done && m.SID == "" })
		over := r.State == store.RunOver || r.Test != "" && r.State != store.RunCalling
		if over && (!busy || unsent && now.Sub(r.StartedAt) > callAnswers) {
			r.EndedAt = &now
		}
		limited := r.Note != "" && problem == nil && r.State == store.RunCalling && !unsent && strings.HasPrefix(r.Note, "the limit")
		if problem != nil {
			r.Note = problem.Error()
			wait = callRetry
			if unsent && r.State == store.RunCalling {
				r.NextAt = now.Add(spec.Wait.D()) // the wait begins when they are told
				if r.Test != "" {
					r.NextAt = now.Add(callTestFor)
				}
			}
		} else if !limited {
			r.Note = ""
			if !busy && r.State != store.RunCalling {
				wait = callLookLate
			}
		}
		return tx.SaveCallRun(ctx, r)
	})
	return wait, err
}
