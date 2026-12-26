package ascsim

import (
	"fmt"
	"slices"
)

// What the controller has room for.
const (
	maxPhases       = 16
	maxRings        = 4
	maxDetectors    = 32
	maxPedDetectors = 8
	maxPatterns     = 16
	maxSplits       = maxPatterns // each pattern has the split with its number
	maxActions      = 16
	maxPreempts     = 6
	maxSequences    = 4
	maxChannels     = 16
	maxOverlaps     = 8
	maxPort1        = 18
	maxSpecial      = 8
	maxSchedules    = 16
	maxDayPlans     = 8
	maxDayEvents    = 10
	maxStrategies   = 8
)

// The parameters are kept in tables with the standard's columns, so that a
// transaction can work on a copy of them all.
type table struct {
	columns int
	numbers []int32
	strings [][]byte // never changed in place
}

func newTable(rows, columns int) table {
	return table{columns, make([]int32, rows*(columns+1)), make([][]byte, rows*(columns+1))}
}

// Rows count from 1, as in the standard.
func (t *table) at(row, column int) int      { return int(t.numbers[(row-1)*(t.columns+1)+column]) }
func (t *table) set(row, column, v int)      { t.numbers[(row-1)*(t.columns+1)+column] = int32(v) }
func (t *table) text(row, column int) []byte { return t.strings[(row-1)*(t.columns+1)+column] }
func (t *table) setText(row, column int, b []byte) {
	t.strings[(row-1)*(t.columns+1)+column] = slices.Clone(b)
}

func (t *table) clone() table {
	return table{t.columns, slices.Clone(t.numbers), slices.Clone(t.strings)}
}

type database struct {
	phase, detector, pedDetector, pattern, split, action, preempt, sequence, channel, overlap, port1 table
	schedule, dayPlan                                                                                table
	split1211                                                                                        table // of NTCIP 1211, by split and phase
	single                                                                                           [numSingles]int32
}

func (d *database) clone() *database {
	c := *d
	for _, t := range c.tables() {
		*t = t.clone()
	}
	return &c
}

func (d *database) tables() []*table {
	return []*table{&d.phase, &d.detector, &d.pedDetector, &d.pattern, &d.split, &d.action, &d.preempt, &d.sequence,
		&d.channel, &d.overlap, &d.port1, &d.schedule, &d.dayPlan, &d.split1211}
}

func (d *database) one(i int) int { return int(d.single[i]) }

// Parameters that stand alone.
const (
	startUpFlash = iota
	autoPedClear
	backupTime
	unitRedRevert
	operationalMode
	correctionMode
	maximumMode
	forceMode
	volumePeriod
	patternSync
	daylightSaving
	standardZone // seconds east of Greenwich
	timeToLive   // of priority requests
	defaultPattern
	reservice  // for class 1, and so on for ten classes
	numSingles = reservice + 10
)

// Columns of the phase table.
const (
	walk = iota + 2
	pedClear
	minGreen
	passage
	maximum1
	maximum2
	yellowChange
	redClear
	redRevert
	addedInitial
	maxInitial
	beforeReduction
	carsBefore
	timeToReduce
	reduceBy
	minGap
	dynamicLimit
	dynamicStep
	startup
	options
	ring
	concurrency
)

// Bits of phaseOptions.
const (
	optEnabled       = 1 << 0
	optFlashEntry    = 1 << 1
	optFlashExit     = 1 << 2
	optNonActuated1  = 1 << 3
	optNonActuated2  = 1 << 4
	optNonLock       = 1 << 5
	optMinRecall     = 1 << 6
	optMaxRecall     = 1 << 7
	optPedRecall     = 1 << 8
	optSoftRecall    = 1 << 9
	optDualEntry     = 1 << 10
	optNoReExtend    = 1 << 11
	optRestInWalk    = 1 << 13
	optLargestCount  = 1 << 15
	startNotOn       = 2
	startGreenWalk   = 3
	startGreenNoWalk = 4
	startYellow      = 5
	startRedClear    = 6
)

// Columns of the vehicle detector table, and bits of its options.
const (
	detOptions     = 2
	detCallPhase   = 4
	detSwitch      = 5
	detDelay       = 6
	detExtend      = 7
	detQueueLimit  = 8
	detNoActivity  = 9
	detMaxPresence = 10
	detErratic     = 11
	detFailTime    = 12

	detVolume       = 1 << 0
	detOccupancy    = 1 << 1
	detYellowLock   = 1 << 2
	detRedLock      = 1 << 3
	detPassage      = 1 << 4
	detAddedInitial = 1 << 5
	detQueue        = 1 << 6
	detCall         = 1 << 7
)

// Columns of the pattern, split, action and preempt tables and the rest.
const (
	patCycle    = 2
	patOffset   = 3
	patSplit    = 4
	patSequence = 5

	splitTime  = 3
	splitMode  = 4
	splitCoord = 5

	actPattern   = 2
	actAuxiliary = 3
	actSpecial   = 4

	preControl      = 2
	preLink         = 3
	preDelay        = 4
	preMinDuration  = 5
	preMinGreen     = 6
	preMinWalk      = 7
	prePedClear     = 8
	preTrackGreen   = 9
	preDwellGreen   = 10
	preMaxPresence  = 11
	preTrackPhase   = 12
	preDwellPhase   = 13
	preDwellPed     = 14
	preExitPhase    = 15
	preTrackOverlap = 17
	preDwellOverlap = 18
	preCyclePhase   = 19
	preCyclePed     = 20
	preCycleOverlap = 21
	preEnterYellow  = 22
	preEnterRed     = 23
	preTrackYellow  = 24
	preTrackRed     = 25

	chanSource = 2
	chanType   = 3
	chanFlash  = 4
	chanDim    = 5

	ovIncluded    = 3
	ovModifier    = 4
	ovTrailGreen  = 5
	ovTrailYellow = 6
	ovTrailRed    = 7

	scheduleMonth = 2
	scheduleDay   = 3
	scheduleDate  = 4
	schedulePlan  = 5

	eventHour   = 3
	eventMinute = 4
	eventAction = 5
)

func splitRow(split, phase int) int   { return (split-1)*maxPhases + phase }
func sequenceRow(sequence, r int) int { return (sequence-1)*maxRings + r }
func eventRow(plan, event int) int    { return (plan-1)*maxDayEvents + event }
func bit(n int) int                   { return 1 << (n - 1) }
func (d *database) enabled(p int) bool {
	return d.phase.at(p, options)&optEnabled != 0 && d.phase.at(p, ring) > 0
}

// actionOID is where a day plan's event points: timebaseAscActionNumber.n.
const actionOID = ".1.3.6.1.4.1.1206.4.2.1.5.3.1.1"

// defaults programs an ordinary intersection of two roads: phases 2 and 6
// are the main road, 4 and 8 the side road, the odd ones left turns; five
// timing plans, and free operation at night.
func defaults(zone int) *database {
	d := &database{phase: newTable(maxPhases, 23), detector: newTable(maxDetectors, 12), pedDetector: newTable(maxPedDetectors, 5),
		pattern: newTable(maxPatterns, 5), split: newTable(maxSplits*maxPhases, 5), action: newTable(maxActions, 4),
		preempt: newTable(maxPreempts, 25), sequence: newTable(maxSequences*maxRings, 3), channel: newTable(maxChannels, 5),
		overlap: newTable(maxOverlaps, 7), port1: newTable(maxPort1, 3), schedule: newTable(maxSchedules, 5),
		dayPlan: newTable(maxDayPlans*maxDayEvents, 5), split1211: newTable(maxSplits*maxPhases, 2)}
	for i, v := range map[int]int{startUpFlash: 5, autoPedClear: 2, backupTime: 300, unitRedRevert: 20, correctionMode: 3,
		maximumMode: 4, forceMode: 3, volumePeriod: 60, daylightSaving: 2, standardZone: zone, timeToLive: 120, defaultPattern: 2} {
		d.single[i] = int32(v)
	}
	for c := range 10 {
		d.single[reservice+c] = int32(20 * c)
	}

	row := func(t *table, n int, values ...int) { // from column 2 on
		for i, v := range values {
			t.set(n, i+2, v)
		}
	}
	for p := 1; p <= maxPhases; p++ {
		d.phase.set(p, startup, startNotOn)
	}
	left := func(p, r int) {
		row(&d.phase, p, 0, 0, 5, 20, 20, 30, 35, 10, 20, 0, 0, 0, 0, 0, 0, 20, 0, 0, startNotOn, optEnabled|optNonLock, r)
	}
	main := func(p, r int) {
		row(&d.phase, p, 7, 12, 10, 35, 45, 60, 43, 15, 20, 15, 25, 15, 0, 15, 0, 20, 0, 0, startGreenWalk, optEnabled|optMinRecall|optDualEntry|optRestInWalk|optFlashExit, r)
	}
	side := func(p, r int) {
		row(&d.phase, p, 7, 13, 7, 30, 30, 40, 40, 20, 20, 0, 0, 0, 0, 0, 0, 20, 0, 0, startNotOn, optEnabled|optNonLock|optDualEntry, r)
	}
	for i, r := range []int{1, 2} {
		left(1+4*i, r)
		main(2+4*i, r)
		left(3+4*i, r)
		side(4+4*i, r)
		for p, with := range map[int][]byte{1: {5, 6}, 2: {5, 6}, 3: {7, 8}, 4: {7, 8}} {
			if i == 1 {
				with = []byte{with[0] - 4, with[1] - 4}
			}
			d.phase.setText(p+4*i, concurrency, with)
		}
	}
	for s, orders := range [maxSequences][2][]byte{{{1, 2, 3, 4}, {5, 6, 7, 8}}, {{2, 1, 3, 4}, {5, 6, 7, 8}}, {{1, 2, 3, 4}, {6, 5, 7, 8}}, {{2, 1, 3, 4}, {6, 5, 7, 8}}} {
		for r, order := range orders {
			d.sequence.setText(sequenceRow(s+1, r+1), 3, order)
		}
	}

	for i := 1; i <= maxDetectors; i++ {
		d.detector.set(i, detFailTime, 255)
	}
	for p := 1; p <= 8; p++ {
		// One at the stop line, and on the through movements one upstream.
		row(&d.detector, p, detCall|detPassage|detVolume|detOccupancy, 0, p, 0, 0, 0, 0, 0, 10, 0, 255)
		if p%2 == 0 {
			row(&d.detector, p+8, detPassage|detAddedInitial|detVolume|detOccupancy, 0, p, 0, 0, 15, 0, 0, 10, 0, 255)
			row(&d.pedDetector, p/2, p, 0, 10, 0)
		}
	}

	plan := func(n, cycle, offset int, sequence int, splits ...int) {
		row(&d.pattern, n, cycle, offset, n, sequence)
		for i, t := range splits {
			d.split.set(splitRow(n, i+1), splitTime, t)
		}
		for _, p := range []int{2, 6} {
			d.split.set(splitRow(n, p), splitCoord, 1)
		}
	}
	for n := 1; n <= maxPatterns; n++ {
		row(&d.pattern, n, 0, 0, n, 1)
		for p := 1; p <= maxPhases; p++ {
			d.split.set(splitRow(n, p), splitMode, 2)
			if p <= 8 {
				d.split1211.set(splitRow(n, p), 1, []int{15, 4, 10, 4}[p%4])
				d.split1211.set(splitRow(n, p), 2, []int{8, 4, 15, 4}[p%4])
			}
		}
	}
	plan(1, 100, 20, 1, 16, 42, 14, 28, 14, 44, 14, 28) // morning
	plan(2, 80, 10, 1, 13, 29, 12, 26, 13, 29, 12, 26)  // midday
	plan(3, 110, 45, 2, 18, 46, 16, 30, 16, 48, 14, 32) // evening
	plan(4, 75, 0, 1, 11, 27, 11, 26, 11, 27, 11, 26)   // weekend
	plan(5, 120, 0, 1, 14, 64, 14, 28, 14, 64, 14, 28)  // event

	for n, p := range []int{1, 2, 3, 4, 5, 254, 255} {
		d.action.set(n+1, actPattern, p)
	}
	event := func(plan, n, hour, minute, action int) {
		d.dayPlan.set(eventRow(plan, n), eventHour, hour)
		d.dayPlan.set(eventRow(plan, n), eventMinute, minute)
		d.dayPlan.setText(eventRow(plan, n), eventAction, fmt.Appendf(nil, "%s.%d", actionOID, action))
	}
	for i := range maxDayPlans * maxDayEvents {
		d.dayPlan.setText(i+1, eventAction, []byte(".0.0"))
	}
	event(1, 1, 0, 0, 6)
	event(1, 2, 6, 30, 1)
	event(1, 3, 9, 30, 2)
	event(1, 4, 15, 30, 3)
	event(1, 5, 19, 0, 2)
	event(1, 6, 22, 0, 6)
	event(2, 1, 0, 0, 6)
	event(2, 2, 8, 0, 4)
	event(2, 3, 22, 0, 6)
	const everyMonth, everyDate = 0x1ffe, 0xfffffffe
	d.schedule.set(1, scheduleMonth, everyMonth)
	d.schedule.set(1, scheduleDay, 0x7c) // Monday to Friday
	d.schedule.set(1, schedulePlan, 1)
	d.schedule.set(2, scheduleMonth, everyMonth)
	d.schedule.set(2, scheduleDay, 0x82)
	d.schedule.set(2, schedulePlan, 2)
	for i := 1; i <= 2; i++ {
		dates := uint32(everyDate)
		d.schedule.set(i, scheduleDate, int(int32(dates)))
	}

	for i := 1; i <= maxPreempts; i++ {
		row(&d.preempt, i, 0, 0, 0, 0, 255, 255, 255, 0, 10, 0)
		for c := preEnterYellow; c <= preTrackRed; c++ {
			d.preempt.set(i, c, 255)
		}
	}
	// 1: a railway beside the main road; clear the side road off the
	// tracks, then let the main road run. 3 to 6: a fire engine on each
	// approach.
	row(&d.preempt, 1, 0, 0, 0, 0, 5, 0, 6, 12, 10, 0)
	d.preempt.setText(1, preTrackPhase, []byte{3, 8})
	d.preempt.setText(1, preDwellPhase, []byte{2, 6})
	d.preempt.setText(1, preExitPhase, []byte{4, 8})
	for i, phases := range [][]byte{{2, 5}, {1, 6}, {4, 7}, {3, 8}} {
		row(&d.preempt, 3+i, 0, 0, 0, 0, 5, 0, 8, 0, 10, 300)
		d.preempt.setText(3+i, preDwellPhase, phases)
		d.preempt.setText(3+i, preExitPhase, []byte{2, 6})
		d.preempt.setText(3+i, preDwellOverlap, []byte{byte(2 - i%2)})
	}

	for i := 1; i <= 8; i++ {
		flash := 1 << 2 // red
		if i == 2 || i == 6 {
			flash = 1 << 1 // yellow on the main road
		}
		row(&d.channel, i, i, 2, flash)
	}
	for i := 1; i <= 4; i++ {
		row(&d.channel, 8+i, 2*i, 3) // pedestrian heads are dark in flash
		row(&d.channel, 12+i, i, 4, 1<<2)
	}
	// Right turns from the side roads that go with the left turns.
	d.overlap.setText(1, ovIncluded, []byte{1, 8})
	d.overlap.setText(2, ovIncluded, []byte{5, 4})
	d.port1.set(1, 2, 1)
	d.port1.set(9, 2, 1)
	d.port1.set(17, 2, 1)
	return d
}
