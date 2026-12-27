package ntcip

import (
	"errors"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/signalperf"
)

const (
	detectorsActive = detectorGroups + ".2"

	eventGap    = 2 * time.Second // a vehicle may have come and gone unseen in a longer one
	eventAlive  = 5 * time.Minute // well within signalperf.Silence
	eventInfoAt = time.Hour       // the phases and detectors in use are read anew
)

// eventMemory is what ReadSignalEvents saw the last time.
type eventMemory struct {
	at, alive time.Time
	infoAt    time.Time
	detectors int // groups of them
	lights    map[string][]int
	clearing  map[int]int // the phase in red clearance, by ring
	pattern   int64
	flash     int64
	preempts  map[int]bool
}

// ReadSignalEvents tells what changed at an intersection since the last
// call: lights, detectors, calls for a walk signal, plans, preempts and
// flash. A controller doesn't give out such a log over NTCIP, so this
// compares its state from one call to the next. The times are as precise as
// the calls are frequent, by our clock, and what begins and ends between two
// calls is missed. Use a Client of its own, so that nothing else delays it.
func (c *Client) ReadSignalEvents() ([]signalperf.Event, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.signal
	x := &m.events
	if m.info == nil || c.now().Sub(x.infoAt) > eventInfoAt {
		if err := c.signalInfo(c.now()); err != nil {
			x.at = time.Time{}
			return nil, err
		}
		x.infoAt, x.detectors = c.now(), 0
		for _, d := range m.info.Detectors {
			x.detectors = max(x.detectors, (d.Detector+7)/8)
		}
	}
	oids := []string{}
	for g := 1; g <= m.groups; g++ {
		oids = append(oids, at(statusGreens, g), at(statusYellows, g))
	}
	for r := range m.info.Rings {
		oids = append(oids, at(ringStatus, r+1))
	}
	for g := 1; g <= x.detectors; g++ {
		oids = append(oids, at(detectorsActive, g))
	}
	for g := 1; g <= m.groups; g++ {
		oids = append(oids, at(statusWalks, g), at(statusPedClear, g), at(statusPedCalls, g))
	}
	oids = append(oids, coordPatternStatus, unitFlashStatus)
	for n := 1; n <= m.info.Preempts; n++ {
		oids = append(oids, at(preemptState, n))
	}
	before := c.now()
	v, err := c.get(oids...)
	if err != nil {
		x.at = time.Time{}
		return nil, err
	}
	if _, ok := v.num(at(statusGreens, 1)); !ok {
		x.at = time.Time{}
		return nil, errors.New("the device answers but does not say which phases are green (NTCIP 1202)")
	}
	// It answered somewhere in between.
	now := before.Add(c.now().Sub(before) / 2).Truncate(signalperf.Resolution)
	return x.compare(v, m, now), nil
}

func (x *eventMemory) compare(v values, m *signalMemory, now time.Time) []signalperf.Event {
	var out []signalperf.Event
	add := func(code, param int) { out = append(out, signalperf.Event{Time: now, Code: code, Param: param}) }
	first := x.at.IsZero() || now.Sub(x.at) > eventGap || now.Before(x.at)
	x.at = now
	if first {
		add(signalperf.Interrupted, 0)
		x.lights, x.clearing, x.preempts, x.pattern, x.flash = map[string][]int{}, map[int]int{}, map[int]bool{}, -1, 0
	}
	// change compares a list of what is on with that of the last time. What
	// is on at first began nobody knows when, so it is not an event.
	change := func(column string, groups int) (on, off []int) {
		is, was := bits(v, column, groups), x.lights[column]
		x.lights[column] = is
		if first {
			return nil, nil
		}
		for _, n := range is {
			if !slices.Contains(was, n) {
				on = append(on, n)
			}
		}
		for _, n := range was {
			if !slices.Contains(is, n) {
				off = append(off, n)
			}
		}
		return on, off
	}
	ring := func(p int) (number int, status int64) {
		for _, y := range m.info.Phases {
			if y.Phase == p {
				status, _ = v.num(at(ringStatus, y.Ring))
				return y.Ring, status
			}
		}
		return 0, 0
	}

	greenOn, greenOff := change(statusGreens, m.groups)
	yellowOn, yellowOff := change(statusYellows, m.groups)
	for _, p := range greenOff {
		_, s := ring(p)
		for i, code := range []int{signalperf.GapOut, signalperf.MaxOut, signalperf.ForceOff} {
			if s>>(3+i)&1 == 1 {
				add(code, p)
			}
		}
		add(signalperf.GreenEnds, p)
		if !slices.Contains(yellowOn, p) { // it was too short to see, or there is none
			add(signalperf.YellowBegins, p)
			add(signalperf.YellowEnds, p)
		}
	}
	for _, p := range yellowOn {
		add(signalperf.YellowBegins, p)
	}
	const redClearance = 5 // the coded status of a ring, its lowest three bits
	for r := range m.info.Rings {
		s, _ := v.num(at(ringStatus, r+1))
		if p := x.clearing[r+1]; p > 0 && s&7 != redClearance {
			add(signalperf.RedClearEnds, p)
			delete(x.clearing, r+1)
		}
	}
	for _, p := range yellowOff {
		add(signalperf.YellowEnds, p)
		if r, s := ring(p); r > 0 && s&7 == redClearance {
			add(signalperf.RedClearBegins, p)
			x.clearing[r] = p
		}
	}
	for _, p := range greenOn {
		add(signalperf.GreenBegins, p)
	}

	called, _ := change(statusPedCalls, m.groups)
	for _, p := range called {
		add(signalperf.PedCall, p)
	}
	walkOn, walkOff := change(statusWalks, m.groups)
	clearOn, clearOff := change(statusPedClear, m.groups)
	for _, p := range walkOn {
		add(signalperf.WalkBegins, p)
	}
	for _, p := range clearOn {
		add(signalperf.PedClearBegins, p)
	}
	for _, p := range append(walkOff, clearOff...) {
		if !slices.Contains(x.lights[statusWalks], p) && !slices.Contains(x.lights[statusPedClear], p) {
			add(signalperf.DontWalkBegins, p)
		}
	}

	on, off := change(detectorsActive, x.detectors)
	for _, d := range off {
		add(signalperf.DetectorOff, d)
	}
	for _, d := range on {
		add(signalperf.DetectorOn, d)
	}

	for n := 1; n <= m.info.Preempts; n++ {
		s, ok := v.num(at(preemptState, n))
		if active := ok && s != 2; active != x.preempts[n] {
			if x.preempts[n] = active; active {
				add(signalperf.PreemptCallOn, n)
			} else {
				add(signalperf.PreemptCallOff, n)
			}
		}
	}
	alive := first || now.Sub(x.alive) >= eventAlive
	if alive {
		x.alive = now
		add(signalperf.Alive, 0)
	}
	// The plan is said again now and then, for whoever reads only a part.
	if n, ok := v.num(coordPatternStatus); ok && (n != x.pattern || alive) {
		x.pattern = n
		add(signalperf.PatternChange, int(n))
	}
	if n, ok := v.num(unitFlashStatus); ok && (n != x.flash || alive) {
		x.flash = n
		add(signalperf.FlashChange, int(n))
	}
	return out
}
