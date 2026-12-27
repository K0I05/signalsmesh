package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// A wind warning shows the strongest gust of a few weather stations on signs
// and flashes beacons while it is dangerous. Unlike the other rules it goes by
// the clock: once every period it reads the stations, decides, and tells every
// sign and beacon, also when no station answers. Missing data is a finding of
// its own here. It never ends an event by itself, and once it has lasted for a
// number of periods everything goes dark.
//
// What it sends ends by itself after a few periods unless it is renewed, so
// signs and beacons go dark when the edge node or the network fails.

// WindWarning is the configuration of one.
type WindWarning struct {
	RuleBase // Minutes is by default one period less than BlankAfter
	// Stations are ntcip weather stations. The highest valid gust counts.
	Stations []string `json:"stations"`
	// Signs show the gust in km/h and nothing else; no other rule may use them.
	Signs []string `json:"signs"`
	// Beacons flash during an event. The rule's name is the reason they get.
	Beacons []string `json:"beacons"`

	Every     Duration `json:"every"`     // the period, default 5m
	Threshold int      `json:"threshold"` // km/h at which an event starts and goes on, default 70
	Hold      Duration `json:"hold"`      // how long an event lasts after the last such gust, default 30m
	// BlankAfter is how many periods in a row without a valid station it takes
	// for signs and beacons to go dark. Default 5. Until then the signs show
	// ---. It is also how many periods in a row a sign may fail before it is
	// told to go blank.
	BlankAfter int `json:"blankAfter"`
	// StuckAfter excludes a station that gives the same gust, other than 0, for
	// more than so many periods. Default 0, for never.
	StuckAfter int `json:"stuckAfter"`
	// NeedDirection excludes a gust without a direction.
	NeedDirection bool `json:"needDirection"`
	// LeaveOutFrozen excludes a station that reads 0 for 6 periods while it
	// blows elsewhere, until it reads something else. Otherwise that is only
	// reported.
	LeaveOutFrozen bool `json:"leaveOutFrozen"`
}

// setUp reports whether the rule has anything to do. One with only a name and
// a token waits for its settings from the server.
func (w *WindWarning) setUp() bool { return len(w.Stations)+len(w.Signs)+len(w.Beacons) > 0 }

const (
	noGust      = "---"
	maxGust     = 972 // tenths of m/s, 350 km/h: more than a sensor survives
	maxStations = 8

	// A station that reads 0 for so many periods, while another has gusts of
	// at least so many km/h, may be frozen.
	becalmedAfter = 6
	becalmedWind  = 20

	windReads      = 3 // attempts to read a station in one period
	windReadPause  = 5 * time.Second
	windWriteRetry = 30 * time.Second
)

func (c *Config) checkWindWarnings(k *ruleChecker) error {
	c.windFile, c.windTaken = nil, map[string]string{}
	for _, l := range c.logics() {
		if !l.base().WatchOnly {
			for _, s := range l.signTexts() {
				c.windTaken[s.sign] = l.base().Name
			}
		}
	}
	taken := maps.Clone(c.windTaken)
	for i := range c.WindWarnings {
		w := &c.WindWarnings[i]
		c.windFile = append(c.windFile, *w) // as written, before the defaults
		err := w.complete(c, taken)
		if err == nil {
			err = k.base(&w.RuleBase)
		}
		if err != nil {
			return fmt.Errorf("windWarnings[%d] %s: %w", i, w.Name, err)
		}
	}
	return nil
}

// complete checks the settings and fills in the defaults. taken has the signs
// that rules use, with the name of each rule, and gets this one's.
func (w *WindWarning) complete(c *Config, taken map[string]string) error {
	w.Every = Duration(w.Every.or(5 * time.Minute))
	every := time.Duration(w.Every)
	if every < time.Minute || every > 15*time.Minute {
		return errors.New("every must be 1m to 15m")
	}
	orDefault(&w.BlankAfter, 5)
	if w.BlankAfter < 2 || w.BlankAfter > 100 {
		return errors.New("blankAfter must be 2 to 100 periods")
	}
	orDefault(&w.Minutes, min(60, max(2, int((time.Duration(w.BlankAfter-1)*every)/time.Minute))))
	if w.Minutes > 60 || w.lasts() < every+time.Minute || w.lasts() > time.Duration(w.BlankAfter)*every {
		return errors.New("what is sent must last at least a minute longer than the period, and no longer than it takes to go dark or 60 minutes")
	}
	orDefault(&w.Priority, 100)
	if w.Priority < 2 || w.Priority > 255 {
		return errors.New("priority must be 2 to 255")
	}
	if len(w.Name) > 100 || strings.ContainsAny(w.Name, ",\n\r\t") {
		return errors.New("the name is at most 100 characters, without commas: beacons get it as the reason")
	}
	orDefault(&w.Threshold, 70)
	if w.Threshold < 1 || w.Threshold > 350 {
		return errors.New("threshold must be 1 to 350 km/h")
	}
	w.Hold = Duration(w.Hold.or(30 * time.Minute))
	if h := time.Duration(w.Hold); h < every || h > 24*time.Hour {
		return errors.New("hold must be at least one period and at most 24h")
	}
	if w.StuckAfter < 0 {
		return errors.New("stuckAfter must be 0 or more")
	}
	if !w.setUp() {
		return nil
	}
	if len(w.Stations) == 0 || len(w.Stations) > maxStations {
		return fmt.Errorf("needs 1 to %d stations", maxStations)
	}
	if len(w.Signs)+len(w.Beacons) == 0 && !w.WatchOnly {
		return errors.New("needs signs or beacons, or watchOnly: true")
	}
	for _, list := range [][]string{w.Stations, w.Signs, w.Beacons} {
		if len(slices.Compact(slices.Sorted(slices.Values(list)))) != len(list) {
			return errors.New("a device is listed twice")
		}
	}
	device := func(name string) *NTCIPDevice {
		if i := slices.IndexFunc(c.NTCIP, func(d NTCIPDevice) bool { return d.Name == name }); i >= 0 {
			return &c.NTCIP[i]
		}
		return nil
	}
	for _, s := range w.Stations {
		if d := device(s); d == nil || d.Kind != "weather" {
			return fmt.Errorf("there is no ntcip weather station %q", s)
		}
	}
	for _, s := range w.Signs {
		d := device(s)
		if d == nil || d.Kind != "sign" {
			return fmt.Errorf("there is no ntcip sign %q", s)
		}
		if w.WatchOnly {
			continue
		}
		if !d.Writable {
			return fmt.Errorf("%s must be writable for the rule to use it", s)
		}
		if other, ok := taken[s]; ok {
			return fmt.Errorf("%s has another rule, %s: a sign that shows the wind can't show anything else", s, other)
		}
	}
	for _, s := range w.Beacons {
		i := slices.IndexFunc(c.Beacons, func(b Beacon) bool { return b.Name == s })
		if i < 0 {
			return fmt.Errorf("there is no beacon %q", s)
		}
		if !c.Beacons[i].Writable && !w.WatchOnly {
			return fmt.Errorf("%s must be writable for the rule to use it", s)
		}
	}
	if !w.WatchOnly {
		for _, s := range w.Signs {
			taken[s] = w.Name
		}
	}
	return nil
}

// message is what a sign is sent for a text; none blanks it. The text is
// padded and set to the right, so it ends in the same place in any font.
func (w *WindWarning) message(text string) json.RawMessage {
	m := map[string]any{"minutes": w.Minutes, "priority": w.Priority}
	if text != "" {
		m["multi"] = gustMULTI(text)
	}
	raw, _ := json.Marshal(m)
	return raw
}

func gustMULTI(text string) string { return "[jl4]" + text }

// kmh turns tenths of m/s into whole km/h, halves up.
func kmh(tenths int64) int { return int((tenths*36 + 50) / 100) }

// ---- the decision ----

// windState is what must survive a restart.
type windState struct {
	At     time.Time  `json:"at"`     // the last period
	Faults int        `json:"faults"` // periods in a row without a valid station
	Event  *windEvent `json:"event,omitempty"`
	Shown  windOutput `json:"shown"` // what was decided last

	Stations    map[string]*windMemory `json:"stations"`
	PausedUntil time.Time              `json:"pausedUntil"`
}

type windEvent struct {
	Start time.Time `json:"start"`
	Over  time.Time `json:"over"` // the last gust at or over the threshold
	Max   int       `json:"max"`  // km/h
	By    []string  `json:"by"`   // stations that were at or over it
}

type windMemory struct {
	Off  bool  `json:"off,omitempty"` // for maintenance
	Raw  int64 `json:"raw"`
	Same int   `json:"same"` // periods in a row with this value
	Calm int   `json:"calm"` // and at 0 while it blew elsewhere
}

// windOutput is what signs and beacons are to do.
type windOutput struct {
	Text  string `json:"text"` // empty for blank
	Flash bool   `json:"flash"`
}

// windReading is what came of reading a station.
type windReading struct {
	ntcip.Wind
	err error
}

// valid checks a reading, and says why it can't be used.
func (w *WindWarning) valid(m *windMemory, r windReading) (gust int, why string) {
	switch {
	case m.Off:
		return 0, "off for maintenance"
	case r.err != nil:
		return 0, "no answer: " + r.err.Error()
	case r.Gust == nil:
		return 0, "the station has no gust reading"
	case *r.Gust == ntcip.NoWind:
		return 0, "the station reports an error or a missing value (65535)"
	case *r.Gust < 0 || *r.Gust > maxGust:
		return 0, fmt.Sprintf("the gust is out of range (%d)", *r.Gust)
	case r.Average != nil && *r.Average != ntcip.NoWind && *r.Gust < *r.Average:
		return 0, fmt.Sprintf("the gust (%d) is below the average (%d)", *r.Gust, *r.Average)
	case w.NeedDirection && (r.GustDirection == nil || *r.GustDirection < 0 || *r.GustDirection >= ntcip.NoHeading):
		return 0, "the gust has no direction"
	case w.StuckAfter > 0 && *r.Gust != 0 && m.Same > w.StuckAfter:
		return 0, fmt.Sprintf("the gust has not changed for %d periods", m.Same)
	}
	return kmh(*r.Gust), ""
}

func (m *windMemory) note(r windReading) {
	switch {
	case r.err != nil || r.Gust == nil || *r.Gust == ntcip.NoWind:
		// A gap does not show that the sensor moves.
	case m.Same > 0 && *r.Gust == m.Raw:
		m.Same++
	default:
		m.Raw, m.Same = *r.Gust, 1
	}
}

// becalmed looks for stations that may be frozen: they read 0 while it blows at
// another. Without another to compare with, that is not known, and stays as it
// was.
func (w *WindWarning) becalmed(st *windState, gusts []int, reasons []string) {
	for i, name := range w.Stations {
		most := -1
		for j, g := range gusts {
			if j != i {
				most = max(most, g)
			}
		}
		switch m := st.Stations[name]; {
		case gusts[i] == 0 && most >= becalmedWind:
			m.Calm++
		case gusts[i] == 0 && most < 0 && w.LeaveOutFrozen:
		default:
			m.Calm = 0
		}
	}
	for i, name := range w.Stations {
		if w.LeaveOutFrozen && reasons[i] == "" && st.Stations[name].Calm >= becalmedAfter {
			gusts[i], reasons[i] = -1, "it reads 0 while the wind blows elsewhere, so it may be frozen"
		}
	}
}

// step decides on one period. ended is an event that this period ended, as
// streams for the log. The caller holds the lock.
func (w *WindWarning) step(st *windState, at time.Time, readings []windReading) (values, ended map[string]any) {
	values = map[string]any{}
	end := func(when time.Time, how string) {
		if e := st.Event; e != nil {
			ended = map[string]any{"event.start": e.Start.UTC().Format(time.RFC3339), "event.minutes": when.Sub(e.Start).Minutes(),
				"event.max_gust": e.Max, "event.stations": strings.Join(e.By, ", "), "event.result": how}
			st.Event = nil
		}
	}
	const error_ = "terminated: system error"
	every := time.Duration(w.Every)
	// Periods that went by while the edge node was off had no valid station.
	if missed := int(at.Sub(st.At)/every) - 1; !st.At.IsZero() && missed > 0 {
		if st.Faults+missed >= w.BlankAfter {
			end(st.At.Add(time.Duration(max(0, w.BlankAfter-st.Faults))*every), error_)
		}
		st.Faults += missed
	}
	st.At = at

	gusts, reasons, best, working, on := make([]int, len(w.Stations)), make([]string, len(w.Stations)), -1, 0, 0
	suspects := 0
	for i, name := range w.Stations {
		m := st.Stations[name]
		m.note(readings[i])
		if gusts[i], reasons[i] = w.valid(m, readings[i]); reasons[i] != "" {
			gusts[i] = -1
		}
	}
	w.becalmed(st, gusts, reasons)
	for i, name := range w.Stations {
		m, why := st.Stations[name], reasons[i]
		s := fmt.Sprintf("station%d.", i+1)
		values[s+"name"], values[s+"enabled"], values[s+"valid"], values[s+"reason"] = name, !m.Off, why == "", why
		for stream, n := range map[string]*int64{"gust": readings[i].Gust, "average": readings[i].Average, "current": readings[i].Current} {
			if n != nil && *n != ntcip.NoWind {
				values[s+stream] = kmh(*n)
			}
		}
		for stream, n := range map[string]*int64{"direction": readings[i].GustDirection, "average_direction": readings[i].AvgDirection, "current_direction": readings[i].CurrDirection} {
			if n != nil && *n < ntcip.NoHeading {
				values[s+stream] = *n
			}
		}
		values[s+"suspect"] = m.Calm >= becalmedAfter
		if m.Calm >= becalmedAfter {
			suspects++
		}
		if !m.Off {
			on++
		}
		if why == "" {
			working++
			if best < 0 || gusts[i] > gusts[best] {
				best = i
			}
		}
	}
	values["suspect_stations"] = suspects

	state := "clear"
	switch {
	case best >= 0:
		st.Faults = 0
		g := gusts[best]
		values["gust"], values["governing_station"] = g, w.Stations[best]
		for i, name := range w.Stations {
			if gusts[i] < w.Threshold {
				continue
			}
			if st.Event == nil {
				st.Event = &windEvent{Start: at}
			}
			if st.Event.Over = at; !slices.Contains(st.Event.By, name) {
				st.Event.By = append(st.Event.By, name)
			}
		}
		if e := st.Event; e != nil {
			if e.Max = max(e.Max, g); g < w.Threshold && at.Sub(e.Over) >= time.Duration(w.Hold) {
				end(at, "ended")
			}
		}
		st.Shown = windOutput{Text: fmt.Sprintf("%3d", g), Flash: st.Event != nil}
		if st.Event != nil {
			state = "high_wind"
		}
	case on == 0:
		// Everything is off on purpose, which is no fault.
		st.Faults = 0
		end(at, "terminated: every station was switched off")
		if st.Shown, state = (windOutput{}), "off"; !w.setUp() {
			state = "not_set_up"
		}
	default:
		if st.Faults++; st.Faults < w.BlankAfter {
			st.Shown, state = windOutput{Text: noGust, Flash: st.Event != nil}, "no_data"
		} else {
			end(at, error_)
			st.Shown, state = windOutput{}, "blanked"
		}
	}
	values["wind_state"], values["high_wind"] = state, st.Event != nil
	values["valid_stations"], values["fault_periods"] = working, st.Faults
	values["degraded"] = working > 0 && working < on
	values["system_error"], values["blanked"] = st.Faults > 0, state == "blanked"
	values["threshold"] = w.Threshold
	values["display"], values["beacons_on"] = st.Shown.Text, st.Shown.Flash
	return values, ended
}

// ---- the running rule ----

type windRule struct {
	file  *WindWarning // as the configuration file has it, without defaults
	agent *Agent
	qs    *queueState
	info  *pollState    // attributes of the rule's device, to be sent
	pause time.Duration // between attempts to read a station

	mu       sync.Mutex
	cfg      *WindWarning // with the settings from the server; replaced, never changed
	changes  windChanges
	problem  string // why the settings from the server are not in use
	stations []*pollState
	devices  []*windDevice
	start    func(*windDevice) // sets a worker to work; nil until the rule runs
	st       windState
	round    int // of what signs and beacons are told; 0 for nothing yet
	paused   bool
	reported string
	at       time.Time // of the last report
}

// windDevice is a sign or a beacon that the rule commands.
type windDevice struct {
	ps     *pollState
	beacon bool
	wake   chan struct{}
	gone   chan struct{} // closed when the rule has let go of it

	// Guarded by the rule's mu.
	done      int // the round it has confirmed
	fails     int // periods in a row that it did not
	outranked bool
	err       string
	retryAt   time.Time
	leaveBy   time.Time // set when it is no longer the rule's: it is to go dark, or does so by itself by then
	released  bool
}

func (a *Agent) openWindWarnings() error {
	settings := a.cfg.windSettings()
	for i := range a.cfg.windFile {
		file := &a.cfg.windFile[i]
		qs, err := a.queue(file.Token, file.Name)
		if err != nil {
			return err
		}
		w := &windRule{file: file, agent: a, qs: qs, info: &pollState{}, pause: windReadPause}
		if b, err := os.ReadFile(a.cfg.rulePath(file.Token, "wind.json")); err == nil {
			if err := json.Unmarshal(b, &w.st); err != nil {
				a.log.Warn("the wind warning starts anew: what it remembered can't be read", "rule", file.Name, "err", err)
				w.st = windState{}
			}
		}
		set := settings[i]
		w.changes = set.changes
		if set.err != nil {
			w.problem = set.err.Error()
			a.log.Error("the wind warning can't use its settings from the server", "rule", file.Name, "err", set.err)
		}
		w.use(set.cfg)
		a.winds = append(a.winds, w)
	}
	a.describeWinds()
	return nil
}

// save keeps the state. The caller holds the lock. Without the file the rule
// goes on; only a restart would then lose an event.
func (w *windRule) save() error {
	b, _ := json.Marshal(w.st)
	err := saveFile(w.agent.cfg.rulePath(w.file.Token, "wind.json"), b)
	if err != nil {
		w.agent.log.Error("the wind warning can't be saved", "rule", w.file.Name, "err", err)
	}
	return err
}

// due reports whether the next period has come. A clock that was set back
// must not stop the rule.
func (w *windRule) due(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.st.At.IsZero() || now.Before(w.st.At) || now.Sub(w.st.At) >= time.Duration(w.cfg.Every)
}

// read reads stations at the same time. One that takes too long counts as
// missing.
func (w *windRule) read(ctx context.Context, stations []*pollState, every time.Duration) []windReading {
	out := make([]windReading, len(stations))
	answers := make([]chan windReading, len(stations))
	for i, ps := range stations {
		answers[i] = make(chan windReading, 1)
		go func() {
			var r windReading
			for n := range windReads {
				if n > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(w.pause):
					}
				}
				if r.Wind, r.err = ps.src.(*ntcipSource).client.ReadWind(); r.err == nil {
					break
				}
			}
			answers[i] <- r
		}()
	}
	late := time.NewTimer(min(time.Minute, every/2))
	defer late.Stop()
	expired := false
	for i, c := range answers {
		if expired {
			select {
			case out[i] = <-c:
			default:
				out[i].err = errors.New("it took too long")
			}
			continue
		}
		select {
		case out[i] = <-c:
		case <-late.C:
			expired, out[i].err = true, errors.New("it took too long")
		case <-ctx.Done():
			return nil
		}
	}
	return out
}

// evaluate does one period: read, decide, and set signs and beacons to work.
func (w *windRule) evaluate(ctx context.Context) {
	at := w.agent.now()
	w.mu.Lock()
	cfg, stations := w.cfg, w.stations
	w.mu.Unlock()
	readings := w.read(ctx, stations, time.Duration(cfg.Every))
	if readings == nil {
		return // stopping
	}
	w.mu.Lock()
	if cfg != w.cfg { // new settings came: start over
		w.mu.Unlock()
		return
	}
	for _, d := range w.devices {
		if !d.leaveBy.IsZero() {
			continue
		}
		if d.done == w.round || d.outranked {
			d.fails = 0
		} else {
			d.fails++
		}
	}
	before := w.st.Shown
	values, ended := cfg.step(&w.st, at, readings)
	shown := w.st.Shown
	w.save()
	w.next()
	w.mu.Unlock()
	if shown.Flash != before.Flash || (shown.Text == noGust) != (before.Text == noGust) || (shown.Text == "") != (before.Text == "") {
		w.agent.log.Info("wind warning", "rule", w.file.Name, "state", values["wind_state"], "gust", values["gust"], "beacons", shown.Flash)
	}
	lines := [][]byte{line(at, values)}
	if ended != nil {
		w.agent.log.Info("high wind event over", "rule", w.file.Name, "start", ended["event.start"], "maximum", ended["event.max_gust"], "result", ended["event.result"])
		lines = append(lines, line(at, ended))
	}
	if err := w.qs.q.Append(lines...); err != nil {
		w.agent.log.Error("buffering failed", "rule", w.file.Name, "err", err)
	}
	w.report()
}

// next has every sign and beacon told anew. The caller holds the lock.
func (w *windRule) next() {
	w.round++
	for _, d := range w.devices {
		d.retryAt = time.Time{}
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
}

// resume notices the end of a pause.
func (w *windRule) resume() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.agent.now().Before(w.st.PausedUntil); p != w.paused {
		w.paused = p
		if w.round > 0 {
			w.next()
		}
	}
}

// tend tells a sign or beacon what it is to do, if it has not confirmed that
// yet.
func (w *windRule) tend(d *windDevice) {
	now := w.agent.now()
	w.mu.Lock()
	cfg, round, out, giveUp, leaving := w.cfg, w.round, w.st.Shown, d.fails >= w.cfg.BlankAfter, !d.leaveBy.IsZero()
	if now.Before(w.st.PausedUntil) || leaving {
		out = windOutput{}
	}
	if d.released || d.done == round || now.Before(d.retryAt) {
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()

	var err error
	if d.beacon {
		err = w.flash(d, out.Flash, cfg.Minutes)
	} else {
		err = d.ps.src.Write("message", cfg.message(out.Text))
		if err != nil && giveUp && !errors.Is(err, ntcip.ErrOutranked) {
			// It keeps failing: better blank than wrong.
			if berr := d.ps.src.Write("message", cfg.message("")); berr == nil {
				err = fmt.Errorf("blanked, because it keeps failing: %w", err)
			}
		}
		w.agent.Poll(d.ps) // tells the server what it shows now
	}

	w.mu.Lock()
	text := ""
	if err != nil {
		text = err.Error()
	}
	news := text != d.err
	d.err, d.outranked = text, errors.Is(err, ntcip.ErrOutranked)
	if err == nil {
		d.done, d.fails = round, 0
	} else {
		d.retryAt = now.Add(windWriteRetry)
	}
	if leaving && !d.leaveBy.IsZero() && (err == nil || d.outranked || !now.Before(d.leaveBy)) {
		w.devices = slices.DeleteFunc(w.devices, func(x *windDevice) bool { return x == d })
		d.released = true
		close(d.gone)
	}
	w.mu.Unlock()
	if err != nil && news {
		w.agent.log.Warn("not confirmed", "rule", w.file.Name, "device", d.ps.src.Name(), "err", err)
	}
	w.report()
}

// flash switches a beacon, and asks it whether it does as told: one that was
// dark all along is not sent anything.
func (w *windRule) flash(d *windDevice, on bool, minutes int) error {
	c := map[string]any{"on": on, "reason": w.file.Name}
	if on {
		c["minutes"] = minutes
	}
	raw, _ := json.Marshal(c)
	err := d.ps.src.Write(beaconStream, raw)
	ts := w.agent.now()
	values, errs := d.ps.src.Read()
	w.agent.record(d.ps, ts, values, errs)
	if err == nil && len(errs) > 0 {
		err = errors.Join(errs...)
	}
	if err == nil && values["fault"] == true {
		err = errors.New("the beacon does not do what it was told")
	}
	return err
}

// report buffers how signs and beacons are: changes at once, and otherwise
// every minute, so that silence can raise an alarm.
func (w *windRule) report() {
	now := w.agent.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.round == 0 {
		return
	}
	values := w.describe(now)
	b, _ := json.Marshal(values)
	if string(b) == w.reported && now.Sub(w.at) < ruleReport {
		return
	}
	w.reported, w.at = string(b), now
	if err := w.qs.q.Append(line(now, values)); err != nil {
		w.agent.log.Error("buffering failed", "rule", w.file.Name, "err", err)
	}
}

// describe counts the devices that have confirmed what they were last told,
// those that have not, those of them that keep failing, and signs with a
// message that outranks ours. The caller holds the lock.
func (w *windRule) describe(now time.Time) map[string]any {
	n := map[string]any{"paused": now.Before(w.st.PausedUntil)}
	for _, kind := range []string{"sign", "beacon"} {
		confirmed, failed, outranked := 0, 0, 0
		var problems []string
		for _, d := range w.devices {
			if d.beacon != (kind == "beacon") || !d.leaveBy.IsZero() {
				continue
			}
			switch {
			case d.outranked:
				outranked++
			case d.err != "":
				problems = append(problems, d.ps.src.Name()+": "+d.err)
			default:
				confirmed++
			}
			if d.fails >= w.cfg.BlankAfter {
				failed++
			}
		}
		n[kind+"s_confirmed"], n[kind+"s_unconfirmed"], n[kind+"s_failed"], n[kind+"_error"] = confirmed, len(problems), failed, strings.Join(problems, "; ")
		if kind == "sign" {
			n["signs_outranked"] = outranked
		}
	}
	return n
}

func (w *windRule) status(now time.Time) RuleStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := RuleStatus{Name: w.file.Name, WatchOnly: w.cfg.WatchOnly, State: "unknown"}
	if !w.st.At.IsZero() {
		switch {
		case !w.cfg.setUp():
			s.State = "not_set_up"
		case w.st.Faults >= w.cfg.BlankAfter:
			s.State = "blanked"
		case w.st.Faults > 0:
			s.State = "no_data"
		case w.st.Event != nil:
			s.State = "high_wind"
		case w.st.Shown.Text == "":
			s.State = "off"
		default:
			s.State = "clear"
		}
	}
	d := w.describe(now)
	s.SignsShowing, _ = d["signs_confirmed"].(int)
	s.SignError = strings.Join(slices.DeleteFunc([]string{d["sign_error"].(string), d["beacon_error"].(string)}, func(s string) bool { return s == "" }), "; ")
	if now.Before(w.st.PausedUntil) {
		s.PausedUntil = timePtr(w.st.PausedUntil)
	}
	return s
}

// run looks after the rule until ctx ends. Every sign and beacon has a worker,
// so that they change at the same time and none waits for another.
func (w *windRule) run(ctx context.Context, wg *sync.WaitGroup) {
	loop := func(every time.Duration, wake, gone <-chan struct{}, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				fn()
				select {
				case <-ctx.Done():
					return
				case <-gone:
					return
				case <-wake:
				case <-t.C:
				}
			}
		}()
	}
	loop(time.Second, nil, nil, func() {
		w.resume()
		if w.due(w.agent.now()) {
			w.evaluate(ctx)
		}
	})
	loop(5*time.Second, nil, nil, w.report)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.start = func(d *windDevice) { loop(5*time.Second, d.wake, d.gone, func() { w.tend(d) }) }
	for _, d := range w.devices {
		w.start(d)
	}
}

// execute carries out a command. paused takes a number of minutes in which
// signs and beacons are dark while the rule goes on watching, and
// station<n>.enabled takes a station out for maintenance, from the next period
// on. settings changes what the configuration file says.
func (w *windRule) execute(c command) error {
	stream, value, err := writeParams(c)
	if err != nil {
		return err
	}
	if stream == "paused" {
		minutes, err := pauseMinutes(value)
		if err != nil {
			return err
		}
		w.mu.Lock()
		before := w.st.PausedUntil
		w.st.PausedUntil = w.agent.now().Add(minutes)
		if err := w.save(); err != nil {
			w.st.PausedUntil = before
			w.mu.Unlock()
			return err
		}
		w.mu.Unlock()
		w.agent.log.Info("rule paused", "rule", w.file.Name, "for", minutes)
		w.resume()
		w.report()
		return nil
	}
	if stream == "settings" {
		return w.agent.changeWind(w, value)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(stream, "station"), ".enabled"))
	if n < 1 || n > len(w.cfg.Stations) || stream != fmt.Sprintf("station%d.enabled", n) {
		return fmt.Errorf("%q is not writable on a wind warning; settings, paused and station1.enabled are", stream)
	}
	var on bool
	if json.Unmarshal(value, &on) != nil || string(value) == "null" {
		return fmt.Errorf("%s takes true or false", stream)
	}
	m := w.st.Stations[w.cfg.Stations[n-1]]
	before := *m
	if m.Off = !on; on && before.Off {
		m.Same, m.Calm = 0, 0
	}
	if err := w.save(); err != nil {
		*m = before
		return err
	}
	w.agent.log.Info("station switched", "rule", w.file.Name, "station", w.cfg.Stations[n-1], "on", on)
	return w.qs.q.Append(line(w.agent.now(), map[string]any{stream: on}))
}
