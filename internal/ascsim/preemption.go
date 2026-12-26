package ascsim

import "slices"

// The states of preemptState.
const (
	preIdle    = 2
	preWaiting = 3
	preEntry   = 4
	preTrack   = 5
	preDwell   = 6
	preLinked  = 7
	preExit    = 8
	preTooLong = 9
	preCycling = 10 // dwell, with phases that take turns
	noPreempt  = 0
)

type preemptCall struct {
	since   int  // ticks that the input has been on
	locked  bool // remembered though the input went off
	invalid bool // on for longer than the maximum presence
	linked  bool // called by another preempt
}

type preemptor struct {
	calls   [maxPreempts + 1]preemptCall
	current int
	stage   int
	t       int // in the stage, once its phases are green
	total   int // since it began
	served  bool
}

// preemptInput tells whether a preempt is asked for, by its input or by a
// system.
func (c *Controller) preemptInput(n int) bool {
	return c.inputs.preempt[n] || c.control.preempt[n] != 0
}

// watchPreempts times the calls and picks the preempt to run.
func (c *Controller) watchPreempts() {
	x := &c.pre
	best := noPreempt
	for n := 1; n <= maxPreempts; n++ {
		k := &x.calls[n]
		at := func(column int) int { return c.db.preempt.at(n, column) }
		if c.preemptInput(n) {
			k.since++
			if !k.invalid && k.since == 1 && at(preControl)&1 == 0 {
				k.locked = true
			}
			if limit := at(preMaxPresence) * 10; limit > 0 && k.since > limit {
				k.invalid, k.locked = true, false
			}
		} else {
			k.invalid = false
			if k.locked && x.current != n {
				k.since++ // the delay goes on
			} else {
				k.since = 0
			}
		}
		if n == x.current || k.invalid || !k.linked && (k.since == 0 || k.since <= at(preDelay)*10) {
			continue
		}
		inFlash := c.flash == flashAutomatic || c.toFlash
		if c.flash != flashNone && c.flash != flashAutomatic || inFlash && at(preControl)&2 != 0 {
			continue
		}
		if best == noPreempt {
			best = n
		}
	}
	if best != noPreempt && (x.current == noPreempt || c.overrides(best, x.current)) {
		x.current, x.stage, x.t, x.total, x.served = best, preEntry, 0, 0, false
		x.calls[best].locked = false
		if c.db.preempt.at(best, preTrackGreen) == 0 || len(c.db.preempt.text(best, preTrackPhase)) == 0 {
			x.stage = preDwell
		} else {
			x.stage = preTrack
		}
		for r := range c.rings {
			g := &c.rings[r]
			g.next = 0
			if g.step == stepYellow || g.step == stepRedClear {
				g.yellow, g.redTime = c.db.preempt.at(best, preEnterYellow), c.db.preempt.at(best, preEnterRed)
			}
		}
	}
	if x.current == noPreempt || c.inputs.stopTime || c.flash != flashNone {
		return
	}
	x.total++
	if x.stage != preDwell && x.stage != preCycling || !x.served {
		return
	}
	at := func(column int) int { return c.db.preempt.at(x.current, column) }
	x.t++
	if x.t < at(preDwellGreen)*10 {
		return
	}
	on := c.preemptInput(x.current) && !x.calls[x.current].invalid || x.calls[x.current].linked
	if link := at(preLink); link > 0 && link < x.current {
		x.calls[link].linked = on
	}
	if !on && x.total >= at(preMinDuration)*10 {
		x.stage, x.t, x.served = preExit, 0, false
		for r := range c.rings {
			c.rings[r].next = 0
		}
		return
	}
	if x.stage == preDwell && len(c.db.preempt.text(x.current, preCyclePhase)) > 0 {
		x.stage = preCycling
		c.settle()
	}
}

// overrides tells whether preempt n interrupts another. Lower numbers win,
// unless each one from n on is set not to override the next.
func (c *Controller) overrides(n, other int) bool {
	if n >= other {
		return false
	}
	for i := n; i < other; i++ {
		if c.db.preempt.at(i, preControl)&4 == 0 {
			return true
		}
	}
	return false
}

// target is what should be green in this stage.
func (x *preemptor) target(c *Controller) []int {
	column := preDwellPhase
	switch x.stage {
	case preTrack:
		column = preTrackPhase
	case preExit:
		column = preExitPhase
	}
	var out []int
	for _, b := range c.db.preempt.text(x.current, column) {
		p := int(b)
		if p >= 1 && p <= maxPhases && c.db.enabled(p) && !slices.ContainsFunc(out, func(q int) bool { return !c.concurrent(p, q) }) {
			out = append(out, p)
		}
	}
	return out
}

// steer runs the rings for a preempt; false leaves them to run as usual.
func (x *preemptor) steer(c *Controller) bool {
	if x.current == noPreempt || x.stage == preCycling {
		return false
	}
	if c.inputs.stopTime {
		return true
	}
	at := func(column int) int { return c.db.preempt.at(x.current, column) }
	want, ready := x.target(c), true
	for r := range c.rings {
		g := &c.rings[r]
		next := 0
		for _, p := range want {
			if c.param(p, ring) == r+1 {
				next = p
			}
		}
		if g.phase == next {
			ready = ready && (next == 0 || g.step == stepGreen)
			if g.step == stepGreen {
				g.next = 0
				continue
			}
		} else {
			ready = false
		}
		g.next = next
		if g.phase == 0 || g.step != stepGreen {
			continue
		}
		p := g.phase
		yellowTime, redTime := at(preEnterYellow), at(preEnterRed)
		if x.calls[x.current].since > 0 && c.trackPhase(p) && x.stage == preDwell {
			yellowTime, redTime = at(preTrackYellow), at(preTrackRed)
		}
		switch {
		case g.ped == pedWalk && g.pedT >= min(c.param(p, walk), at(preMinWalk))*10:
			g.ped, g.pedT = pedClearing, 0
		case g.ped == pedClearing && g.pedT >= min(c.param(p, pedClear), at(prePedClear))*10:
			g.ped, g.pedT = pedDont, 0
		}
		if g.ped == pedDont && g.t >= min(c.param(p, minGreen), at(preMinGreen))*10 {
			c.change(r, endedForce)
			g.yellow, g.redTime = yellowTime, redTime
		}
	}
	c.beginNext()
	if !ready {
		return true
	}
	switch x.stage {
	case preTrack:
		if x.t++; x.t > at(preTrackGreen)*10 {
			x.stage, x.t = preDwell, 0
		}
	case preDwell:
		x.served = true
	case preExit:
		x.calls[x.current].linked = false
		if link := at(preLink); link > 0 && link < x.current {
			x.calls[link].linked = false
		}
		x.current = noPreempt
		c.settle()
	}
	return true
}

func (c *Controller) trackPhase(p int) bool {
	return slices.Contains(c.db.preempt.text(c.pre.current, preTrackPhase), byte(p))
}

func (x *preemptor) lists(c *Controller, p int, columns ...int) bool {
	return slices.ContainsFunc(columns, func(column int) bool {
		return slices.Contains(c.db.preempt.text(x.current, column), byte(p))
	})
}

func (x *preemptor) omits(c *Controller, p int) bool {
	return x.current > 0 && x.stage == preCycling && !x.lists(c, p, preDwellPhase, preCyclePhase)
}

func (x *preemptor) omitsPed(c *Controller, p int) bool {
	switch {
	case x.current == noPreempt || x.stage == preExit:
		return false
	case x.stage == preDwell:
		return !x.lists(c, p, preDwellPed)
	case x.stage == preCycling:
		return !x.lists(c, p, preDwellPed, preCyclePed)
	}
	return true
}

func (x *preemptor) callsPed(c *Controller, p int) bool {
	return x.current > 0 && x.stage == preDwell && x.lists(c, p, preDwellPed)
}

// forbidsOverlap applies the lists of overlaps, which version 2 added.
func (x *preemptor) forbidsOverlap(c *Controller, n int) bool {
	if x.current == noPreempt || c.cfg.Version == 1 {
		return false
	}
	switch x.stage {
	case preTrack:
		return !x.lists(c, n, preTrackOverlap)
	case preDwell:
		return !x.lists(c, n, preDwellOverlap)
	case preCycling:
		return !x.lists(c, n, preDwellOverlap, preCycleOverlap)
	}
	return false
}

// state is preemptState.
func (x *preemptor) state(c *Controller, n int) int {
	k := &x.calls[n]
	switch {
	case n == x.current:
		link := c.db.preempt.at(n, preLink)
		switch {
		case (x.stage == preTrack || x.stage == preDwell) && !x.served && x.t == 0:
			return preEntry
		case x.stage == preCycling:
			return preDwell
		case x.stage == preDwell && link > 0 && link < n && x.calls[link].linked:
			return preLinked
		}
		return x.stage
	case k.invalid:
		return preTooLong
	case x.current > 0 && c.db.preempt.at(n, preLink) == x.current && x.calls[x.current].linked:
		return preLinked
	case c.preemptInput(n) || k.locked || k.linked:
		return preWaiting
	}
	return preIdle
}
