package ascsim

import "slices"

// The steps of a phase.
const (
	stepRed = iota // not on
	stepGreen
	stepYellow
	stepRedClear
)

// The steps of a pedestrian signal.
const (
	pedDont = iota
	pedWalk
	pedClearing
)

// Why a green ended (bits of ringStatus).
const (
	endedGap   = 1 << 3
	endedMax   = 1 << 4
	endedForce = 1 << 5
)

// ringState is what a ring times. Times are in tenths of a second.
type ringState struct {
	phase int // that is on; 0 for none
	step  int
	t     int // in this step
	next  int // phase the ring is committed to
	place int // of the phase, or the one that comes next, in the order

	min      int // of this green
	idle     int // since the last actuation
	conflict int // green while another phase waits: the maximum timer
	latched  bool
	ped      int
	pedT     int
	ended    int

	// Coordination: how far off the points are where the phase is forced
	// off, or, for a coordinated phase, where it may end. In seconds of the
	// local cycle.
	force     float64
	yellow    int // for this change, if a preempt shortened it; else -1
	redTime   int
	lastGreen int // length of the last green
}

type phaseState struct {
	present bool // a detector calls now
	locked  bool // a call is remembered
	pedCall bool
	failed  bool // a failed detector calls
	count   int  // vehicles since the yellow began
	red     int  // since its last yellow ended
	waiting int  // with a call, unserved
	runMax  int  // dynamic maximum, in tenths; 0 for not in use
	streak  int  // maxed out (+) or gapped out (-) so often in a row
}

func (c *Controller) param(p, column int) int { return c.db.phase.at(p, column) }

func (c *Controller) opt(p, o int) bool { return c.param(p, options)&o != 0 }

func (c *Controller) nonActuated(p int) bool {
	return c.control.unit&(1<<3) != 0 && c.opt(p, optNonActuated1) || c.control.unit&(1<<4) != 0 && c.opt(p, optNonActuated2)
}

// ringOf returns the ring that has the phase on, or nil.
func (c *Controller) ringOf(p int) *ringState {
	r := c.param(p, ring) - 1
	if r >= 0 && r < maxRings && c.rings[r].phase == p {
		return &c.rings[r]
	}
	return nil
}

func (c *Controller) green(p int) bool {
	g := c.ringOf(p)
	return g != nil && g.step == stepGreen
}

// omitted tells whether something keeps a phase from being served.
func (c *Controller) omitted(p int) bool {
	if c.control.onPhase(ctlPhaseOmit, p) && !c.plan.coordinated(c, p) {
		return true
	}
	return c.splitMode(p) == 7 || c.prio.omits(c, p) || c.pre.omits(c, p)
}

func (c *Controller) splitMode(p int) int {
	if c.plan.running > 0 {
		return c.db.split.at(splitRow(c.plan.split, p), splitMode)
	}
	return 0
}

// vehicleCall tells whether vehicles want, or are made to want, a phase.
func (c *Controller) vehicleCall(p int) bool {
	s := &c.phases[p]
	mode := c.splitMode(p)
	return s.present || s.locked || s.failed || c.opt(p, optMinRecall|optMaxRecall) || mode == 3 || mode == 4 || mode == 6 ||
		c.control.onPhase(ctlVehCall, p) || c.control.unit&(1<<2) != 0 || c.nonActuated(p) || c.plan.coordinated(c, p) || c.prio.calls(c, p)
}

func (c *Controller) pedestrianCall(p int) bool {
	if c.param(p, walk) == 0 || c.control.onPhase(ctlPedOmit, p) || c.prio.omitsPed(c, p) || c.pre.omitsPed(c, p) {
		return false
	}
	mode := c.splitMode(p)
	return c.phases[p].pedCall || c.opt(p, optPedRecall) || mode == 5 || mode == 6 || c.control.onPhase(ctlPedCall, p) || c.nonActuated(p) || c.pre.callsPed(c, p)
}

func (c *Controller) demand(p int) bool {
	return c.db.enabled(p) && !c.omitted(p) && (c.vehicleCall(p) || c.pedestrianCall(p))
}

// clearance is the yellow and red after a phase.
func (c *Controller) clearance(p int) int { return c.param(p, yellowChange) + c.param(p, redClear) }

// wants tells whether a phase that is not on should be served, and under
// coordination still can be before its turn in the cycle is over.
func (c *Controller) wants(p int) bool {
	if !c.demand(p) {
		return false
	}
	if c.plan.running == 0 || c.plan.coordinated(c, p) || c.pre.current > 0 {
		return true
	}
	change := 0
	for _, g := range c.rings {
		switch g.step {
		case stepGreen:
			change = max(change, c.clearance(g.phase))
		case stepYellow, stepRedClear:
			change = max(change, c.clearance(g.phase)-g.t)
		}
	}
	return c.untilForce(p)*10-float64(change) >= float64(c.param(p, minGreen)*10)
}

// conflicting tells whether a phase that can't run beside p waits.
func (c *Controller) conflicting(p int) bool {
	for q := 1; q <= maxPhases; q++ {
		if q != p && !c.concurrent(p, q) && c.db.enabled(q) && c.ringOf(q) == nil && c.wants(q) {
			return true
		}
	}
	return false
}

// entrance is where a group begins in a ring's order.
func (c *Controller) entrance(r, group int) int {
	if group >= len(c.groups) {
		return 0
	}
	return max(0, slices.IndexFunc(c.order[r], func(p int) bool { return slices.Contains(c.groups[group], p) }))
}

// onward returns the next phase that a ring should serve before the
// barrier, or 0.
func (c *Controller) onward(r int) int {
	for i := c.rings[r].place + 1; i < len(c.order[r]); i++ {
		p := c.order[r][i]
		if c.groupOf(p) != c.group {
			break
		}
		if c.wants(p) {
			return p
		}
	}
	return 0
}

// fits tells whether a phase may run beside what the other rings have on
// or are committed to.
func (c *Controller) fits(r, p int) bool {
	for i := range c.rings {
		if i == r {
			continue
		}
		if q := c.rings[i].phase; q > 0 && !c.concurrent(p, q) {
			return false
		}
		if q := c.rings[i].next; q > 0 && !c.concurrent(p, q) {
			return false
		}
	}
	return true
}

// beyond tells whether a call waits that takes crossing the barrier.
func (c *Controller) beyond() bool {
	for r := range c.order {
		for i, p := range c.order[r] {
			if c.ringOf(p) != nil || !c.wants(p) {
				continue
			}
			if c.groupOf(p) != c.group || i <= c.rings[r].place {
				return true
			}
		}
	}
	return false
}

// runRings times each ring, and has them go on to what comes next.
func (c *Controller) runRings() {
	for p := range c.phases {
		if c.phases[p].red < 1<<20 {
			c.phases[p].red++
		}
	}
	for r := range c.rings {
		c.timeRing(r)
	}
	if c.pre.steer(c) || c.stopped() {
		return
	}
	c.advanceRings()
	c.beginNext()
}

func (c *Controller) stopped() bool { return c.inputs.stopTime }

// timeRing runs the timers of a ring's phase.
func (c *Controller) timeRing(r int) {
	g := &c.rings[r]
	if g.phase == 0 || c.inputs.stopTime || c.control.onRing(ctlStopTime, r) {
		return
	}
	p := g.phase
	g.t++
	switch g.step {
	case stepGreen:
		g.idle++
		if c.conflicting(p) {
			g.conflict++
		} else {
			g.conflict = 0
		}
		c.timePedestrians(g, r, p)
	case stepYellow:
		time := c.param(p, yellowChange)
		if g.yellow >= 0 {
			time = min(time, g.yellow)
		}
		if g.t >= time {
			g.step, g.t = stepRedClear, 0
			c.phases[p].red = 0
		}
		if g.step == stepRedClear && c.redTime(g, r) == 0 {
			g.phase, g.step = 0, stepRed
		}
	case stepRedClear:
		if g.t >= c.redTime(g, r) {
			g.phase, g.step, g.t = 0, stepRed, 0
		}
	}
}

func (c *Controller) redTime(g *ringState, r int) int {
	time := c.param(g.phase, redClear)
	if g.redTime >= 0 {
		time = min(time, g.redTime)
	}
	if c.control.onRing(ctlOmitRedClear, r) {
		time = 0
	}
	return time
}

func (c *Controller) timePedestrians(g *ringState, r, p int) {
	g.pedT++
	walkTime, clearTime := c.param(p, walk)*10, c.param(p, pedClear)*10
	resting := g.conflict == 0 && c.pre.current == 0
	switch g.ped {
	case pedWalk:
		if g.pedT < walkTime {
			return
		}
		// A coordinated phase that rests in walk leaves it in time to be
		// clear at its yield point.
		if c.plan.running > 0 && c.plan.coordinated(c, p) && c.opt(p, optRestInWalk) && g.force*10 > float64(clearTime) {
			return
		}
		if resting && c.plan.running == 0 && (c.opt(p, optRestInWalk) || c.control.unit&(1<<5) != 0 && c.nonActuated(p)) {
			return
		}
		g.ped, g.pedT = pedClearing, 0
		if clearTime == 0 {
			g.ped = pedDont
		}
	case pedClearing:
		if g.pedT >= clearTime {
			g.ped, g.pedT = pedDont, 0
		}
	case pedDont:
		// Those who come during the green can still go if there is time.
		if c.pedestrianCall(p) && c.phases[p].pedCall && c.pre.current == 0 && (resting || c.control.onRing(ctlPedRecycle, r)) &&
			(c.plan.running == 0 || g.force*10 >= float64(walkTime+clearTime)) {
			g.ped, g.pedT = pedWalk, 0
			c.phases[p].pedCall = false
		}
	}
}

// maximum is how long a phase may stay green while others wait, in tenths;
// 0 for no limit.
func (c *Controller) maximum(p, r int) int {
	if c.control.onRing(ctlMaxInhibit, r) {
		return 0
	}
	m := c.param(p, maximum1)
	if c.control.onRing(ctlMax2, r) {
		m = c.param(p, maximum2)
	}
	if c.plan.running > 0 {
		switch c.db.one(maximumMode) {
		case 2:
			m = c.param(p, maximum1)
		case 3:
			m = c.param(p, maximum2)
		case 4:
			return 0
		}
	} else if s := c.plan.freeSplit(c, p); s > 0 {
		m = s
	}
	if limit := c.param(p, dynamicLimit); limit > 0 && c.phases[p].runMax > 0 {
		return c.phases[p].runMax
	}
	return max(1, m*10+c.prio.adjust(p))
}

// gap is how long a green lasts without an actuation, in tenths.
func (c *Controller) gap(g *ringState, p int) int {
	from, to := c.param(p, passage), c.param(p, minGap)
	reduce, before := c.param(p, timeToReduce)*10, c.param(p, beforeReduction)*10
	if to >= from || reduce == 0 {
		return from
	}
	since := g.conflict - before
	if cars := c.param(p, carsBefore); cars > 0 && since < 0 {
		waiting := 0
		for q := 1; q <= maxPhases; q++ {
			if !c.concurrent(p, q) && c.ringOf(q) == nil {
				waiting += c.phases[q].count
			}
		}
		if waiting >= cars {
			since = 0
		}
	}
	if since <= 0 {
		return from
	}
	return max(to, from-(from-to)*since/reduce)
}

// ready tells whether a ring's phase can end, and why.
func (c *Controller) ready(r int) (bool, int) {
	g := &c.rings[r]
	if g.phase == 0 {
		return true, 0
	}
	p := g.phase
	if g.step != stepGreen || g.t < g.min || g.ped != pedDont || c.control.onRing(ctlStopTime, r) {
		return false, 0
	}
	if c.toFlash {
		return true, endedForce
	}
	if c.control.onPhase(ctlHold, p) {
		return false, 0
	}
	if c.control.onPhase(ctlForceOff, p) || c.control.onRing(ctlRingForceOff, r) {
		return true, endedForce
	}
	if c.plan.running > 0 && c.pre.current == 0 {
		if c.plan.coordinated(c, p) {
			return g.force <= 0, endedForce
		}
		if g.force <= 0 {
			return true, endedForce
		}
	}
	if m := c.maximum(p, r); m > 0 && g.conflict >= m {
		return true, endedMax
	}
	if c.nonActuated(p) {
		return true, endedGap
	}
	mode := c.splitMode(p)
	if c.opt(p, optMaxRecall) || mode == 4 || mode == 6 || c.phases[p].failed {
		return false, 0
	}
	if g.latched || g.idle >= c.gap(g, p) {
		g.latched = c.opt(p, optNoReExtend)
		return true, endedGap
	}
	return false, 0
}

// advanceRings ends the phases that have had their time, when there is
// something to go on to.
func (c *Controller) advanceRings() {
	if slices.ContainsFunc(c.rings[:], func(g ringState) bool { return g.next > 0 && g.phase == 0 }) && !c.idle() {
		// A phase is about to begin; let the rings get there first.
		for r := range c.rings {
			c.alone(r)
		}
		return
	}
	all := true
	for r := range c.rings {
		if len(c.order[r]) == 0 {
			continue
		}
		if c.alone(r) {
			all = false
			continue
		}
		if ok, _ := c.ready(r); !ok || c.rings[r].next > 0 {
			all = false
		} else if n := c.onward(r); n > 0 && c.fits(r, n) {
			all = false
		}
	}
	if !all {
		return
	}
	if c.toFlash {
		for r := range c.rings {
			c.end(r, 0)
		}
		return
	}
	if c.beyond() {
		c.cross()
	}
}

func (c *Controller) idle() bool {
	return !slices.ContainsFunc(c.rings[:], func(g ringState) bool { return g.phase > 0 })
}

// alone has one ring go on within the group, if it can. The answer is
// whether it did.
func (c *Controller) alone(r int) bool {
	g := &c.rings[r]
	if c.toFlash || g.next > 0 {
		return false
	}
	ok, _ := c.ready(r)
	if !ok {
		return false
	}
	if n := c.onward(r); n > 0 && c.fits(r, n) {
		c.end(r, n)
		return true
	}
	if g.phase > 0 && c.control.onRing(ctlRedRest, r) && !c.conflicting(g.phase) && c.plan.running == 0 {
		c.end(r, 0)
		return true
	}
	return false
}

// cross ends every ring's phase and picks what to serve after the barrier.
func (c *Controller) cross() {
	for i := 1; i <= len(c.groups); i++ {
		to := (c.group + i) % len(c.groups)
		next := c.enter(to)
		if !slices.ContainsFunc(next[:], func(p int) bool { return p > 0 }) {
			continue
		}
		for r := range c.rings {
			c.end(r, 0)
		}
		c.group = to
		for r := range c.rings {
			c.rings[r].next = next[r]
			c.rings[r].place = c.entrance(r, to) - 1
			if next[r] > 0 {
				c.rings[r].place = slices.Index(c.order[r], next[r])
			}
		}
		return
	}
}

// enter picks the phases that a group begins with: the first in each ring
// with a call, and beside them those that come along (dual entry).
func (c *Controller) enter(group int) [maxRings]int {
	var next [maxRings]int
	pick := func(use func(p int) bool) {
		for r := range c.order {
			for _, p := range c.order[r] {
				if next[r] > 0 {
					break
				}
				if c.groupOf(p) != group || !use(p) {
					continue
				}
				ok := true
				for _, q := range next {
					ok = ok && (q == 0 || c.concurrent(p, q))
				}
				if ok {
					next[r] = p
				}
			}
		}
	}
	pick(c.wants)
	if next != [maxRings]int{} {
		pick(func(p int) bool { return c.opt(p, optDualEntry) && !c.omitted(p) })
	}
	return next
}

// end takes a ring's phase to yellow, and commits the ring to the next.
func (c *Controller) end(r, next int) {
	g := &c.rings[r]
	if g.phase > 0 && g.step == stepGreen {
		_, why := c.ready(r)
		c.change(r, why)
	}
	g.next = next
	if next > 0 {
		g.place = slices.Index(c.order[r], next)
	}
}

// change begins the yellow of a ring's phase.
func (c *Controller) change(r, why int) {
	g := &c.rings[r]
	p := g.phase
	g.lastGreen, g.ended = g.t, why
	g.step, g.t, g.ped, g.yellow, g.redTime = stepYellow, 0, pedDont, -1, -1
	s := &c.phases[p]
	s.count = 0
	if s.present && !c.opt(p, optNonLock) {
		s.locked = true
	}
	c.control.phase[(p-1)/8][ctlForceOff] &^= bit((p-1)%8 + 1)
	c.adaptMaximum(p, why)
}

// adaptMaximum moves the running maximum (phaseDynamicMaxLimit).
func (c *Controller) adaptMaximum(p, why int) {
	limit, step, s := c.param(p, dynamicLimit)*10, c.param(p, dynamicStep), &c.phases[p]
	if limit == 0 {
		s.runMax = 0
		return
	}
	normal := c.param(p, maximum1) * 10
	if s.runMax == 0 {
		s.runMax = normal
	}
	switch why {
	case endedMax:
		s.streak = max(s.streak, 0) + 1
	case endedGap:
		s.streak = min(s.streak, 0) - 1
	}
	if s.streak >= 2 && s.runMax+step <= max(normal, limit) {
		s.runMax += step
	}
	if s.streak <= -2 && s.runMax-step >= min(normal, limit) {
		s.runMax -= step
	}
}

// beginNext starts the phases that rings are committed to, once the way is
// clear.
func (c *Controller) beginNext() {
	for r := range c.rings {
		g := &c.rings[r]
		n := g.next
		if n == 0 || g.phase > 0 || !c.overlapsClear(n) {
			continue
		}
		clear := c.phases[n].red >= max(c.db.one(unitRedRevert), c.param(n, redRevert))
		for i, o := range c.rings {
			if i != r && o.phase > 0 && !c.concurrent(n, o.phase) {
				clear = false
			}
		}
		if clear {
			c.begin(g, r, n)
		}
	}
}

// begin starts a green.
func (c *Controller) begin(g *ringState, r, p int) {
	s := &c.phases[p]
	last := g.lastGreen
	*g = ringState{phase: p, step: stepGreen, place: slices.Index(c.order[r], p), yellow: -1, redTime: -1, lastGreen: last}
	g.min = max(c.param(p, minGreen), min(c.param(p, addedInitial)*s.count/10, c.param(p, maxInitial))) * 10
	if c.plan.running > 0 {
		g.force = c.untilForce(p)
		if c.db.one(forceMode) == 2 && !c.plan.coordinated(c, p) {
			own := c.db.split.at(splitRow(c.plan.split, p), splitTime)
			g.force = min(g.force, float64(own)-float64(c.clearance(p))/10)
		}
	}
	if c.pedestrianCall(p) {
		need := float64(c.param(p, walk) + c.param(p, pedClear))
		if c.plan.running == 0 || c.pre.current > 0 || g.force >= need || c.nonActuated(p) {
			g.ped = pedWalk
			s.pedCall = false
		}
	}
	s.locked, s.waiting = false, 0
}

// ringStatus is the object of that name in version 2.
func (c *Controller) ringStatus(r int) int {
	g := &c.rings[r]
	switch {
	case len(c.order[r]) == 0 || g.phase == 0:
		return g.ended | 6 // red rest
	case g.step == stepYellow:
		return g.ended | 4
	case g.step == stepRedClear:
		return g.ended | 5
	case g.t < g.min:
		return 0
	case !c.conflicting(g.phase):
		return 3
	}
	if ok, why := c.ready(r); ok && why != endedGap {
		return 2
	}
	return 1
}

// overlapState is a signal that goes with several phases.
type overlapState struct {
	color int // stepRed, stepGreen, stepYellow or, after a trailing green, stepRedClear
	trail int // tenths left of a trailing step
}

func (c *Controller) overlapsClear(p int) bool {
	for n := 1; n <= maxOverlaps; n++ {
		if c.overlaps[n].trail == 0 {
			continue
		}
		clear := false
		for _, q := range c.db.overlap.text(n, ovIncluded) {
			clear = clear || int(q) == p || c.concurrent(p, int(q))
		}
		if !clear {
			return false
		}
	}
	return true
}

// overlapColor is what the phases ask of an overlap.
func (c *Controller) overlapColor(n int) int {
	included, modifiers := c.db.overlap.text(n, ovIncluded), c.db.overlap.text(n, ovModifier)
	var green, yellow, between, next, modGreen, modYellow bool
	for r := range c.rings {
		g := &c.rings[r]
		in := func(set []byte, p int) bool { return p > 0 && slices.Contains(set, byte(p)) }
		if in(included, g.phase) {
			green = green || g.step == stepGreen
			yellow = yellow || g.step == stepYellow
			between = between || g.step == stepYellow || g.step == stepRedClear
		}
		next = next || in(included, g.next)
		if in(modifiers, g.phase) {
			modGreen = modGreen || g.step == stepGreen
			modYellow = modYellow || g.step == stepYellow
		}
	}
	if c.pre.forbidsOverlap(c, n) {
		return stepRed
	}
	switch {
	case (green || between && next) && !modGreen:
		return stepGreen
	case yellow && !modYellow && !next:
		return stepYellow
	}
	return stepRed
}

func (c *Controller) runOverlaps() {
	for n := 1; n <= maxOverlaps; n++ {
		o, want := &c.overlaps[n], c.overlapColor(n)
		if o.trail > 0 {
			o.trail--
			if want == stepGreen {
				o.color, o.trail = stepGreen, 0
			} else if o.trail == 0 {
				switch o.color {
				case stepGreen:
					o.color, o.trail = stepYellow, c.db.overlap.at(n, ovTrailYellow)
				case stepYellow:
					o.color, o.trail = stepRedClear, c.db.overlap.at(n, ovTrailRed)
				}
				if o.trail == 0 {
					o.color = stepRed
				}
			}
			continue
		}
		if o.color == stepGreen && want != stepGreen && c.db.overlap.at(n, ovTrailGreen) > 0 && c.pre.current == 0 {
			o.trail = c.db.overlap.at(n, ovTrailGreen) * 10
			continue
		}
		if o.color == stepGreen && want == stepRed {
			// Its phases gave no yellow, as when a modifier comes on.
			o.color, o.trail = stepYellow, max(c.db.overlap.at(n, ovTrailYellow), 35)
			continue
		}
		o.color = want
	}
}

// watchCalls times how long calls wait, for the cycling diagnostics.
func (c *Controller) watchCalls() {
	for p := 1; p <= maxPhases; p++ {
		if c.flash == flashNone && c.pre.current == 0 && c.ringOf(p) == nil && c.demand(p) {
			c.phases[p].waiting++
		} else {
			c.phases[p].waiting = 0
		}
	}
}

// overdue tells whether a call has waited two cycles.
func (c *Controller) overdue() bool {
	limit := 2400
	if c.plan.running > 0 {
		limit = 20 * c.plan.cycle
	}
	return slices.ContainsFunc(c.phases[:], func(s phaseState) bool { return s.waiting > limit })
}
