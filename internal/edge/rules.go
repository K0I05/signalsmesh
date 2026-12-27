package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// Rules run in the edge node itself, so they work without the server: they
// watch detectors and put warnings on message signs.
//
// They are built to fail towards an honest sign. Every warning ends by
// itself after some minutes and is renewed only while the rule has grounds
// for it. Missing readings never raise a warning and never clear one.

// RuleBase is what the settings of all rules have in common.
type RuleBase struct {
	Name string `json:"name"`
	// Token is of the SignalsMesh device the rule reports to and is paused
	// through. It must be a device of its own.
	Token string `json:"token"`
	// Minutes until a warning ends by itself unless renewed. Default 10.
	Minutes int `json:"minutes"`
	// Priority of the warnings, 1 to 255. The default of 100 is below that
	// of messages people send (128), so theirs stay. For wrong-way drivers it
	// is 200, which replaces them.
	Priority int `json:"priority"`
	// WatchOnly reports what the rule sees without touching the signs.
	WatchOnly bool `json:"watchOnly"`
}

const (
	signCheck  = 30 * time.Second // how often a sign with a warning is looked at
	signRetry  = 10 * time.Second
	ruleReport = time.Minute // at least this often, so silence can raise an alarm

	maxPauseMinutes = 24 * 60
)

// level is what a rule finds, worst last. Rules that only tell yes from no
// use active for yes.
type level int

const (
	unknown level = iota - 1
	clear
	slow
	stopped

	active = slow
)

// signText is what one sign says for a rule at each level.
type signText struct {
	sign   string
	texts  map[level]string
	beacon bool
}

func (b *RuleBase) message(s *signText, l level) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"text": s.texts[l], "minutes": b.Minutes, "priority": b.Priority,
		"beacon": s.beacon && l > clear})
	return raw
}

func (b *RuleBase) lasts() time.Duration { return time.Duration(b.Minutes) * time.Minute }

// ruleLogic is what sets the rules apart. Its methods are called with the
// rule's lock held.
type ruleLogic interface {
	base() *RuleBase
	// signTexts lists the signs, with their messages.
	signTexts() []signText
	// observe takes in a reading of a detector and reports whether it said
	// anything about this rule.
	observe(detector string, ts time.Time, values map[string]any) bool
	state(now time.Time) level
	// report adds the rule's own streams.
	report(state level, values map[string]any)
	// dismiss forgets an event that a person has dealt with.
	dismiss()
}

// ---- configuration ----

// ruleChecker checks what rules share across their kinds.
type ruleChecker struct {
	devices       map[string]*NTCIPDevice
	names, tokens map[string]bool
	signs         map[string]bool // kind and sign
}

func (c *Config) checkRules() error {
	k := &ruleChecker{devices: map[string]*NTCIPDevice{}, names: map[string]bool{},
		tokens: map[string]bool{c.Token: true}, signs: map[string]bool{}}
	for i := range c.NTCIP {
		k.devices[c.NTCIP[i].Name] = &c.NTCIP[i]
	}
	for _, s := range OpenSources(c) {
		k.tokens[s.Token()] = true
	}
	for i := range c.Cameras {
		k.tokens[c.Cameras[i].Token] = true
	}
	for i := range c.QueueWarnings {
		q := &c.QueueWarnings[i]
		if err := q.check(k); err != nil {
			return fmt.Errorf("queueWarnings[%d] %s: %w", i, q.Name, err)
		}
	}
	for i := range c.StoppedVehicles {
		q := &c.StoppedVehicles[i]
		if err := q.check(k); err != nil {
			return fmt.Errorf("stoppedVehicles[%d] %s: %w", i, q.Name, err)
		}
	}
	for i := range c.WrongWay {
		q := &c.WrongWay[i]
		if err := q.check(k); err != nil {
			return fmt.Errorf("wrongWay[%d] %s: %w", i, q.Name, err)
		}
	}
	return c.checkWindWarnings(k)
}

func orDefault[T int | float64](v *T, d T) {
	if *v == 0 {
		*v = d
	}
}

// base checks and completes the shared settings.
func (k *ruleChecker) base(b *RuleBase) error {
	if b.Name == "" || k.names[b.Name] {
		return errors.New("each rule needs a unique name")
	}
	k.names[b.Name] = true
	if b.Token == "" || k.tokens[b.Token] {
		return errors.New("needs the token of a device of its own, to report to and be paused through")
	}
	k.tokens[b.Token] = true
	orDefault(&b.Minutes, 10)
	if b.Minutes < 2 || b.Minutes > 60 {
		return errors.New("minutes must be 2 to 60")
	}
	orDefault(&b.Priority, 100)
	if b.Priority < 2 || b.Priority > 255 {
		return errors.New("priority must be 2 to 255")
	}
	return nil
}

// checkSigns checks a rule's signs. Different kinds of rules may share a
// sign; two of one kind may not, as neither would be the more urgent.
func (k *ruleChecker) checkSigns(kind string, b *RuleBase, signs []signText) error {
	if len(signs) == 0 && !b.WatchOnly {
		return errors.New("needs signs, or watchOnly: true")
	}
	for i := range signs {
		s := &signs[i]
		dev := k.devices[s.sign]
		if dev == nil || dev.Kind != "sign" {
			return fmt.Errorf("there is no ntcip sign %q", s.sign)
		}
		if k.signs[kind+" "+s.sign] {
			return fmt.Errorf("%s already has a rule of this kind; one per sign", s.sign)
		}
		k.signs[kind+" "+s.sign] = true
		if !dev.Writable && !b.WatchOnly {
			return fmt.Errorf("%s must be writable for the rule to put warnings on it", s.sign)
		}
		for l := range s.texts {
			m, err := ntcip.ParseMessage(b.message(s, l))
			if err != nil {
				return fmt.Errorf("%s: %v", s.sign, err)
			}
			if m.Multi == "" {
				return fmt.Errorf("%s: a warning can't be blank", s.sign)
			}
		}
	}
	return nil
}

// logics makes the logic of every rule, the most urgent first: where rules
// share a sign, it shows the first that has something to say.
func (c *Config) logics() []ruleLogic {
	var out []ruleLogic
	for i := range c.WrongWay {
		out = append(out, newWrongWay(&c.WrongWay[i]))
	}
	for i := range c.StoppedVehicles {
		out = append(out, newStoppedVehicle(&c.StoppedVehicles[i]))
	}
	for i := range c.QueueWarnings {
		out = append(out, newQueueLogic(&c.QueueWarnings[i]))
	}
	return out
}

// ---- the running rule ----

type rule struct {
	cfg   *RuleBase
	agent *Agent
	qs    *queueState
	signs []*ruleSign

	mu          sync.Mutex
	logic       ruleLogic
	pausedUntil time.Time
	last        string // the last report, to send changes at once
	lastAt      time.Time
}

// ruleSign is a sign as one rule sees it.
type ruleSign struct {
	signText
	rule  *rule
	board *board

	// Guarded by the rule's mu.
	showing bool
	err     string
}

// board is a sign that rules put warnings on. One worker looks after it, on
// behalf of all of them; only that uses these fields.
type board struct {
	ps    *pollState
	rules []*ruleSign // the most urgent first
	wake  chan struct{}

	known   bool      // whether it is known if a warning of ours is up
	cur     *ruleSign // whose is up, nil for none
	level   level
	renewed time.Time // when it was last put up
	checked time.Time
	// After a failure the same is not tried again before retryAt. Something
	// else is: a more urgent warning must not wait for a refused one.
	retryAt     time.Time
	failed      *ruleSign
	failedLevel level
}

func (a *Agent) openRules() error {
	boards := map[string]*board{}
	for _, logic := range a.cfg.logics() {
		cfg := logic.base()
		qs, err := a.queue(cfg.Token, cfg.Name)
		if err != nil {
			return err
		}
		r := &rule{cfg: cfg, agent: a, qs: qs, logic: logic}
		r.pausedUntil = readTime(r.path("paused-until"))
		if w, ok := logic.(*wrongWay); ok {
			w.path = r.path("active-until")
			w.until = readTime(w.path)
		}
		a.rules = append(a.rules, r)
		if cfg.WatchOnly {
			continue
		}
		for _, t := range logic.signTexts() {
			b := boards[t.sign]
			if b == nil {
				b = &board{ps: a.polls[t.sign], wake: make(chan struct{}, 1)}
				boards[t.sign] = b
				a.boards = append(a.boards, b)
			}
			s := &ruleSign{signText: t, rule: r, board: b}
			b.rules, r.signs = append(b.rules, s), append(r.signs, s)
		}
	}
	return nil
}

// path is a file next to the rule's buffer, for what must survive a restart.
func (r *rule) path(name string) string {
	return filepath.Join(QueueDir(r.agent.cfg.DataDir, r.cfg.Token), name)
}

func readTime(path string) time.Time {
	b, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return t
}

func writeTime(path string, t time.Time) error {
	return os.WriteFile(path, []byte(t.UTC().Format(time.RFC3339)), 0o600)
}

func (r *rule) observe(detector string, ts time.Time, values map[string]any) {
	r.mu.Lock()
	used := r.logic.observe(detector, ts, values)
	r.mu.Unlock()
	if used {
		r.report()
		r.wakeSigns()
	}
}

func (r *rule) wakeSigns() {
	for _, s := range r.signs {
		select {
		case s.board.wake <- struct{}{}:
		default:
		}
	}
}

// wants is the level a rule wants its signs to show: clear for no warning,
// unknown to leave them as they are.
func (r *rule) wants(now time.Time) level {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Before(r.pausedUntil) {
		return clear
	}
	return r.logic.state(now)
}

func (s *ruleSign) set(showing bool, err error) {
	r := s.rule
	r.mu.Lock()
	before := s.err
	s.showing, s.err = showing, ""
	if err != nil {
		s.err = err.Error()
	}
	changed := s.err != before // failures are tried again and again
	r.mu.Unlock()
	if err != nil && changed {
		r.agent.log.Warn("warning not shown", "rule", r.cfg.Name, "sign", s.sign, "err", err)
	}
	r.report()
}

// tend brings a sign in line with what its rules want.
func (a *Agent) tend(b *board) {
	now := a.now()
	if b.cur != nil && now.Sub(b.renewed) >= b.cur.rule.cfg.lasts() {
		b.cur.set(false, nil) // it ended by itself
		b.cur = nil
	}
	var top *ruleSign
	want := clear
	for _, s := range b.rules {
		if l := s.rule.wants(now); l > clear && top == nil {
			top, want = s, l
		} else if s != b.cur {
			s.settle()
		}
	}
	if now.Before(b.retryAt) && top == b.failed && want == b.failedLevel {
		return
	}
	b.failed, b.failedLevel = top, want // if it fails
	fail := func(s *ruleSign, err error) {
		if b.cur != nil && b.cur != s {
			b.cur.set(false, nil)
		}
		b.known, b.cur, b.retryAt = false, nil, now.Add(signRetry)
		s.set(false, err)
	}
	if !b.known {
		// After a restart or a failure: is one of our warnings up?
		if err := a.adopt(b, now); err != nil && top == nil {
			b.retryAt = now.Add(signRetry)
			return
		}
	}
	if b.cur != nil && b.cur != top && b.cur.rule.wants(now) == unknown &&
		(top == nil || slices.Index(b.rules, b.cur) < slices.Index(b.rules, top)) {
		return // not known to be over: stays until it ends by itself
	}
	if top == nil && b.cur == nil {
		return
	}

	same := top != nil && b.cur == top && b.level == want
	if same && now.Sub(b.checked) < signCheck {
		return
	}
	up := false // whether our current warning is still what the sign shows
	if b.cur != nil {
		multi, _, err := a.shown(b)
		if err != nil {
			fail(b.cur, err)
			return
		}
		up = multi == ntcip.MULTI(b.cur.texts[b.level])
		b.checked = now
	}
	if same && up && now.Sub(b.renewed) < top.rule.cfg.lasts()/2 {
		top.set(true, nil)
		return
	}
	// Take ours down if nothing follows, or if what follows has a lower
	// priority, which the sign would refuse. If something more important
	// came up in the meantime, the sign refuses this too.
	if old := b.cur; old != nil && (top == nil || up && old.rule.cfg.Priority > top.rule.cfg.Priority) {
		if up {
			if err := b.ps.src.Write("message", old.rule.cfg.message(&old.signText, clear)); err != nil {
				fail(old, err)
				return
			}
			a.log.Info("warning ended", "rule", old.rule.cfg.Name, "sign", old.sign)
		}
		b.cur = nil
		old.set(false, nil)
	}
	if top != nil {
		if err := b.ps.src.Write("message", top.rule.cfg.message(&top.signText, want)); err != nil {
			fail(top, err)
			return
		}
		if b.cur != nil && b.cur != top {
			b.cur.set(false, nil)
		}
		b.known, b.cur, b.level, b.renewed, b.checked = true, top, want, now, now
		top.set(true, nil)
		if !same {
			a.log.Info("warning shown", "rule", top.rule.cfg.Name, "sign", top.sign, "text", top.texts[want])
		}
	}
	if !same {
		a.shown(b) // tells the server what the sign shows now
	}
}

// settle drops the error of a warning that is no longer wanted.
func (s *ruleSign) settle() {
	s.rule.mu.Lock()
	had := s.err != ""
	s.rule.mu.Unlock()
	if had {
		s.set(false, nil)
	}
}

// adopt finds out whether one of our warnings is on the sign.
func (a *Agent) adopt(b *board, now time.Time) error {
	multi, left, err := a.shown(b)
	if err != nil {
		return err
	}
	b.known, b.cur = true, nil
	for _, s := range b.rules {
		for l, text := range s.texts {
			if multi == ntcip.MULTI(text) {
				b.cur, b.level, b.checked = s, l, time.Time{}
				b.renewed = now
				if left > 0 && left < s.rule.cfg.lasts() {
					b.renewed = now.Add(left - s.rule.cfg.lasts())
				}
				s.set(true, nil)
				return nil
			}
		}
	}
	return nil
}

// shown reads what a sign shows, and for how long still (0 for no end).
func (a *Agent) shown(b *board) (string, time.Duration, error) {
	ts := a.now()
	values, errs := b.ps.src.Read()
	a.record(b.ps, ts, values, errs)
	multi, ok := values["message_multi"].(string)
	if !ok {
		return "", 0, errors.Join(append(errs, errors.New("the sign does not say what it shows"))...)
	}
	left, _ := values["minutes_left"].(float64)
	return multi, time.Duration(left) * time.Minute, nil
}

// runRules runs until ctx ends. Each sign has its own worker, so that one
// that does not answer never delays another. Warnings that are up when it
// ends run out by themselves.
func (a *Agent) runRules(ctx context.Context, wg *sync.WaitGroup) {
	loop := func(wake <-chan struct{}, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				fn()
				select {
				case <-ctx.Done():
					return
				case <-wake:
				case <-t.C:
				}
			}
		}()
	}
	for _, r := range a.rules {
		loop(nil, r.report)
	}
	for _, b := range a.boards {
		loop(b.wake, func() { a.tend(b) })
	}
}

// execute carries out a command: {"stream": "paused", "value": 30} takes
// the rule's warnings down and keeps them off for 30 minutes; 0 or false
// ends that.
func (r *rule) execute(c command) error {
	stream, value, err := writeParams(c)
	if err != nil {
		return err
	}
	if stream != "paused" {
		return fmt.Errorf("%q is not writable on a rule; paused is", stream)
	}
	pause, err := pauseMinutes(value)
	if err != nil {
		return err
	}
	until := r.agent.now().Add(pause)
	// On disk, so that a restart does not undo what an operator decided.
	if err := writeTime(r.path("paused-until"), until); err != nil {
		return err
	}
	r.mu.Lock()
	r.pausedUntil = until
	if pause > 0 {
		r.logic.dismiss()
	}
	r.mu.Unlock()
	r.agent.log.Info("rule paused", "rule", r.cfg.Name, "for", pause)
	r.report()
	r.wakeSigns()
	return nil
}

// pauseMinutes reads the value of a paused command.
func pauseMinutes(value json.RawMessage) (time.Duration, error) {
	var minutes float64
	if string(value) != "false" {
		if err := json.Unmarshal(value, &minutes); err != nil || minutes < 0 || minutes > maxPauseMinutes || string(value) == "null" {
			return 0, fmt.Errorf("paused takes a number of minutes, up to %d, or 0 to resume", maxPauseMinutes)
		}
	}
	return time.Duration(minutes * float64(time.Minute)), nil
}

// RuleStatus describes a rule.
type RuleStatus struct {
	Name string `json:"name"`
	// State is clear or unknown, slow or stopped for a queue, active for the
	// other rules, and for the wind high_wind, no_data, blanked or off.
	State        string     `json:"state"`
	SignsShowing int        `json:"signsShowing"`
	SignError    string     `json:"signError,omitempty"`
	PausedUntil  *time.Time `json:"pausedUntil,omitempty"`
	WatchOnly    bool       `json:"watchOnly,omitempty"`
}

func (r *rule) status(now time.Time) RuleStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, _ := r.describe(now)
	return st
}

// describe is the rule's state and the streams it reports. The caller holds
// r.mu.
func (r *rule) describe(now time.Time) (RuleStatus, map[string]any) {
	state := r.logic.state(now)
	st := RuleStatus{Name: r.cfg.Name, WatchOnly: r.cfg.WatchOnly}
	var problems []string
	for _, s := range r.signs {
		if s.showing {
			st.SignsShowing++
		}
		if s.err != "" {
			problems = append(problems, s.sign+": "+s.err)
		}
	}
	st.SignError = strings.Join(problems, "; ")
	if now.Before(r.pausedUntil) {
		st.PausedUntil = timePtr(r.pausedUntil)
	}
	values := map[string]any{"signs_showing": st.SignsShowing, "sign_error": st.SignError, "paused": st.PausedUntil != nil}
	r.logic.report(state, values)
	for _, k := range []string{"queue_state", "warning_state"} {
		if s, ok := values[k].(string); ok {
			st.State = s
		}
	}
	return st, values
}

// report buffers the rule's state for the server: changes at once, and
// otherwise every minute.
func (r *rule) report() {
	now := r.agent.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	_, values := r.describe(now)
	b, _ := json.Marshal(values)
	if string(b) == r.last && now.Sub(r.lastAt) < ruleReport {
		return
	}
	r.last, r.lastAt = string(b), now
	if err := r.qs.q.Append(line(now, values)); err != nil {
		r.agent.log.Error("buffering failed", "rule", r.cfg.Name, "err", err)
	}
}

// CheckSigns has every sign of the rules check the messages it may have to
// show, without showing them, and returns the outcome by rule and sign. It
// writes to the signs' message memory.
func CheckSigns(cfg *Config, report func(rule, sign string, err error)) {
	for _, logic := range cfg.logics() {
		b := logic.base()
		if b.WatchOnly {
			continue
		}
		for _, s := range logic.signTexts() {
			i := slices.IndexFunc(cfg.NTCIP, func(d NTCIPDevice) bool { return d.Name == s.sign })
			d := &cfg.NTCIP[i]
			c := ntcip.NewClient(d.options())
			var err error
			for l, text := range s.texts {
				m, perr := ntcip.ParseMessage(b.message(&s, l))
				if perr == nil {
					perr = c.CheckMessage(m, d.Slot)
				}
				if perr != nil {
					err = errors.Join(err, fmt.Errorf("%q: %w", text, perr))
				}
			}
			c.Close()
			report(b.Name, s.sign, err)
		}
	}
	for i := range cfg.WindWarnings {
		w := &cfg.WindWarnings[i]
		if w.WatchOnly {
			continue
		}
		for _, sign := range w.Signs {
			d := &cfg.NTCIP[slices.IndexFunc(cfg.NTCIP, func(d NTCIPDevice) bool { return d.Name == sign })]
			c := ntcip.NewClient(d.options())
			var err error
			for _, text := range []string{"  0", " 29", "123", noGust} {
				m, perr := ntcip.ParseMessage(w.message(text))
				if perr == nil {
					perr = c.CheckMessage(m, d.Slot)
				}
				if perr != nil {
					err = errors.Join(err, fmt.Errorf("%q: %w", text, perr))
				}
			}
			c.Close()
			report(w.Name, sign, err)
		}
	}
}
