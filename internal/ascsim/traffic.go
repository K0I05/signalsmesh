package ascsim

import (
	"math"
	"slices"
)

// Faults that can be given to a detector.
const (
	faultNone = iota
	faultStuck
	faultSilent
	faultChatter
	faultOpenLoop
	numFaults
)

// loop is a detector: what the road does to it, and what the controller
// makes of it.
type loop struct {
	on    bool // a vehicle, or a finger on the button
	pulse int  // ticks left of a passing vehicle
	fault int

	active  bool // as reported
	since   int  // ticks in this state
	extend  int  // ticks left that the actuation is stretched
	minute  int  // actuations in the running minute
	alarms  int  // vehicleDetectorAlarms
	reports int  // vehicleDetectorReportedAlarms
}

func (l *loop) failed() bool { return l.alarms != 0 || l.reports != 0 }

// approach is the road, or the lane, that a phase serves.
type approach struct {
	phase     int
	rate      float64 // vehicles per hour
	people    float64 // on foot, per hour
	queue     int
	coming    []int // ticks until each reaches the stop line
	discharge int   // ticks until the next leaves
	waiting   int   // on foot
	passed    int
}

const maxQueue = 30

func approaches() []*approach {
	var out []*approach
	for p, a := range []approach{{rate: 110}, {rate: 620, people: 25}, {rate: 80}, {rate: 260, people: 20},
		{rate: 130}, {rate: 540, people: 25}, {rate: 90}, {rate: 300, people: 20}} {
		a.phase = p + 1
		out = append(out, &a)
	}
	return out
}

// rush is how busy a time of day is.
func rush(hour float64) float64 {
	bump := func(at, wide float64) float64 { return math.Exp(-(hour - at) * (hour - at) / (2 * wide * wide)) }
	return 0.12 + 0.5*bump(13, 3.5) + 0.75*bump(8, 1) + 0.85*bump(17, 1.4)
}

// drive moves the traffic by a tenth of a second.
func (c *Controller) drive() {
	busy := 0.0
	if c.cfg.Traffic > 0 {
		now := c.local()
		busy = rush(float64(now.Hour())+float64(now.Minute())/60) * float64(c.cfg.Traffic) / 100
	}
	for _, a := range c.traffic {
		stop, upstream := &c.loops[a.phase], (*loop)(nil)
		if a.phase%2 == 0 {
			upstream = &c.loops[a.phase+8]
			if upstream.pulse > 0 {
				upstream.pulse--
			}
			upstream.on = upstream.pulse > 0
		}
		if c.rand.Float64() < a.rate*busy/36000 {
			a.coming = append(a.coming, 40)
			if upstream != nil {
				upstream.pulse, upstream.on = 4, true
			}
		}
		if len(a.coming) > 0 {
			for i := range a.coming {
				a.coming[i]--
			}
			if a.coming[0] <= 0 {
				a.coming = a.coming[1:]
				a.queue = min(a.queue+1, maxQueue)
			}
		}
		if stop.pulse > 0 {
			stop.pulse--
		}
		going := c.green(a.phase)
		if g := c.ringOf(a.phase); g != nil && g.step == stepYellow && g.t < 20 {
			going = true
		}
		switch {
		case c.flash != flashNone || c.powerOff: // one at a time
			if a.discharge--; a.queue > 0 && a.discharge <= 0 {
				a.queue, a.discharge = a.queue-1, 60
			}
		case !going:
			a.discharge = 15 // to get moving
		default:
			if a.discharge > 0 {
				a.discharge--
			}
			if a.queue > 0 && a.discharge == 0 {
				a.queue, a.discharge, stop.pulse = a.queue-1, 20, 4
				a.passed++
			}
		}
		// A queue sits on the loop, but for the gaps as it moves off.
		stop.on = stop.pulse > 0 || a.queue > 0 && (!going || a.discharge > 5)

		if a.phase%2 == 0 && c.param(a.phase, walk) > 0 {
			button := &c.buttons[a.phase/2]
			if button.pulse > 0 {
				button.pulse--
			}
			if c.rand.Float64() < a.people*busy/36000 {
				a.waiting++
				button.pulse = 5
			}
			button.on = button.pulse > 0
			if g := c.ringOf(a.phase); g != nil && g.step == stepGreen && g.ped == pedWalk {
				a.waiting = 0
			}
		}
	}
}

// watchLoop turns the road's side of a detector into what is reported,
// with the diagnostics in minutes and counts per minute (0 for off).
// It tells whether an actuation begins.
func (c *Controller) watchLoop(l *loop, quiet, presence, erratic int) bool {
	on := l.on
	l.reports = 0
	switch l.fault {
	case faultStuck:
		on = true
	case faultSilent:
		on = false
	case faultChatter:
		on = c.ticks%4 < 2
	case faultOpenLoop:
		on, l.reports = true, 1<<2 // such a loop fails to "occupied"
	}
	begins := on && !l.active
	if l.since++; on != l.active {
		l.active, l.since = on, 0
	}
	if begins {
		l.minute++
		l.alarms &^= 1 << 0
	}
	if !on {
		l.alarms &^= 1 << 1
	}
	if quiet > 0 && !on && l.since >= quiet*600 {
		l.alarms |= 1 << 0
	}
	if presence > 0 && on && l.since >= presence*600 {
		l.alarms |= 1 << 1
	}
	if erratic > 0 && l.minute > erratic {
		l.alarms |= 1 << 2
	}
	if c.ticks%600 == 0 {
		if l.minute <= erratic {
			l.alarms &^= 1 << 2
		}
		l.minute = 0
	}
	if quiet == 0 {
		l.alarms &^= 1 << 0
	}
	if presence == 0 {
		l.alarms &^= 1 << 1
	}
	if erratic == 0 {
		l.alarms &^= 1 << 2
	}
	return begins
}

// volumes is the count of the detectors over fixed periods.
type volumes struct {
	sequence, t       int
	counts, occupied  [maxDetectors + 1]int
	volume, occupancy [maxDetectors + 1]int
}

// detect has the detectors call and extend their phases.
func (c *Controller) detect() {
	for p := range c.phases {
		c.phases[p].present, c.phases[p].failed = false, false
	}
	var actuations [maxPhases + 1]int
	for n := 1; n <= maxDetectors; n++ {
		at := func(column int) int { return c.db.detector.at(n, column) }
		l, o := &c.loops[n], at(detOptions)
		begins := c.watchLoop(l, at(detNoActivity), at(detMaxPresence), at(detErratic))
		if begins && o&detVolume != 0 {
			c.volume.counts[n]++
		}
		if l.active && o&detOccupancy != 0 {
			c.volume.occupied[n]++
		}
		p := at(detCallPhase)
		if p < 1 || p > maxPhases || !c.db.enabled(p) || c.flash != flashNone {
			continue
		}
		if s := at(detSwitch); s >= 1 && s <= maxPhases && !c.green(p) && c.green(s) {
			p = s
		}
		s, g := &c.phases[p], c.ringOf(p)
		green := g != nil && g.step == stepGreen
		if l.failed() {
			switch t := at(detFailTime); {
			case t == 0:
			case t == 255:
				s.failed = true
			default:
				if !green {
					s.present = true
				} else if g.t < t*10 {
					g.idle = 0
				}
			}
			continue
		}
		on := l.active
		if green {
			if l.active {
				l.extend = at(detExtend)
			} else if l.extend > 0 {
				l.extend--
				on = true
			}
		} else {
			l.extend = 0
			on = on && l.since >= at(detDelay)
		}
		if begins && o&detAddedInitial != 0 && !green {
			actuations[p]++
			if !c.opt(p, optLargestCount) {
				s.count++
			}
		}
		if !on {
			continue
		}
		if green && (o&detPassage != 0 || o&detQueue != 0 && g.t < at(detQueueLimit)*10) {
			g.idle = 0
		}
		if !green && o&detCall != 0 {
			s.present = true
			yellow := g != nil && g.step == stepYellow
			if !c.opt(p, optNonLock) || o&detYellowLock != 0 || o&detRedLock != 0 && !yellow {
				s.locked = true
			}
		}
	}
	for p, n := range actuations {
		if n > 0 && c.opt(max(p, 1), optLargestCount) {
			c.phases[p].count++
		}
	}
	for n := 1; n <= maxPedDetectors; n++ {
		l := &c.buttons[n]
		begins := c.watchLoop(l, c.db.pedDetector.at(n, 3), c.db.pedDetector.at(n, 4), c.db.pedDetector.at(n, 5))
		p := c.db.pedDetector.at(n, 2)
		if p < 1 || p > maxPhases || !c.db.enabled(p) || c.flash != flashNone {
			continue
		}
		g := c.ringOf(p)
		if (begins || l.failed()) && !(g != nil && g.step == stepGreen && g.ped == pedWalk) {
			c.phases[p].pedCall = true
		}
	}
	c.report()
}

// report closes the counts when their period is over.
func (c *Controller) report() {
	v := &c.volume
	period := c.db.one(volumePeriod) * 10
	if v.t++; period == 0 || v.t < period {
		return
	}
	for n := 1; n <= maxDetectors; n++ {
		v.volume[n] = min(v.counts[n], 255)
		v.occupancy[n] = min(200, (v.occupied[n]*200+v.t/2)/v.t)
		l := &c.loops[n]
		if o := c.db.detector.at(n, detOptions); o&(detVolume|detOccupancy) != 0 {
			for _, f := range []struct {
				is   bool
				code int
			}{{l.alarms&2 != 0, 210}, {l.alarms&1 != 0, 211}, {l.reports&4 != 0, 212}, {l.alarms&4 != 0, 217}} {
				if f.is {
					v.occupancy[n] = f.code
				}
			}
		}
	}
	v.counts, v.occupied, v.t = [maxDetectors + 1]int{}, [maxDetectors + 1]int{}, 0
	v.sequence = (v.sequence + 1) % 256
}

// counting is how many rows the volume and occupancy table has: a row for
// every detector up to the last that counts.
func (c *Controller) counting() int {
	for n := maxDetectors; n > 0; n-- {
		if c.db.detector.at(n, detOptions)&(detVolume|detOccupancy) != 0 {
			return n
		}
	}
	return 0
}

func (c *Controller) anyFailed() bool {
	return slices.ContainsFunc(c.loops[1:], func(l loop) bool { return l.failed() }) ||
		slices.ContainsFunc(c.buttons[1:], func(l loop) bool { return l.failed() })
}
