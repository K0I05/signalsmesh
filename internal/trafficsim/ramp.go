package trafficsim

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// Ramp is a simulated ramp meter control unit that follows version 1 or 2
// of NTCIP 1207: signals that let vehicles from an entrance ramp onto the
// road one by one, with detectors on the main road and in the queue. Which
// source commands a lane, and the intervals its signal goes through, follow
// annex A of the standard. Lanes work apart from each other: dependency
// groups and the schedule can be set, but do nothing.
type Ramp struct {
	device
	road   []*lane // the main road
	meters []*meter
	at     time.Time // until when all is worked out

	counting time.Time // start of the calculation interval
	now      calculation
	periods  []calculation // the last ones, for the averages
	mainline []int         // status put on the lead detector of a lane by hand

	commMode, commStatus *column // named otherwise in each version
	levelBase            int     // number of the level that metering stops at
}

// calculation is what the main road's detectors saw in one interval.
type calculation struct {
	length   time.Duration
	vehicles []int // by lane
	occupied []time.Duration
	speeds   float64
}

// The lengths of the two queue detectors' queues, in vehicles.
var queueLimits = [][2]int{{8, 4}, {15, 10}}

const (
	mainlineLanes = 3
	rampLanes     = 4 // at most
	queueCount    = 2 // detectors of a queue in each
	plans         = 2
	planLevels    = 6
	rampTick      = 100 * time.Millisecond
)

// Actions, as in the objects.
const (
	actDark = iota + 1
	actRestInGreen
	actFixedRate
	actResponsive
	actEmergency
	actSkip       // for commands
	actNoComm     // for the state of communications
	actHoldMeter  = 6
	actHoldNormal = 7
)

// Command sources.
const (
	byManual = iota + 1
	byComm
	byInterconnect
	byTimebase
	byDefault
)

// Intervals of a signal.
const (
	inInitial = iota + 1
	inDark
	inPreGreen
	inStartAlert
	inStartWarning
	inStartGreen
	inStartYellow
	inStartRed
	inRed
	inGreen
	inYellow
	inShutGreen
	inShutYellow
	inShutRed
	inShutWarning
	inPostGreen
)

var (
	actionNames   = []string{"", "dark", "rest in green", "fixed rate", "traffic responsive", "emergency green", "skip"}
	statusActions = []string{"", "dark", "rest in green", "fixed rate", "traffic responsive", "emergency green", "hold meter", "hold non-meter", "hold rest in green"}
	sourceNames   = []string{"", "manual", "communications", "interconnect", "time base", "default"}
	intervalNames = []string{"", "initialization", "pre-metering non-green", "pre-metering green", "startup alert", "startup warning", "startup green",
		"startup yellow", "startup red", "red", "green", "yellow", "shutdown green", "shutdown yellow", "shutdown red", "shutdown warning", "post-metering green"}
	// priorities are the orders that rmcCmdSourcePriorityOrder can give.
	priorities = [][]int{nil,
		{byManual, byComm, byInterconnect, byTimebase, byDefault},
		{byManual, byInterconnect, byComm, byTimebase, byDefault},
		{byManual, byTimebase, byComm, byInterconnect, byDefault},
		{byManual, byTimebase, byInterconnect, byComm, byDefault},
		{byManual, byComm, byTimebase, byInterconnect, byDefault},
		{byManual, byInterconnect, byTimebase, byComm, byDefault}}
)

type command struct{ action, plan, rate, vehicles int }

type meter struct {
	demand  *lane
	queue   int
	arrived time.Time // the last one at the detector

	interval int
	since    time.Time
	lit      time.Duration // how long the red under way takes at least
	released int           // in this green
	metering time.Time     // since when it meters, or does not
	stopping time.Time     // since when it is being shut down

	source, implSource int
	want, impl         command
	action             int // implemented, which may be a hold

	lastSet time.Time // of the communications action
	comm    int       // its state

	flags   [queueCount]bool
	steps   [queueCount]int // of queue adjustment made
	stepped [queueCount]time.Time
	base    int
	rate    int
	passed  int // in this calculation interval, like the cycles
	cycles  int
	last    struct{ passed, cycles int }
	sensor  int // status put on the demand detector by hand
}

// NewRamp makes a ramp meter.
func NewRamp(cfg Config) (*Ramp, error) {
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Version != 1 && cfg.Version != 2 {
		return nil, errors.New("NTCIP 1207 has versions 1 and 2")
	}
	if cfg.Lanes == 0 {
		cfg.Lanes = 2
	}
	if cfg.Lanes < 1 || cfg.Lanes > rampLanes {
		return nil, fmt.Errorf("a ramp meter has 1 to %d lanes", rampLanes)
	}
	r := &Ramp{mainline: make([]int, mainlineLanes)}
	r.setUp(cfg, "ramp", fmt.Sprintf("Simulated ramp meter, NTCIP 1207 version %d", cfg.Version))
	r.load(devices+".2", "ramp1.txt")
	r.commMode, r.commStatus = r.col("rmcCommActionStatus"), r.col("rmcCommAction")
	if cfg.Version == 2 {
		r.load(devices+".2", "ramp2.txt")
		r.commMode, r.commStatus = r.col("rmcCommActionMode"), r.col("rmcCommActionStatus")
		r.levelBase = 1
	}
	r.at, r.counting = r.started.Add(-rampTick), r.started // so that the first step gives everything a state
	r.now = newCalculation()
	r.road = newLanes(mainlineLanes, cfg.Seed, r.started)
	for i, l := range newLanes(cfg.Lanes, cfg.Seed+100*min(cfg.Seed, 1), r.started) {
		l.set(r.started, 500-100*i, 50, false)
		r.meters = append(r.meters, &meter{demand: l, interval: inInitial, since: r.started, comm: actNoComm})
	}
	r.rows = r.tables
	r.attach()
	r.advance = r.step
	r.step(r.started)
	return r, nil
}

func (r *Ramp) tables(index string) [][]uint32 {
	lanes := count(r.cfg.Lanes)
	switch index {
	case "mainline":
		return count(mainlineLanes)
	case "lane":
		return lanes
	case "lane.queue":
		return cross(lanes, count(queueCount))
	case "group", "action", "flow":
		return count(1)
	case "action.lane":
		return cross(count(1), lanes)
	case "action.mainline":
		return cross(count(1), count(mainlineLanes))
	case "plan.level":
		out := cross(count(plans), count(planLevels))
		for _, at := range out {
			at[1] += uint32(r.levelBase) - 1
		}
		return out
	}
	return nil
}

func (r *Ramp) attach() {
	for name, n := range map[string]int{"rmcMaxNumML": mainlineLanes, "rmcNumML": mainlineLanes, "rmcMaxNumMeteredLanes": r.cfg.Lanes, "rmcNumMeteredLanes": r.cfg.Lanes,
		"rmcMaxNumQueueEntries": queueCount * r.cfg.Lanes, "rmcNumQueueEntries": queueCount * r.cfg.Lanes, "rmcMaxNumTBCActions": 1, "rmcNumTBCActions": 1,
		"rmcMaxNumMeterTBCActions": 1, "rmcNumMeterTBCActions": 1, "rmcMaxNumMLTBCActions": 1, "rmcNumMLTBCActions": 1} {
		r.constant(name, n)
	}
	for i, names := range [][]string{{"rmcMLNumber", "rmcMeterNumber", "rmcMeteringPlanNumber", "rmcActionNum", "rmcMeterActionIndex", "rmcMLActionIndex"},
		{"rmcQueueNum", "rmcMeteringLevel"}} {
		for _, name := range names {
			r.read(name, func(at []uint32) any { return int(at[i]) })
		}
	}
	// Plan 1 goes by occupancy, plan 2 by speed too. The first level is the
	// one that metering stops at, the next the one that it starts at.
	for plan := 1; plan <= plans; plan++ {
		for i, l := range [planLevels][3]int{{900, 100, 85}, {900, 130, 75}, {720, 160, 65}, {600, 190, 55}, {420, 220, 45}, {240, 260, 35}} {
			at := []int{plan, i + r.levelBase}
			r.setNumber("rmcMeteringRate", l[0], at...)
			r.setNumber("rmcOccupancyThreshold", l[1], at...)
			if plan == 2 {
				r.setNumber("rmcSpeedThreshold", l[2], at...)
			}
		}
	}
	for i := range r.cfg.Lanes {
		for q, l := range queueLimits {
			r.setNumber("rmcQueueLengthUpLimit", l[0], i+1, q+1)
			r.setNumber("rmcQueueLengthLowLimit", l[1], i+1, q+1)
			r.setNumber("rmcQueueType", 2+q, i+1, q+1)
		}
	}
	r.read("rmcAverageFlowRate", func([]uint32) any { flow, _, _ := r.averages(); return flow })
	r.read("rmcAverageOccupancy", func([]uint32) any { _, occ, _ := r.averages(); return occ })
	r.read("rmcAverageSpeed", func([]uint32) any { _, _, speed := r.averages(); return speed })
	r.read("rmcMLLeadStatus", func(at []uint32) any {
		if s := r.mainline[at[0]-1]; s != 0 {
			return s
		}
		return 2
	})
	r.read("rmcMLStatus", func(at []uint32) any {
		switch {
		case r.number("rmcMLMode", int(at[0])) == 1:
			return 2
		case r.mainline[at[0]-1] != 0:
			return 3 // the trailing detector still works
		}
		return 1
	})
	m := func(name string, f func(m *meter) int) {
		r.read(name, func(at []uint32) any { return f(r.meters[at[0]-1]) })
	}
	m("rmcRequestCommandSource", func(m *meter) int { return m.source })
	m("rmcImplementCommandSource", func(m *meter) int { return m.implSource })
	m("rmcImplementAction", func(m *meter) int { return m.action })
	m("rmcImplementPlan", func(m *meter) int { return m.impl.plan })
	m("rmcImplementRate", func(m *meter) int { return m.impl.rate })
	m("rmcImplementVehiclesPerGrn", func(m *meter) int { return m.impl.vehicles })
	m("rmcRequestAction", func(m *meter) int { return m.want.action })
	m("rmcRequestPlan", func(m *meter) int { return m.want.plan })
	m("rmcRequestRate", func(m *meter) int { return m.want.rate })
	m("rmcRequestVehiclesPerGrn", func(m *meter) int { return m.want.vehicles })
	m("rmcBaseMeterRate", func(m *meter) int { return m.base })
	m("rmcActiveMeterRate", func(m *meter) int { return m.rate })
	m("rmcActiveInterval", func(m *meter) int { return m.interval })
	m("rmcDemandStatus", func(m *meter) int {
		if m.sensor != 0 {
			return m.sensor
		}
		return 2
	})
	m(r.commStatus.name, func(m *meter) int { return m.comm })
	limits := func(low, high string) {
		r.read(low, func(at []uint32) any { a, _ := r.limits(int(at[0])); return a })
		r.read(high, func(at []uint32) any { _, b := r.limits(int(at[0])); return b })
	}
	limits("rmcOperMinMeterRateStatus", "rmcOperMaxMeterRateStatus")
	r.read("rmcQueueFlag", func(at []uint32) any { return r.meters[at[0]-1].flags[at[1]-1] })
	r.commMode.wrote = func(at []uint32, v any) {
		m := r.meters[at[0]-1]
		m.comm, m.lastSet = v.(int), r.clock()
	}
	if r.cfg.Version == 1 {
		return
	}
	limits("rmcOperMinMeterRateStatusV2", "rmcOperMaxMeterRateStatusV2")
	m("rmcCycleCount", func(m *meter) int { return min(m.last.cycles, 255) })
	m("rmcPassageVehicleCount", func(m *meter) int { return min(m.last.passed, 255) })
	m("rmcCumulQueAdjStat", func(m *meter) int {
		if m.steps[0]+m.steps[1] > 0 {
			return 2
		}
		return 1
	})
	for _, name := range []string{"rmcNumFlowRateLanes", "rmcNumAverageOccupancyLanes", "rmcNumAverageSpeedLanes"} {
		r.read(name, func([]uint32) any {
			n := 0
			for i := range mainlineLanes {
				if r.number("rmcMLMode", i+1) != 1 {
					n++
				}
			}
			return n
		})
	}
}

// limits are the lowest and highest rate a lane may meter at.
func (r *Ramp) limits(n int) (int, int) {
	low := max(r.number("rmcAbsoluteMinMeterRate", n), r.number("rmcSystemMinMeterRate", n))
	high := math.MaxUint16
	for _, name := range []string{"rmcAbsoluteMaxMeterRate", "rmcSystemMaxMeterRate"} {
		if v := r.number(name, n); v > 0 {
			high = min(high, v)
		}
	}
	return low, high
}

func newCalculation() calculation {
	return calculation{vehicles: make([]int, mainlineLanes), occupied: make([]time.Duration, mainlineLanes)}
}

// averages are the station's flow in each lane (vehicles an hour), occupancy
// (tenths of a percent) and speed (km/h).
func (r *Ramp) averages() (flow, occupancy, speed int) {
	var length time.Duration
	var vehicles, lanes int
	var occupied time.Duration
	var speeds float64
	for _, p := range r.periods {
		length += p.length
		speeds += p.speeds
		for i := range p.vehicles {
			vehicles += p.vehicles[i]
			occupied += p.occupied[i]
		}
	}
	for i := range mainlineLanes {
		if r.number("rmcMLMode", i+1) != 1 {
			lanes++
		}
	}
	if length <= 0 || lanes == 0 {
		return 0, 0, 0
	}
	if vehicles > 0 {
		speed = min(int(speeds/float64(vehicles)+0.5), 255)
	}
	all := length.Seconds() * float64(lanes)
	return int(float64(vehicles)*3600/all + 0.5), min(int(1000*occupied.Seconds()/all+0.5), 1000), speed
}

// step works out what happened until now, a tenth of a second at a time.
func (r *Ramp) step(now time.Time) {
	for !r.at.Add(rampTick).After(now) {
		r.at = r.at.Add(rampTick)
		r.measure()
		for i, m := range r.meters {
			r.command(i+1, m)
			r.signal(i+1, m)
		}
	}
}

func (r *Ramp) measure() {
	for i, l := range r.road {
		used := r.number("rmcMLMode", i+1) != 1
		l.until(r.at, func(v vehicle) {
			if used {
				r.now.vehicles[i]++
				r.now.speeds += v.speed
				r.now.occupied[i] += v.over(zoneMeters)
			}
		})
		if l.Standing && used {
			r.now.occupied[i] += rampTick
		}
	}
	for _, m := range r.meters {
		m.demand.until(r.at, func(v vehicle) { m.queue, m.arrived = m.queue+1, v.at })
	}
	length := time.Duration(max(r.number("rmcCalcInterval"), 1)) * time.Second
	if r.at.Sub(r.counting) < length {
		return
	}
	r.now.length, r.counting = r.at.Sub(r.counting), r.at
	r.periods = append(r.periods, r.now)
	if n := len(r.periods) - max(r.number("rmcAveragingPeriods"), 1); n > 0 {
		r.periods = slices.Delete(r.periods, 0, n)
	}
	r.now = newCalculation()
	for _, m := range r.meters {
		m.last.passed, m.last.cycles = m.passed, m.cycles
		m.passed, m.cycles = 0, 0
	}
}

// command finds which source commands a lane, and what of it is done.
func (r *Ramp) command(n int, m *meter) {
	limit := time.Duration(r.number("rmcCommRefreshThreshold")) * time.Second
	if limit > 0 && m.comm != actNoComm && r.at.Sub(m.lastSet) >= limit {
		m.comm = actNoComm
	}
	m.source, m.want = byDefault, command{actDark, 0, 0, 1}
	for _, source := range priorities[r.number("rmcCmdSourcePriorityOrder", n)] {
		c := command{action: actSkip}
		switch source {
		case byManual:
			c = r.given("Manual", r.number("rmcManualAction", n), n)
		case byComm:
			c = r.given("Comm", m.comm, n)
		case byInterconnect:
			c = r.given("Interco", r.number("rmcIntercoAction", n), n)
		case byDefault:
			c = r.given("Default", r.number("rmcDefaultAction", n), n)
		}
		if c.action != actSkip && c.action != actNoComm {
			m.source, m.want = source, c
			break
		}
	}
	if r.number("rmcMeterMode", n) == 0 {
		m.want.action = actDark
	}
	held := r.at.Sub(m.metering)
	metering := m.interval >= inStartAlert && m.interval <= inYellow
	if metering && !m.want.meters() && m.want.action != actEmergency && !m.metering.IsZero() && held < time.Duration(r.number("rmcMinMeterTime", n))*time.Minute {
		m.action = actHoldMeter
		return
	}
	if !metering && m.interval < inShutGreen && m.want.meters() && !m.metering.IsZero() && held < time.Duration(r.number("rmcMinNonMeterTime", n))*time.Minute {
		m.action = actHoldNormal
		return
	}
	m.implSource, m.impl, m.action = m.source, m.want, m.want.action
}

func (r *Ramp) given(source string, action, n int) command {
	return command{action, r.number("rmc"+source+"Plan", n), r.number("rmc"+source+"Rate", n), max(r.number("rmc"+source+"VehiclesPerGrn", n), 1)}
}

// meters says whether an action can meter.
func (c command) meters() bool {
	return c.action == actFixedRate || c.action == actResponsive
}

// exceeds says whether the road is past a level's thresholds: any of them,
// and all of those that are used.
func (r *Ramp) exceeds(plan, level int) (some, all bool) {
	flow, occupancy, speed := r.averages()
	all = true
	for _, t := range []struct {
		name string
		past func(limit int) bool
	}{{"rmcFlowRateThreshold", func(l int) bool { return flow > l }}, {"rmcOccupancyThreshold", func(l int) bool { return occupancy > l }},
		{"rmcSpeedThreshold", func(l int) bool { return speed < l && (speed > 0 || occupancy > 0) }}} {
		if l := r.number(t.name, plan, level); l > 0 {
			past := t.past(l)
			some, all = some || past, all && past
		}
	}
	return some, all && some
}

// wants says whether a lane should meter now, and at which rate.
func (r *Ramp) wants(m *meter, metering bool) (bool, int) {
	c := m.impl
	switch m.action {
	case actHoldMeter:
		return true, m.base
	case actFixedRate:
		return true, c.rate
	case actResponsive:
	default:
		return false, 0
	}
	if c.plan < 1 || c.plan > plans {
		return false, 0
	}
	if !metering {
		start, _ := r.exceeds(c.plan, r.levelBase+1)
		return start, r.number("rmcMeteringRate", c.plan, r.levelBase+1)
	}
	some, all := r.exceeds(c.plan, r.levelBase)
	if r.cfg.Version == 1 && !some || r.cfg.Version == 2 && !all {
		return false, 0
	}
	rate := r.number("rmcMeteringRate", c.plan, r.levelBase)
	for level := r.levelBase + 1; level < r.levelBase+planLevels; level++ {
		if v := r.number("rmcMeteringRate", c.plan, level); v > 0 {
			if past, _ := r.exceeds(c.plan, level); past {
				rate = min(rate, v)
			}
		}
	}
	return true, rate
}

// queues finds the queues, and raises the rate step by step while there is
// one. Of the ways to do both, only counting and the step in rate are
// simulated, for whichever way is set.
func (r *Ramp) queues(n int, m *meter) int {
	more := 0
	for q := range queueCount {
		at := []int{n, q + 1}
		switch {
		case r.number("rmcQueueDetectMode", at...) == 1:
			m.flags[q] = false
		case m.queue > r.number("rmcQueueLengthUpLimit", at...):
			m.flags[q] = true
		case m.queue < r.number("rmcQueueLengthLowLimit", at...):
			m.flags[q] = false
		}
		if r.at.Sub(m.stepped[q]) >= time.Duration(max(r.number("rmcQueueAdjustRateDelay", at...), 1))*time.Second {
			if m.flags[q] && m.steps[q] < r.number("rmcQueueAdjustRateIter", at...) {
				m.steps[q], m.stepped[q] = m.steps[q]+1, r.at
			} else if !m.flags[q] && m.steps[q] > 0 {
				m.steps[q], m.stepped[q] = m.steps[q]-1, r.at
			}
		}
		more += m.steps[q] * r.number("rmcQueueAdjustRate", at...)
	}
	return more
}

func (m *meter) enter(interval int, now time.Time) {
	m.interval, m.since, m.released = interval, now, 0
}

// signal takes a lane through its intervals.
func (r *Ramp) signal(n int, m *meter) {
	in := r.at.Sub(m.since)
	tenths := func(name string) time.Duration { return time.Duration(r.number(name, n)) * 100 * time.Millisecond }
	metering := m.interval >= inStartAlert && m.interval <= inYellow
	on, rate := r.wants(m, metering)
	more := r.queues(n, m)
	m.base, m.rate = 0, 0
	if low, high := r.limits(n); on && metering {
		m.base = min(max(rate, low), high)
		m.rate = min(max(rate+more, low), high)
	}
	if m.interval >= inShutGreen && m.interval <= inShutRed {
		m.base = r.number("rmcShutNormalRate", n)
		m.rate = m.base
	}
	// Without a meter in the way everybody drives on.
	if !metering && (m.interval < inShutGreen || m.interval > inShutRed) && m.queue > 0 && r.at.Sub(m.arrived) > time.Second {
		m.passed, m.queue = m.passed+m.queue, 0
	}
	emergency := m.action == actEmergency
	if emergency && (metering || m.interval >= inShutGreen && m.interval <= inShutRed) {
		m.metering = r.at
		m.enter(map[int]int{1: inShutWarning, 2: inPostGreen}[r.cfg.Version], r.at)
		return
	}
	off := func(next int) int { // the same, but while shutting down
		if on {
			return next
		}
		if m.stopping.IsZero() {
			m.stopping = r.at
		}
		return next + inShutGreen - inGreen
	}
	red := func() {
		green, yellow := tenths("rmcMinGreen"), tenths("rmcYellow")
		m.lit = time.Duration(float64(m.impl.vehicles)*3600/float64(max(m.rate, 60))*float64(time.Second)) - green*time.Duration(m.impl.vehicles) - yellow
		m.lit = max(m.lit, tenths("rmcMinRed"))
	}
	switch m.interval {
	case inInitial, inDark, inPreGreen:
		next := inPreGreen
		if m.action == actDark {
			next = inDark
		}
		if on {
			next = inStartAlert
			m.metering, m.stopping = r.at, time.Time{}
		}
		if next != m.interval {
			m.enter(next, r.at)
		}
	case inStartAlert, inStartWarning, inStartGreen, inStartYellow, inStartRed:
		if name := []string{"rmcStartAlert", "rmcStartWarning", "rmcStartGreen", "rmcStartYellow", "rmcStartRed"}[m.interval-inStartAlert]; in >= tenths(name) {
			red()
			m.enter(m.interval+1, r.at)
		}
	case inRed, inShutRed:
		if m.interval == inRed && !on {
			m.interval = inShutRed
			m.stopping = r.at
		}
		if m.interval == inShutRed && r.at.Sub(m.stopping) >= time.Duration(r.number("rmcShutTime", n))*time.Second && !m.flags[0] && !m.flags[1] {
			m.enter(inShutWarning, r.at)
			break
		}
		// A demand detector that failed calls all the time, unless told to stop.
		if in >= m.lit && (m.queue > 0 || m.sensor != 0 || r.number("rmcDemandMode", n) == 1) {
			m.enter(m.interval+map[int]int{inRed: 1, inShutRed: -2}[m.interval], r.at)
			m.cycles++
		}
	case inGreen, inShutGreen:
		if want := min(m.impl.vehicles, m.released+m.queue); m.released < want && in >= time.Duration(m.released)*tenths("rmcMinGreen") {
			m.released, m.queue, m.passed = m.released+1, m.queue-1, m.passed+1
		}
		if in >= time.Duration(max(m.released, 1))*tenths("rmcMinGreen") && (m.released >= m.impl.vehicles || m.queue == 0) {
			m.enter(off(inYellow), r.at)
		}
	case inYellow, inShutYellow:
		if in >= tenths("rmcYellow") {
			red()
			if on && m.interval == inYellow {
				m.enter(inRed, r.at)
			} else {
				off(inRed)
				m.enter(inShutRed, r.at)
			}
		}
	case inShutWarning:
		if in >= tenths("rmcShutWarning") && !emergency {
			m.enter(inPostGreen, r.at)
		}
	case inPostGreen:
		if in >= tenths("rmcPostMeterGreen") && !emergency {
			m.metering = r.at
			if m.enter(inPreGreen, r.at); m.action == actDark {
				m.enter(inDark, r.at)
			}
		}
	}
}

// State is what the web page shows.
func (r *Ramp) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.catchUp()
	st := r.state(fmt.Sprintf("Ramp meter, NTCIP 1207 version %d", r.cfg.Version))
	t := Table{Title: "Metered lanes", Head: []string{"Lane", "Commanded by", "Action", "Interval", "Rate", "Waiting", "Queue"}}
	for i, m := range r.meters {
		color := "off"
		switch m.interval {
		case inPreGreen, inStartGreen, inGreen, inShutGreen, inPostGreen:
			color = "green"
		case inStartYellow, inYellow, inShutYellow, inStartWarning, inShutWarning, inStartAlert:
			color = "yellow"
		case inStartRed, inRed, inShutRed:
			color = "red"
		}
		st.Lights = append(st.Lights, Light{fmt.Sprintf("Lane %d", i+1), color, fmt.Sprintf("%d waiting", m.queue)})
		rate := "-"
		if m.rate > 0 {
			rate = fmt.Sprintf("%d vehicles/h", m.rate)
		}
		queue := "none"
		if m.flags[1] {
			queue = "excessive"
		} else if m.flags[0] {
			queue = "found"
		}
		t.Rows = append(t.Rows, []string{fmt.Sprint(i + 1), sourceNames[m.implSource], statusActions[m.action], intervalNames[m.interval], rate, fmt.Sprint(m.queue), queue})
	}
	flow, occupancy, speed := r.averages()
	st.Facts = [][2]string{{"Main road", fmt.Sprintf("%d vehicles/h a lane, %.1f %% occupied, %d km/h", flow, float64(occupancy)/10, speed)}}
	for i, m := range r.meters {
		text := "no command, or it lapsed"
		if m.comm != actNoComm {
			text = actionNames[m.comm]
			if limit := time.Duration(r.number("rmcCommRefreshThreshold")) * time.Second; limit > 0 {
				text += fmt.Sprintf(", lapses in %s", (limit - r.at.Sub(m.lastSet)).Round(time.Second))
			}
		}
		st.Facts = append(st.Facts, [2]string{fmt.Sprintf("From the network, lane %d", i+1), text})
	}
	st.Tables = append(st.Tables, t)
	st.Controls = append(st.Controls, Control{Group: "Main road", Label: "Traffic", Do: "traffic", Type: "select", Value: sameLevel(r.road), Options: levelNames()})
	for i, m := range r.meters {
		st.Controls = append(st.Controls, Control{Group: "Ramp", Label: fmt.Sprintf("Lane %d arrivals", i+1), Do: "demand", N: i + 1, Type: "number", Value: m.demand.Flow, Max: 2000, Unit: "vehicles/h"})
	}
	for i := range r.meters {
		st.Controls = append(st.Controls, Control{Group: "At the cabinet", Label: fmt.Sprintf("Lane %d set by hand to", i+1), Do: "manual", N: i + 1, Type: "select",
			Value: actionNames[r.number("rmcManualAction", i+1)], Options: actionNames[1:]})
	}
	for i, s := range r.mainline {
		st.Controls = append(st.Controls, Control{Group: "Break it", Label: fmt.Sprintf("Main road detector %d works", i+1), Do: "detector", N: i + 1, Type: "toggle", Value: s == 0})
	}
	for i, m := range r.meters {
		st.Controls = append(st.Controls, Control{Group: "Break it", Label: fmt.Sprintf("Demand detector %d works", i+1), Do: "sensor", N: i + 1, Type: "toggle", Value: m.sensor == 0})
	}
	st.Controls = append(st.Controls, r.commonControls()...)
	return st
}

// Do carries out an action:
//
//	traffic (text: a level), flow, speed (n: lane of the main road, value)
//	demand (n: metered lane; value: vehicles an hour that arrive)
//	manual (n: metered lane; text: an action, skip for none)
//	detector (n: lane of the main road; on: works), sensor (n: metered lane; on)
//	communications (on), loss (percent), delay (ms), skip (minutes)
func (r *Ramp) Do(a Action) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.catchUp()
	defer r.catchUp()
	if done, err := doLanes(r.road, r.at, a); done {
		return err
	}
	lanes := len(r.meters)
	if a.Do == "detector" {
		lanes = mainlineLanes
	}
	if slices.Contains([]string{"demand", "manual", "detector", "sensor"}, a.Do) && (a.N < 1 || a.N > lanes) {
		return errors.New("no such lane")
	}
	const sensorError = 7
	broken := sensorError
	if a.On {
		broken = 0
	}
	switch a.Do {
	case "demand":
		if a.Value < 0 || a.Value > 2000 {
			return errors.New("arrivals are 0 to 2000 vehicles an hour")
		}
		r.meters[a.N-1].demand.set(r.at, a.Value, 50, false)
	case "manual":
		i := slices.Index(actionNames, a.Text)
		if i < 1 {
			return errors.New("no such action")
		}
		r.setNumber("rmcManualAction", i, a.N)
	case "detector":
		r.mainline[a.N-1] = broken
	case "sensor":
		r.meters[a.N-1].sensor = broken
	default:
		return r.do(a)
	}
	return nil
}
