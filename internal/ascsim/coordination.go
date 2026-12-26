package ascsim

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	patternFree  = 254
	patternFlash = 255
)

// Who decides on the pattern (unitControlStatus).
const (
	bySystem   = 2
	byStandby  = 3
	byBackup   = 4
	byManual   = 5
	byTimebase = 6
)

// Why there is no coordination (localFreeStatus).
const (
	freeOther         = 1
	notFree           = 2
	freeCommanded     = 3
	freeInput         = 5
	freeByPlan        = 6
	freeBadPlan       = 7
	freeBadCycle      = 8
	freeSplitOverrun  = 9
	freeInvalidOffset = 10
)

// layout is where in the cycle each phase belongs. The standard leaves it
// to the maker where the cycle begins; here it is where the first
// coordinated phase turns green when nobody leaves time unused.
type layout struct {
	cycle, offset, split, sequence int
	start, force                   [maxPhases + 1]float64
	coordinated                    [maxPhases + 1]bool
}

type plan struct {
	wanted  int
	source  int
	since   int // ticks that it has been wanted
	running int // pattern, or 0 without coordination
	freeWhy int
	layout
	pos           float64 // in the local cycle, in seconds
	transitioning bool
	action        int // of the time base, in effect
	actionAt      int // minute of the day it began
	auxiliary     int
	freeMax       int // split whose times are maximums in free operation
}

func (l *plan) coordinated(c *Controller, p int) bool {
	return l.running > 0 && l.layout.coordinated[p]
}

func (l *plan) freeSplit(c *Controller, p int) int {
	if l.freeMax == 0 {
		return 0
	}
	return c.db.split.at(splitRow(l.freeMax, p), splitTime)
}

// local is the controller's clock in its own time zone, as a time that
// calls itself UTC.
func (c *Controller) local() time.Time {
	t := c.now().UTC().Add(time.Duration(c.db.one(standardZone)) * time.Second)
	if c.summer(t) {
		t = t.Add(time.Hour)
	}
	return t
}

// summer tells whether daylight saving time applies at a standard time.
func (c *Controller) summer(t time.Time) bool {
	sunday := func(m time.Month, n int) time.Time { // the nth, or the last for 0
		if n == 0 {
			last := time.Date(t.Year(), m+1, 0, 0, 0, 0, 0, time.UTC)
			return last.AddDate(0, 0, -int(last.Weekday()))
		}
		first := time.Date(t.Year(), m, 1, 0, 0, 0, 0, time.UTC)
		return first.AddDate(0, 0, (7-int(first.Weekday()))%7+7*(n-1))
	}
	switch c.db.one(daylightSaving) {
	case 3: // United States
		return !t.Before(sunday(time.March, 2).Add(2*time.Hour)) && t.Before(sunday(time.November, 1).Add(time.Hour))
	case 4: // Europe, by the clock in Greenwich
		utc := t.Add(-time.Duration(c.db.one(standardZone)) * time.Second)
		return !utc.Before(sunday(time.March, 0).Add(time.Hour)) && utc.Before(sunday(time.October, 0).Add(time.Hour))
	}
	return false
}

// scheduled is the row of the schedule for a day, and its plan, or 0. Of several
// entries that apply, the most specific counts: the one for the fewest
// months, then dates, then days of the week.
func (c *Controller) scheduled(t time.Time) (row, plan int) {
	found := [3]int{99, 99, 99}
	ones := func(v uint32) (n int) {
		for ; v != 0; v &= v - 1 {
			n++
		}
		return
	}
	for i := 1; i <= maxSchedules; i++ {
		month, day, date := uint32(c.db.schedule.at(i, scheduleMonth)), uint32(c.db.schedule.at(i, scheduleDay)), uint32(c.db.schedule.at(i, scheduleDate))
		if month&(1<<uint(t.Month())) == 0 || day&(2<<uint(t.Weekday())) == 0 || date&(1<<uint(t.Day())) == 0 {
			continue
		}
		// Bit 1 of the day mask is Sunday.
		if k := [3]int{ones(month), ones(date), ones(day)}; slices.Compare(k[:], found[:]) < 0 {
			row, plan, found = i, c.db.schedule.at(i, schedulePlan), k
		}
	}
	return row, plan
}

// runTimebase finds the action that the time of day calls for.
func (c *Controller) runTimebase() {
	l, now := &c.plan, c.local()
	minute := now.Hour()*60 + now.Minute()
	l.action, l.actionAt = 0, 0
	latest := -1
	if _, n := c.scheduled(now); n > 0 {
		for e := 1; e <= maxDayEvents; e++ {
			row := eventRow(n, e)
			action, ok := strings.CutPrefix(string(c.db.dayPlan.text(row, eventAction)), actionOID+".")
			at := c.db.dayPlan.at(row, eventHour)*60 + c.db.dayPlan.at(row, eventMinute)
			if k, _ := strconv.Atoi(action); ok && at <= minute && at > latest && k >= 1 && k <= maxActions {
				latest, l.action, l.actionAt = at, k, at
			}
		}
	}
	l.auxiliary, c.control.specialTime = 0, 0
	if l.action > 0 {
		l.auxiliary, c.control.specialTime = c.db.action.at(l.action, actAuxiliary), c.db.action.at(l.action, actSpecial)
	}
}

// choosePlan settles which pattern should run, and on whose word.
func (c *Controller) choosePlan() {
	l, k := &c.plan, &c.control
	if c.ticks%10 == 0 || l.wanted == 0 {
		c.runTimebase()
	}
	wanted := 0
	switch {
	case c.db.one(operationalMode) != 0:
		wanted, l.source = c.db.one(operationalMode), byManual
	case k.pattern != 0:
		wanted, l.source = k.pattern, bySystem
	default:
		if l.action > 0 {
			wanted = c.db.action.at(l.action, actPattern)
		}
		if wanted == 0 {
			wanted = patternFree
		}
		switch l.source = byTimebase; {
		case k.backup:
			l.source = byBackup
		case k.contacted:
			l.source = byStandby
		}
	}
	if l.since++; wanted != l.wanted {
		l.wanted, l.since = wanted, 0
	}
}

// ordering is the order of the phases in each ring, and the groups that
// may run together, in one of the sequences.
func (c *Controller) ordering(sequence int) (order [maxRings][]int, groups [][]int) {
	for r := range order {
		for _, b := range c.db.sequence.text(sequenceRow(sequence, r+1), 3) {
			if p := int(b); p >= 1 && p <= maxPhases && c.db.enabled(p) && c.db.phase.at(p, ring) == r+1 {
				order[r] = append(order[r], p)
			}
		}
	}
	seen := map[int]bool{}
	for r := range order {
		for _, p := range order[r] {
			if seen[p] {
				continue
			}
			group := []int{p}
			seen[p] = true
			for i := 0; i < len(group); i++ {
				for _, b := range c.db.phase.text(group[i], concurrency) {
					if q := int(b); !seen[q] && q >= 1 && q <= maxPhases && c.db.enabled(q) {
						seen[q] = true
						group = append(group, q)
					}
				}
			}
			groups = append(groups, group)
		}
	}
	return order, groups
}

// lay works out a pattern, or why it can't run.
func (c *Controller) lay(n int) (layout, int) {
	var l layout
	if n < 1 || n > maxPatterns {
		return l, freeBadPlan
	}
	l.cycle, l.offset = c.db.pattern.at(n, patCycle), c.db.pattern.at(n, patOffset)
	l.split, l.sequence = c.db.pattern.at(n, patSplit), c.db.pattern.at(n, patSequence)
	switch {
	case l.split < 1 || l.split > maxSplits || l.sequence < 1 || l.sequence > maxSequences:
		return l, freeBadPlan
	case l.cycle == 0:
		return l, freeByPlan
	case l.cycle < 30:
		return l, freeBadCycle
	case l.offset >= l.cycle:
		return l, freeInvalidOffset
	}
	split := func(p int) int { return c.db.split.at(splitRow(l.split, p), splitTime) }
	order, groups := c.ordering(l.sequence)
	home, lengths, sum := -1, make([]int, len(groups)), 0
	for i, g := range groups {
		for r := range order {
			length := 0
			for _, p := range order[r] {
				if slices.Contains(g, p) {
					length += split(p)
				}
			}
			lengths[i] = max(lengths[i], length)
		}
		for _, p := range g {
			if c.db.split.at(splitRow(l.split, p), splitCoord) != 0 {
				l.coordinated[p] = true
				if home >= 0 && home != i {
					return l, freeBadPlan // coordinated on both sides of a barrier
				}
				home = i
			}
			need := float64(c.param(p, minGreen)) + float64(c.clearance(p))/10
			if c.nonActuated(p) {
				need = max(need, float64(c.param(p, walk)+c.param(p, pedClear))+float64(c.clearance(p))/10)
			}
			if c.db.split.at(splitRow(l.split, p), splitMode) != 7 && float64(split(p)) < need {
				return l, freeBadCycle
			}
		}
		sum += lengths[i]
	}
	switch {
	case home < 0:
		return l, freeBadPlan
	case sum > l.cycle:
		return l, freeSplitOverrun
	}
	lengths[home] += l.cycle - sum
	zero := math.Inf(1)
	at := 0
	for i, g := range groups {
		for r := range order {
			// Time to spare goes to the coordinated phase, or else to the
			// last one before the barrier.
			var own []int
			spare, takes := lengths[i], 0
			for _, p := range order[r] {
				if slices.Contains(g, p) {
					own = append(own, p)
					spare -= split(p)
					if !l.coordinated[takes] {
						takes = p
					}
				}
			}
			t := at
			for _, p := range own {
				l.start[p] = float64(t)
				if l.coordinated[p] {
					zero = min(zero, float64(t))
				}
				t += split(p)
				if p == takes {
					t += spare
				}
				l.force[p] = float64(t) - float64(c.clearance(p))/10
			}
		}
		at += lengths[i]
	}
	for p := range l.start {
		l.start[p] = mod(l.start[p]-zero, l.cycle)
		l.force[p] = mod(l.force[p]-zero, l.cycle)
	}
	return l, notFree
}

func mod(x float64, cycle int) float64 {
	x = math.Mod(x, float64(cycle))
	if x < 0 {
		x += float64(cycle)
	}
	return x
}

// untilForce is how long it is until a phase's turn ends, in seconds.
func (c *Controller) untilForce(p int) float64 {
	return mod(c.plan.force[p]-c.plan.pos, c.plan.cycle)
}

// coordinate keeps the local cycle in step with the system's.
func (c *Controller) coordinate() {
	l := &c.plan
	stop := func(why int) {
		if l.running > 0 {
			l.running, l.transitioning = 0, false
			c.arrange(1)
		}
		l.freeWhy = why
	}
	l.freeMax = 0
	switch {
	case c.pre.current > 0 || c.inputs.stopTime:
		stop(freeInput)
	case c.flash != flashNone || c.toFlash || l.wanted == patternFlash:
		stop(freeOther)
	case l.wanted == patternFree:
		stop(freeCommanded)
	case l.running == 0:
		if c.ticks%10 != 0 {
			break
		}
		next, why := c.lay(l.wanted)
		if why != notFree {
			stop(why)
			break
		}
		c.adopt(next)
		// Begin where the phases that are on belong.
		l.pos = 0
		for _, g := range c.rings {
			if g.phase > 0 && g.step == stepGreen {
				l.pos = mod(l.start[g.phase]+min(float64(g.t)/10, mod(l.force[g.phase]-l.start[g.phase], l.cycle)), l.cycle)
				break
			}
		}
		c.renew(false)
	default:
		c.keepStep()
	}
	if l.freeWhy == freeByPlan {
		l.freeMax = l.split
	}
}

func (c *Controller) adopt(next layout) {
	c.plan.layout, c.plan.running, c.plan.freeWhy, c.plan.transitioning = next, c.plan.wanted, notFree, true
	c.arrange(next.sequence)
}

// renew works out anew when the phases that are on have to end.
func (c *Controller) renew(late bool) {
	for r := range c.rings {
		g := &c.rings[r]
		if g.phase > 0 && g.step == stepGreen && (!late || c.plan.layout.coordinated[g.phase] && g.force <= 0) {
			g.force = c.untilForce(g.phase)
		}
	}
}

// systemPosition is the time since the system's reference point.
func (c *Controller) systemPosition() float64 {
	if c.plan.source == bySystem && c.control.syncAt > 0 && c.control.sync != 255 {
		return mod(float64(c.control.sync)+float64(c.ticks-c.control.syncAt)/10, c.plan.cycle)
	}
	reference := c.db.one(patternSync)
	if reference == 65535 {
		reference = c.plan.actionAt
	}
	now := c.local()
	seconds := float64(now.Hour()*3600+now.Minute()*60+now.Second()) + float64(now.Nanosecond())/1e9
	return mod(seconds-float64(reference*60), c.plan.cycle)
}

func (c *Controller) keepStep() {
	l := &c.plan
	rate := 1.0
	behind := mod(c.systemPosition()-float64(l.offset)-l.pos, l.cycle)
	switch {
	case behind < 0.15 || behind > float64(l.cycle)-0.15:
		l.transitioning = false
	default:
		l.transitioning = true
		switch mode := c.db.one(correctionMode); {
		case mode == 2:
			if slices.ContainsFunc(c.rings[:], func(g ringState) bool {
				return g.step == stepGreen && l.layout.coordinated[g.phase] && g.force > 0
			}) {
				rate = 0
			}
		case mode != 4 && behind <= float64(l.cycle)/2:
			rate = 1.25
		default:
			rate = 0.8
		}
	}
	l.pos += rate / 10
	for r := range c.rings {
		c.rings[r].force -= rate / 10
	}
	if l.pos < float64(l.cycle) {
		return
	}
	l.pos -= float64(l.cycle)
	c.cycleZero = true
	next, why := c.lay(l.wanted)
	if why != notFree {
		l.running, l.freeWhy, l.transitioning = 0, why, false
		c.arrange(1)
		return
	}
	if l.wanted != l.running {
		c.adopt(next)
		c.renew(false)
		return
	}
	l.layout = next // its parameters may have changed
	c.renew(true)
}
