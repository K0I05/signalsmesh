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

// QueueWarning is a rule that runs in the edge node itself, so it works
// without the server: when the detectors see a queue, the signs upstream
// warn of it.
//
// It is built to fail towards an honest sign. Every warning ends by itself
// after Minutes and is renewed only while fresh readings still show the
// queue. Missing readings never raise a warning and never clear one.
type QueueWarning struct {
	Name string `json:"name"`
	// Token is of the SignalsMesh device the rule reports to and is paused
	// through. It must be a device of its own.
	Token string `json:"token"`
	// Detectors are the zones watched. A queue in any of them counts.
	Detectors []QueueDetector `json:"detectors"`
	Signs     []QueueSign     `json:"signs"`

	// Speeds in km/h. Traffic below SlowBelow (70) is slow, below
	// StoppedBelow (25) stopped, and it flows again from ClearAbove
	// (SlowBelow + 10).
	SlowBelow    float64 `json:"slowBelow"`
	StoppedBelow float64 `json:"stoppedBelow"`
	ClearAbove   float64 `json:"clearAbove"`
	// RaiseAfter (2) and ClearAfter (3) are how many sample periods in a row
	// must agree before the state goes up or down.
	RaiseAfter int `json:"raiseAfter"`
	ClearAfter int `json:"clearAfter"`
	// StaleAfter is how old a zone's last reading may be. Default 3m.
	StaleAfter Duration `json:"staleAfter"`

	// Minutes until a warning ends by itself unless renewed. Default 10.
	Minutes int `json:"minutes"`
	// Priority of the warnings, 1 to 255. The default of 100 is below that
	// of messages people send (128), so theirs stay.
	Priority int `json:"priority"`
	// WatchOnly reports what the rule sees without touching the signs.
	WatchOnly bool `json:"watchOnly"`
}

// QueueDetector names an ntcip detector and the zones of it to watch.
type QueueDetector struct {
	Name  string `json:"name"`
	Zones []int  `json:"zones"`
}

// QueueSign names an ntcip sign and what it says.
type QueueSign struct {
	Name    string `json:"name"`
	Slow    string `json:"slow"`
	Stopped string `json:"stopped"`
	Beacon  bool   `json:"beacon"`
}

const (
	defaultSlow    = "SLOW TRAFFIC\nAHEAD\nPREPARE TO STOP"
	defaultStopped = "STOPPED TRAFFIC\nAHEAD\nPREPARE TO STOP"

	// Occupancy, in percent. Below quietOccupancy a low speed is a lone slow
	// vehicle, not a queue. The other two stand in for a missing speed:
	// vehicles that do not move have none.
	quietOccupancy   = 10
	slowOccupancy    = 30
	stoppedOccupancy = 50

	signCheck  = 30 * time.Second // how often a sign with a warning is looked at
	signRetry  = 10 * time.Second
	ruleReport = time.Minute // at least this often, so silence can raise an alarm

	maxPauseMinutes = 24 * 60
)

func (c *Config) checkQueueWarnings() error {
	devices := map[string]*NTCIPDevice{}
	for i := range c.NTCIP {
		devices[c.NTCIP[i].Name] = &c.NTCIP[i]
	}
	names, signs, tokens := map[string]bool{}, map[string]bool{}, map[string]bool{c.Token: true}
	for _, s := range OpenSources(c) {
		tokens[s.Token()] = true
	}
	for i := range c.Cameras {
		tokens[c.Cameras[i].Token] = true
	}
	for i := range c.QueueWarnings {
		q := &c.QueueWarnings[i]
		where := fmt.Sprintf("queueWarnings[%d] %s", i, q.Name)
		if q.Name == "" || names[q.Name] {
			return fmt.Errorf("%s: each rule needs a unique name", where)
		}
		names[q.Name] = true
		if q.Token == "" || tokens[q.Token] {
			return fmt.Errorf("%s: needs the token of a device of its own, to report to and be paused through", where)
		}
		tokens[q.Token] = true
		def := func(v *float64, d float64) {
			if *v == 0 {
				*v = d
			}
		}
		defInt := func(v *int, d int) {
			if *v == 0 {
				*v = d
			}
		}
		def(&q.SlowBelow, 70)
		def(&q.StoppedBelow, min(25, q.SlowBelow/2))
		def(&q.ClearAbove, q.SlowBelow+10)
		if q.StoppedBelow < 0 || q.StoppedBelow >= q.SlowBelow || q.SlowBelow > q.ClearAbove {
			return fmt.Errorf("%s: speeds must go up from stoppedBelow to slowBelow to clearAbove", where)
		}
		defInt(&q.RaiseAfter, 2)
		defInt(&q.ClearAfter, 3)
		if q.RaiseAfter < 1 || q.ClearAfter < 1 {
			return fmt.Errorf("%s: raiseAfter and clearAfter must be at least 1", where)
		}
		defInt(&q.Minutes, 10)
		if q.Minutes < 2 || q.Minutes > 60 {
			return fmt.Errorf("%s: minutes must be 2 to 60", where)
		}
		defInt(&q.Priority, 100)
		if q.Priority < 2 || q.Priority > 255 {
			return fmt.Errorf("%s: priority must be 2 to 255", where)
		}
		q.StaleAfter = Duration(q.StaleAfter.or(3 * time.Minute))
		if len(q.Detectors) == 0 {
			return fmt.Errorf("%s: needs detectors", where)
		}
		zones := map[string]bool{}
		for _, d := range q.Detectors {
			dev := devices[d.Name]
			if dev == nil || dev.Kind != "detector" {
				return fmt.Errorf("%s: there is no ntcip detector %q", where, d.Name)
			}
			if every := dev.Every.or(30 * time.Second); time.Duration(q.StaleAfter) < 2*every {
				return fmt.Errorf("%s: staleAfter must be at least twice the %s that %s is read every", where, every, d.Name)
			}
			if len(d.Zones) == 0 {
				return fmt.Errorf("%s: say which zones of %s to watch", where, d.Name)
			}
			for _, z := range d.Zones {
				key := zoneKey(d.Name, z)
				if z < 1 || z > 255 || zones[key] || len(dev.Zones) > 0 && !slices.Contains(dev.Zones, z) {
					return fmt.Errorf("%s: zone %d of %s is listed twice or not read", where, z, d.Name)
				}
				zones[key] = true
			}
		}
		if len(q.Signs) == 0 && !q.WatchOnly {
			return fmt.Errorf("%s: needs signs, or watchOnly: true", where)
		}
		for j := range q.Signs {
			s := &q.Signs[j]
			dev := devices[s.Name]
			if dev == nil || dev.Kind != "sign" {
				return fmt.Errorf("%s: there is no ntcip sign %q", where, s.Name)
			}
			if signs[s.Name] {
				return fmt.Errorf("%s: %s is already used by a queue warning; one rule per sign", where, s.Name)
			}
			signs[s.Name] = true
			if !dev.Writable && !q.WatchOnly {
				return fmt.Errorf("%s: %s must be writable for the rule to put warnings on it", where, s.Name)
			}
			if s.Slow == "" {
				s.Slow = defaultSlow
			}
			if s.Stopped == "" {
				s.Stopped = defaultStopped
			}
			for _, l := range []level{slow, stopped} {
				m, err := ntcip.ParseMessage(q.message(s, l))
				if err != nil {
					return fmt.Errorf("%s: %s: %v", where, s.Name, err)
				}
				if m.Multi == "" {
					return fmt.Errorf("%s: %s: a warning can't be blank", where, s.Name)
				}
			}
		}
	}
	return nil
}

func zoneKey(detector string, zone int) string { return fmt.Sprintf("%s/%d", detector, zone) }

// message is what a sign is sent at a level; clear blanks it.
func (q *QueueWarning) message(s *QueueSign, l level) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"text": s.text(l), "minutes": q.Minutes, "priority": q.Priority,
		"beacon": s.Beacon && l > clear})
	return b
}

func (s *QueueSign) text(l level) string {
	switch l {
	case slow:
		return s.Slow
	case stopped:
		return s.Stopped
	}
	return ""
}

// ---- what the detectors say ----

// level is how traffic moves, worst last.
type level int

const (
	unknown level = iota - 1
	clear
	slow
	stopped
)

func (l level) String() string { return [...]string{"unknown", "clear", "slow", "stopped"}[l+1] }

// zoneState follows one detection zone.
type zoneState struct {
	level  level // unknown until enough samples agree
	seen   time.Time
	up     int   // samples in a row that say worse than level
	upTo   level // the mildest of them
	down   int   // and better
	downTo level // the worst of them
}

// sample takes a finished sample period into account.
func (z *zoneState) sample(l level, q *QueueWarning) {
	if z.level == unknown {
		// A first state: settle on it like on any change.
		if l == clear {
			z.up, z.down = 0, z.down+1
			if z.down >= q.ClearAfter {
				*z = zoneState{level: clear, seen: z.seen}
			}
			return
		}
		z.down = 0
	}
	switch {
	case l > z.level:
		if z.down = 0; z.up == 0 || l < z.upTo {
			z.upTo = l
		}
		if z.up++; z.up >= q.RaiseAfter {
			z.level, z.up = z.upTo, 0
		}
	case l < z.level:
		if z.up = 0; z.down == 0 || l > z.downTo {
			z.downTo = l
		}
		if z.down++; z.down >= q.ClearAfter {
			z.level, z.down = z.downTo, 0
		}
	default:
		z.up, z.down = 0, 0
	}
}

// judge says what a reading of a zone means. ok is false when it holds no
// usable sample.
func (q *QueueWarning) judge(now level, zone int, values map[string]any) (l level, ok bool) {
	name := fmt.Sprintf("zone%d.", zone)
	switch status, _ := values[name+"status"].(string); status {
	case "", "ok", "other", "override":
	case "max_presence":
		// A vehicle has stood there for very long: a standstill, or a stuck
		// detector. Not a reason to warn, but no reason to stop either.
		return now, now > clear
	default:
		return now, false
	}
	speed, hasSpeed := values[name+"speed"].(float64)
	occupancy, hasOcc := values[name+"occupancy"].(float64)
	volume, hasVolume := values[name+"volume"].(float64)
	if hasSpeed && !(hasVolume && volume == 0) {
		switch {
		case speed >= q.ClearAbove:
			return clear, true
		case hasOcc && occupancy < quietOccupancy:
			return max(now, clear), true
		case speed < q.StoppedBelow:
			return stopped, true
		case speed < q.SlowBelow || now > clear:
			return slow, true
		}
		return clear, true
	}
	if !hasOcc {
		return now, false
	}
	switch {
	case occupancy >= stoppedOccupancy:
		return stopped, true
	case occupancy >= slowOccupancy || now > clear && occupancy >= quietOccupancy:
		return slow, true
	}
	return clear, true
}

// ---- the running rule ----

type queueRule struct {
	cfg   *QueueWarning
	agent *Agent
	qs    *queueState
	signs []*warnSign

	mu          sync.Mutex
	zones       map[string]*zoneState
	pausedUntil time.Time
	last        string // the last report, to send changes at once
	lastAt      time.Time
}

// warnSign is one sign of a rule. Only its own worker uses it, except for
// the last two fields.
type warnSign struct {
	cfg  *QueueSign
	ps   *pollState
	wake chan struct{}

	level   level     // of the warning last put up
	touched bool      // a warning of ours may be up; true at first, after a restart
	renewed time.Time // when it was last put up
	checked time.Time
	retryAt time.Time

	// Guarded by the rule's mu.
	showing bool
	err     string
}

func (a *Agent) openQueueRule(cfg *QueueWarning) (*queueRule, error) {
	qs, err := a.queue(cfg.Token, cfg.Name)
	if err != nil {
		return nil, err
	}
	r := &queueRule{cfg: cfg, agent: a, qs: qs, zones: map[string]*zoneState{}}
	for _, d := range cfg.Detectors {
		for _, z := range d.Zones {
			r.zones[zoneKey(d.Name, z)] = &zoneState{level: unknown}
		}
	}
	if !cfg.WatchOnly {
		for i := range cfg.Signs {
			s := &cfg.Signs[i]
			r.signs = append(r.signs, &warnSign{cfg: s, ps: a.polls[s.Name], wake: make(chan struct{}, 1), touched: true})
		}
	}
	if b, err := os.ReadFile(r.pausePath()); err == nil {
		r.pausedUntil, _ = time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	}
	return r, nil
}

func (r *queueRule) pausePath() string {
	return filepath.Join(QueueDir(r.agent.cfg.DataDir, r.cfg.Token), "paused-until")
}

// observe takes in a reading of a detector.
func (r *queueRule) observe(detector string, ts time.Time, values map[string]any) {
	r.mu.Lock()
	used := false
	for _, d := range r.cfg.Detectors {
		if d.Name != detector {
			continue
		}
		for _, n := range d.Zones {
			z := r.zones[zoneKey(d.Name, n)]
			if !z.fresh(ts, r.cfg) {
				// What was seen before a gap says nothing about now.
				*z = zoneState{level: unknown}
			}
			if l, ok := r.cfg.judge(z.level, n, values); ok {
				z.seen, used = ts, true
				z.sample(l, r.cfg)
			}
		}
	}
	r.mu.Unlock()
	if used {
		r.wakeSigns()
		r.report()
	}
}

func (r *queueRule) wakeSigns() {
	for _, s := range r.signs {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (z *zoneState) fresh(now time.Time, q *QueueWarning) bool {
	return !z.seen.IsZero() && now.Sub(z.seen) <= time.Duration(q.StaleAfter)
}

// state is how traffic moves in the worst zone. Without a queue it is clear
// only if every zone says so. The caller holds r.mu.
func (r *queueRule) state(now time.Time) level {
	worst, missing := clear, false
	for _, z := range r.zones {
		if z.level == unknown || !z.fresh(now, r.cfg) {
			missing = true
			continue
		}
		worst = max(worst, z.level)
	}
	if worst == clear && missing {
		return unknown
	}
	return worst
}

// tend brings a sign in line with what the detectors say.
func (r *queueRule) tend(s *warnSign) {
	now := r.agent.now()
	r.mu.Lock()
	want := r.state(now)
	if now.Before(r.pausedUntil) {
		want = clear
	}
	if s.showing && now.Sub(s.renewed) >= time.Duration(r.cfg.Minutes)*time.Minute {
		s.showing = false // it ended by itself
	}
	r.mu.Unlock()
	defer r.report()
	if want == unknown || now.Before(s.retryAt) {
		return // what is up stays until it ends by itself
	}
	done := func(showing bool, err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		before := s.err
		s.showing, s.err = showing, ""
		if err != nil {
			s.err, s.retryAt = err.Error(), now.Add(signRetry)
			if s.err != before { // it is tried again and again
				r.agent.log.Warn("queue warning: sign", "rule", r.cfg.Name, "sign", s.cfg.Name, "err", err)
			}
		}
	}
	if want == clear {
		if !s.touched {
			return
		}
		ours, err := r.ours(s, slow, stopped)
		if err == nil && ours {
			// The sign refuses this if something more important came up
			// in the meantime.
			if err = s.ps.src.Write("message", r.cfg.message(s.cfg, clear)); err == nil {
				r.agent.log.Info("queue warning ended", "rule", r.cfg.Name, "sign", s.cfg.Name)
				r.agent.Poll(s.ps)
			}
		}
		done(err != nil && s.showing, err)
		if err == nil {
			s.touched, s.level = false, clear
		}
		return
	}
	if want == s.level && s.touched {
		if now.Sub(s.checked) < signCheck {
			return
		}
		s.checked = now
		if ours, err := r.ours(s, want); err == nil && ours &&
			now.Sub(s.renewed) < time.Duration(r.cfg.Minutes)*time.Minute/2 {
			done(true, nil)
			return
		}
	}
	s.touched = true
	err := s.ps.src.Write("message", r.cfg.message(s.cfg, want))
	if err == nil {
		if s.level != want {
			r.agent.log.Info("queue warning shown", "rule", r.cfg.Name, "sign", s.cfg.Name, "traffic", want)
			r.agent.Poll(s.ps)
		}
		s.level, s.renewed, s.checked = want, now, now
	} else {
		s.level = clear // write it again next time
	}
	done(err == nil, err)
}

// ours reads a sign and reports whether it shows this rule's warning for
// one of the levels.
func (r *queueRule) ours(s *warnSign, levels ...level) (bool, error) {
	ts := r.agent.now()
	values, errs := s.ps.src.Read()
	r.agent.record(s.ps, ts, values, errs)
	multi, ok := values["message_multi"].(string)
	if !ok {
		return false, errors.Join(append(errs, errors.New("the sign does not say what it shows"))...)
	}
	for _, l := range levels {
		if multi == ntcip.MULTI(s.cfg.text(l)) {
			return true, nil
		}
	}
	return false, nil
}

// run tends the signs until ctx ends, each on its own so that one that does
// not answer never delays another. Warnings that are up then end by themselves.
func (r *queueRule) run(ctx context.Context, wg *sync.WaitGroup) {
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
	loop(nil, r.report)
	for _, s := range r.signs {
		loop(s.wake, func() { r.tend(s) })
	}
}

// execute carries out a command: {"stream": "paused", "value": 30} takes
// the rule's warnings down and keeps them off for 30 minutes; 0 or false
// ends that.
func (r *queueRule) execute(c command) error {
	stream, value, err := writeParams(c)
	if err != nil {
		return err
	}
	if stream != "paused" {
		return fmt.Errorf("%q is not writable on a queue warning; paused is", stream)
	}
	var minutes float64
	if string(value) != "false" {
		if err := json.Unmarshal(value, &minutes); err != nil || minutes < 0 || minutes > maxPauseMinutes || string(value) == "null" {
			return fmt.Errorf("paused takes a number of minutes, up to %d, or 0 to resume", maxPauseMinutes)
		}
	}
	until := r.agent.now().Add(time.Duration(minutes * float64(time.Minute)))
	// On disk, so that a restart does not undo what an operator decided.
	if err := os.WriteFile(r.pausePath(), []byte(until.UTC().Format(time.RFC3339)), 0o600); err != nil {
		return err
	}
	r.mu.Lock()
	r.pausedUntil = until
	r.mu.Unlock()
	r.agent.log.Info("queue warning paused", "rule", r.cfg.Name, "minutes", minutes)
	r.wakeSigns()
	r.report()
	return nil
}

// RuleStatus describes a queue warning.
type RuleStatus struct {
	Name         string     `json:"name"`
	State        string     `json:"state"` // clear, slow, stopped or unknown
	SignsShowing int        `json:"signsShowing"`
	SignError    string     `json:"signError,omitempty"`
	PausedUntil  *time.Time `json:"pausedUntil,omitempty"`
	WatchOnly    bool       `json:"watchOnly,omitempty"`
}

// status needs r.mu held.
func (r *queueRule) status(now time.Time) RuleStatus {
	st := RuleStatus{Name: r.cfg.Name, State: r.state(now).String(), WatchOnly: r.cfg.WatchOnly}
	var problems []string
	for _, s := range r.signs {
		if s.showing {
			st.SignsShowing++
		}
		if s.err != "" {
			problems = append(problems, s.cfg.Name+": "+s.err)
		}
	}
	st.SignError = strings.Join(problems, "; ")
	if now.Before(r.pausedUntil) {
		st.PausedUntil = timePtr(r.pausedUntil)
	}
	return st
}

// report buffers the rule's state for the server: changes at once, and
// otherwise every minute.
func (r *queueRule) report() {
	now := r.agent.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status(now)
	values := map[string]any{"queue_state": st.State, "signs_showing": st.SignsShowing, "sign_error": st.SignError,
		"paused": st.PausedUntil != nil}
	if st.State != unknown.String() {
		values["queue"] = st.State != clear.String()
	}
	b, _ := json.Marshal(values)
	if string(b) == r.last && now.Sub(r.lastAt) < ruleReport {
		return
	}
	r.last, r.lastAt = string(b), now
	if err := r.qs.q.Append(line(now, values)); err != nil {
		r.agent.log.Error("buffering failed", "rule", r.cfg.Name, "err", err)
	}
}

// CheckSigns has every sign of the queue warnings check the messages it may
// have to show, without showing them, and returns the outcome by rule and
// sign. It writes to the signs' message memory.
func CheckSigns(cfg *Config, report func(rule, sign string, err error)) {
	for i := range cfg.QueueWarnings {
		q := &cfg.QueueWarnings[i]
		if q.WatchOnly {
			continue
		}
		for j := range q.Signs {
			s := &q.Signs[j]
			for k := range cfg.NTCIP {
				d := &cfg.NTCIP[k]
				if d.Name != s.Name {
					continue
				}
				c := ntcip.NewClient(d.options())
				var err error
				for _, l := range []level{slow, stopped} {
					m, perr := ntcip.ParseMessage(q.message(s, l))
					if perr == nil {
						perr = c.CheckMessage(m, d.Slot)
					}
					if perr != nil {
						err = errors.Join(err, fmt.Errorf("%s message: %w", l, perr))
					}
				}
				c.Close()
				report(q.Name, s.Name, err)
			}
		}
	}
}
