package ascsim

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// How an object may be written (section 2 of NTCIP 1202): anything the
// controller does at once is control; a parameter belongs to the database,
// and some of those only change in a transaction.
const (
	status = iota
	control
	parameter
	parameterInTransaction
	message // of NTCIP 1211
	transact
)

const (
	devicesOID = "1.3.6.1.4.1.1206.4.2."
	ascOID     = devicesOID + "1."
	globalOID  = devicesOID + "6."
	scpOID     = devicesOID + "11."
)

type object = snmpsim.Object[*Controller]

type builder struct {
	version int
	objects []*object
}

func (b *builder) add(name, oid string, kind gosnmp.Asn1BER, get func(*Controller) any) *object {
	o := &object{Name: name, OID: snmpsim.ParseOID(oid), Kind: kind, Get: get}
	b.objects = append(b.objects, o)
	return o
}

func (b *builder) number(name, oid string, get func(*Controller) int) *object {
	return b.add(name, oid, gosnmp.Integer, func(c *Controller) any { return get(c) })
}

func (b *builder) constant(name, oid string, v int) {
	b.number(name, oid, func(*Controller) int { return v })
}

func (b *builder) bytes(name, oid string, get func(*Controller) []byte) *object {
	return b.add(name, oid, gosnmp.OctetString, func(c *Controller) any { return append([]byte{}, get(c)...) })
}

// limits lets an object be written within a range; bits in reserved must
// stay zero.
func limits(o *object, tag, low, high, reserved int, set func(*Controller, int)) {
	o.Tag = tag
	o.Check = func(_ *Controller, v any) gosnmp.SNMPError {
		if n := v.(int); n < low || n > high || n&reserved != 0 {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(c *Controller, v any) { set(c, v.(int)) }
}

// column is a parameter in a table of the database.
type column struct {
	name     string
	n        int
	low      int
	high     int
	tag      int
	reserved int
}

func (b *builder) table(prefix string, rows int, index func(row int) string, table func(*database) *table, columns ...column) {
	for _, k := range columns {
		for row := 1; row <= rows; row++ {
			at := index(row)
			o := b.number(k.name+"."+at, fmt.Sprintf("%s%d.%s", prefix, k.n, at), func(c *Controller) int { return table(c.db).at(row, k.n) })
			if k.tag != status {
				limits(o, k.tag, k.low, k.high, k.reserved, func(c *Controller, v int) { table(c.db).set(row, k.n, v) })
			}
		}
	}
}

// list is a parameter that is a string of phase or overlap numbers.
func (b *builder) list(name, prefix string, n, rows, highest, tag int, index func(row int) string, table func(*database) *table) {
	for row := 1; row <= rows; row++ {
		at := index(row)
		o := b.bytes(name+"."+at, fmt.Sprintf("%s%d.%s", prefix, n, at), func(c *Controller) []byte { return table(c.db).text(row, n) })
		o.Tag = tag
		o.Check = func(_ *Controller, v any) gosnmp.SNMPError {
			if list := v.([]byte); len(list) > 64 || slices.ContainsFunc(list, func(p byte) bool { return p < 1 || int(p) > highest }) {
				return gosnmp.BadValue
			}
			return gosnmp.NoError
		}
		o.Set = func(c *Controller, v any) { table(c.db).setText(row, n, v.([]byte)) }
	}
}

func (b *builder) single(name, oid string, i, low, high int) {
	limits(b.number(name, oid, func(c *Controller) int { return c.db.one(i) }), parameter, low, high, 0,
		func(c *Controller, v int) { c.db.single[i] = int32(v) })
}

func plain(row int) string { return fmt.Sprint(row) }

func pair(second int) func(int) string {
	return func(row int) string { return fmt.Sprintf("%d.%d", (row-1)/second+1, (row-1)%second+1) }
}

// mask puts the answers for eight items in a byte, the first in bit 0.
func mask(group int, is func(n int) bool) int {
	v := 0
	for i := range 8 {
		if is((group-1)*8 + i + 1) {
			v |= 1 << i
		}
	}
	return v
}

var (
	treeLock sync.Mutex
	trees    = map[[2]int]*snmpsim.Tree[*Controller]{}
)

// treeFor returns the objects of a controller of a version. Controllers
// share them, so that many fit in one process.
func treeFor(version int, priority bool) *snmpsim.Tree[*Controller] {
	treeLock.Lock()
	defer treeLock.Unlock()
	k := [2]int{version, 0}
	if priority {
		k[1] = 1
	}
	if trees[k] == nil {
		b := &builder{version: version}
		b.global()
		b.phases()
		b.detectors()
		b.unit()
		b.coordination()
		b.preempts()
		b.ringObjects()
		b.outputs()
		if priority {
			b.priority()
		}
		trees[k] = snmpsim.NewTree(b.objects)
	}
	return trees[k]
}

func (b *builder) phases() {
	at := ascOID + "1."
	phase := func(d *database) *table { return &d.phase }
	b.constant("maxPhases.0", at+"1.0", maxPhases)
	b.constant("maxPhaseGroups.0", at+"3.0", maxPhases/8)
	for p := 1; p <= maxPhases; p++ {
		b.constant(fmt.Sprintf("phaseNumber.%d", p), fmt.Sprintf("%s2.1.1.%d", at, p), p)
	}
	b.table(at+"2.1.", maxPhases, plain, phase,
		column{"phaseWalk", walk, 0, 255, parameter, 0},
		column{"phasePedestrianClear", pedClear, 0, 255, parameter, 0},
		column{"phaseMinimumGreen", minGreen, 0, 255, parameter, 0},
		column{"phasePassage", passage, 0, 255, parameter, 0},
		column{"phaseMaximum1", maximum1, 0, 255, parameter, 0},
		column{"phaseMaximum2", maximum2, 0, 255, parameter, 0},
		column{"phaseYellowChange", yellowChange, 0, 255, parameter, 0},
		column{"phaseRedClear", redClear, 0, 255, parameter, 0},
		column{"phaseRedRevert", redRevert, 0, 255, parameter, 0},
		column{"phaseAddedInitial", addedInitial, 0, 255, parameter, 0},
		column{"phaseMaximumInitial", maxInitial, 0, 255, parameter, 0},
		column{"phaseTimeBeforeReduction", beforeReduction, 0, 255, parameter, 0},
		column{"phaseCarsBeforeReduction", carsBefore, 0, 255, parameter, 0},
		column{"phaseTimeToReduce", timeToReduce, 0, 255, parameter, 0},
		column{"phaseReduceBy", reduceBy, 0, 255, parameter, 0},
		column{"phaseMinimumGap", minGap, 0, 255, parameter, 0},
		column{"phaseDynamicMaxLimit", dynamicLimit, 0, 255, parameter, 0},
		column{"phaseDynamicMaxStep", dynamicStep, 0, 255, parameter, 0},
		column{"phaseStartup", startup, 1, 6, parameterInTransaction, 0},
		column{"phaseOptions", options, 0, 65535, parameterInTransaction, 0},
		column{"phaseRing", ring, 0, maxRings, parameterInTransaction, 0})
	b.list("phaseConcurrency", at+"2.1.", concurrency, maxPhases, maxPhases, parameterInTransaction, plain, phase)

	for g := 1; g <= maxPhases/8; g++ {
		b.constant(fmt.Sprintf("phaseStatusGroupNumber.%d", g), fmt.Sprintf("%s4.1.1.%d", at, g), g)
		on := func(p int, step int) func(*Controller) bool {
			return func(c *Controller) bool { r := c.ringOf(p); return r != nil && r.step == step }
		}
		ped := func(c *Controller, p, step int) bool {
			r := c.ringOf(p)
			return r != nil && r.step == stepGreen && r.ped == step
		}
		for i, s := range []struct {
			name string
			is   func(c *Controller, p int) bool
		}{
			{"Reds", func(c *Controller, p int) bool {
				return c.db.enabled(p) && !on(p, stepGreen)(c) && !on(p, stepYellow)(c)
			}},
			{"Yellows", func(c *Controller, p int) bool { return on(p, stepYellow)(c) }},
			{"Greens", func(c *Controller, p int) bool { return on(p, stepGreen)(c) }},
			{"DontWalks", func(c *Controller, p int) bool {
				return c.db.enabled(p) && c.param(p, walk) > 0 && !ped(c, p, pedWalk) && !ped(c, p, pedClearing)
			}},
			{"PedClears", func(c *Controller, p int) bool { return ped(c, p, pedClearing) }},
			{"Walks", func(c *Controller, p int) bool { return ped(c, p, pedWalk) }},
			{"VehCalls", func(c *Controller, p int) bool {
				return c.flash == flashNone && c.db.enabled(p) && !c.green(p) && c.vehicleCall(p)
			}},
			{"PedCalls", func(c *Controller, p int) bool {
				return c.flash == flashNone && c.db.enabled(p) && !ped(c, p, pedWalk) && c.pedestrianCall(p)
			}},
			{"PhaseOns", func(c *Controller, p int) bool { return c.ringOf(p) != nil }},
			{"PhaseNexts", func(c *Controller, p int) bool {
				return slices.ContainsFunc(c.rings[:], func(r ringState) bool { return r.next == p })
			}},
		} {
			b.number(fmt.Sprintf("phaseStatusGroup%s.%d", s.name, g), fmt.Sprintf("%s4.1.%d.%d", at, i+2, g), func(c *Controller) int {
				return mask(g, func(p int) bool { return s.is(c, p) })
			})
		}
		b.constant(fmt.Sprintf("phaseControlGroupNumber.%d", g), fmt.Sprintf("%s5.1.1.%d", at, g), g)
		for i, name := range []string{"PhaseOmit", "PedOmit", "Hold", "ForceOff", "VehCall", "PedCall"} {
			b.control(fmt.Sprintf("phaseControlGroup%s.%d", name, g), fmt.Sprintf("%s5.1.%d.%d", at, i+2, g), 255, 0,
				func(k *controls) *int { return &k.phase[g-1][i+2] })
		}
	}
}

// control is an object by which a system steers the controller. Any write
// starts the backup timer anew.
func (b *builder) control(name, oid string, high, reserved int, value func(*controls) *int) {
	limits(b.number(name, oid, func(c *Controller) int { return *value(&c.control) }), control, 0, high, reserved, func(c *Controller, v int) {
		*value(&c.control) = v
		c.contact()
	})
}

func (c *Controller) contact() {
	c.control.contacted, c.control.backup, c.control.lastSet = true, false, c.ticks
}

func (b *builder) detectors() {
	at := ascOID + "2."
	b.constant("maxVehicleDetectors.0", at+"1.0", maxDetectors)
	for n := 1; n <= maxDetectors; n++ {
		b.constant(fmt.Sprintf("vehicleDetectorNumber.%d", n), fmt.Sprintf("%s2.1.1.%d", at, n), n)
		b.number(fmt.Sprintf("vehicleDetectorAlarms.%d", n), fmt.Sprintf("%s2.1.13.%d", at, n), func(c *Controller) int { return c.loops[n].alarms })
		b.number(fmt.Sprintf("vehicleDetectorReportedAlarms.%d", n), fmt.Sprintf("%s2.1.14.%d", at, n), func(c *Controller) int { return c.loops[n].reports })
		reset := b.number(fmt.Sprintf("vehicleDetectorReset.%d", n), fmt.Sprintf("%s2.1.15.%d", at, n), func(*Controller) int { return 0 })
		limits(reset, control, 0, 1, 0, func(c *Controller, v int) {
			if v == 1 {
				c.loops[n].alarms, c.loops[n].since, c.loops[n].minute = 0, 0, 0
			}
		})
	}
	b.table(at+"2.1.", maxDetectors, plain, func(d *database) *table { return &d.detector },
		column{"vehicleDetectorOptions", detOptions, 0, 255, parameter, 0},
		column{"vehicleDetectorCallPhase", detCallPhase, 0, maxPhases, parameter, 0},
		column{"vehicleDetectorSwitchPhase", detSwitch, 0, maxPhases, parameter, 0},
		column{"vehicleDetectorDelay", detDelay, 0, 65535, parameter, 0},
		column{"vehicleDetectorExtend", detExtend, 0, 255, parameter, 0},
		column{"vehicleDetectorQueueLimit", detQueueLimit, 0, 255, parameter, 0},
		column{"vehicleDetectorNoActivity", detNoActivity, 0, 255, parameter, 0},
		column{"vehicleDetectorMaxPresence", detMaxPresence, 0, 255, parameter, 0},
		column{"vehicleDetectorErraticCounts", detErratic, 0, 255, parameter, 0},
		column{"vehicleDetectorFailTime", detFailTime, 0, 255, parameter, 0})
	for _, o := range b.objects {
		if strings.HasPrefix(o.Name, "vehicleDetectorOptions.") {
			set := o.Set
			o.Set = func(c *Controller, v any) {
				if n := v.(int); n&detYellowLock != 0 {
					v = n &^ detRedLock
				}
				set(c, v)
			}
		}
	}
	b.constant("maxVehicleDetectorStatusGroups.0", at+"3.0", maxDetectors/8)
	for g := 1; g <= maxDetectors/8; g++ {
		b.constant(fmt.Sprintf("vehicleDetectorStatusGroupNumber.%d", g), fmt.Sprintf("%s4.1.1.%d", at, g), g)
		b.number(fmt.Sprintf("vehicleDetectorStatusGroupActive.%d", g), fmt.Sprintf("%s4.1.2.%d", at, g), func(c *Controller) int {
			return mask(g, func(n int) bool { return c.loops[n].active })
		})
		b.number(fmt.Sprintf("vehicleDetectorStatusGroupAlarms.%d", g), fmt.Sprintf("%s4.1.3.%d", at, g), func(c *Controller) int {
			return mask(g, func(n int) bool { return c.loops[n].failed() })
		})
	}
	b.number("volumeOccupancySequence.0", at+"5.1.0", func(c *Controller) int { return c.volume.sequence })
	b.single("volumeOccupancyPeriod.0", at+"5.2.0", volumePeriod, 0, 255)
	b.number("activeVolumeOccupancyDetectors.0", at+"5.3.0", (*Controller).counting)
	for n := 1; n <= maxDetectors; n++ {
		b.number(fmt.Sprintf("detectorVolume.%d", n), fmt.Sprintf("%s5.4.1.1.%d", at, n), func(c *Controller) int { return c.volume.volume[n] })
		b.number(fmt.Sprintf("detectorOccupancy.%d", n), fmt.Sprintf("%s5.4.1.2.%d", at, n), func(c *Controller) int { return c.volume.occupancy[n] })
	}
	b.constant("maxPedestrianDetectors.0", at+"6.0", maxPedDetectors)
	for n := 1; n <= maxPedDetectors; n++ {
		b.constant(fmt.Sprintf("pedestrianDetectorNumber.%d", n), fmt.Sprintf("%s7.1.1.%d", at, n), n)
		b.number(fmt.Sprintf("pedestrianDetectorAlarms.%d", n), fmt.Sprintf("%s7.1.6.%d", at, n), func(c *Controller) int { return c.buttons[n].alarms })
	}
	b.table(at+"7.1.", maxPedDetectors, plain, func(d *database) *table { return &d.pedDetector },
		column{"pedestrianDetectorCallPhase", 2, 0, maxPhases, parameter, 0},
		column{"pedestrianDetectorNoActivity", 3, 0, 255, parameter, 0},
		column{"pedestrianDetectorMaxPresence", 4, 0, 255, parameter, 0},
		column{"pedestrianDetectorErraticCounts", 5, 0, 255, parameter, 0})
}

func flags(on ...bool) int {
	v := 0
	for i, x := range on {
		if x {
			v |= 1 << i
		}
	}
	return v
}

func (b *builder) unit() {
	at := ascOID + "3."
	b.single("unitStartUpFlash.0", at+"1.0", startUpFlash, 0, 255)
	b.single("unitAutoPedestrianClear.0", at+"2.0", autoPedClear, 1, 2)
	b.single("unitBackupTime.0", at+"3.0", backupTime, 0, 65535)
	b.single("unitRedRevert.0", at+"4.0", unitRedRevert, 0, 255)
	b.number("unitControlStatus.0", at+"5.0", func(c *Controller) int { return c.plan.source })
	b.number("unitFlashStatus.0", at+"6.0", func(c *Controller) int { return c.flash })
	b.number("unitAlarmStatus2.0", at+"7.0", func(c *Controller) int {
		v := flags(c.restarted, c.inputs.lowBattery, c.portFailed, false, c.inputs.stopTime, c.plan.transitioning)
		c.restarted = false // it has been read
		return v
	})
	b.number("unitAlarmStatus1.0", at+"8.0", func(c *Controller) int {
		return flags(c.plan.running > 0 && c.overdue(), false, false, c.plan.running == 0 && c.overdue(),
			c.flash == flashMMU, c.flash == flashLocal, c.localFree(), c.plan.running > 0)
	})
	b.number("shortAlarmStatus.0", at+"9.0", func(c *Controller) int {
		late := c.plan.wanted < patternFree && c.plan.since > 3*10*max(60, c.plan.cycle) && (c.plan.running != c.plan.wanted || c.plan.transitioning)
		v := flags(c.preempted(), c.inputs.localFlash || c.inputs.mmuFlash, c.cycleZero, c.localFree(), late, c.anyFailed(),
			c.inputs.alarms != 0, c.inputs.stopTime)
		c.cycleZero = false
		return v
	})
	b.control("unitControl.0", at+"10.0", 255, 3, func(k *controls) *int { return &k.unit })
	b.constant("maxAlarmGroups.0", at+"11.0", 1)
	b.constant("alarmGroupNumber.1", at+"12.1.1.1", 1)
	b.number("alarmGroupState.1", at+"12.1.2.1", func(c *Controller) int { return c.inputs.alarms })
	b.constant("maxSpecialFunctionOutputs.0", at+"13.0", maxSpecial)
	for n := 1; n <= maxSpecial; n++ {
		b.constant(fmt.Sprintf("specialFunctionOutputNumber.%d", n), fmt.Sprintf("%s14.1.1.%d", at, n), n)
		is := func(c *Controller) int { return flags(c.control.special[n] != 0 || c.control.specialTime&bit(n) != 0) }
		if b.version == 1 {
			o := b.number(fmt.Sprintf("specialFunctionOutputState.%d", n), fmt.Sprintf("%s14.1.2.%d", at, n), is)
			limits(o, control, 0, 1, 0, func(c *Controller, v int) { c.control.special[n] = v; c.contact() })
			continue
		}
		b.control(fmt.Sprintf("specialFunctionOutputControl.%d", n), fmt.Sprintf("%s14.1.3.%d", at, n), 1, 0,
			func(k *controls) *int { return &k.special[n] })
		b.number(fmt.Sprintf("specialFunctionOutputStatus.%d", n), fmt.Sprintf("%s14.1.4.%d", at, n), is)
	}
}

// localFree tells whether the controller itself, not a command, keeps
// coordination from running.
func (c *Controller) localFree() bool {
	return c.plan.running == 0 && c.plan.wanted < patternFree && c.flash != flashStartup
}

func (c *Controller) preempted() bool {
	for n := 1; n <= maxPreempts; n++ {
		if c.preemptInput(n) {
			return true
		}
	}
	return c.pre.current > 0
}

func (b *builder) coordination() {
	at := ascOID + "4."
	pattern := func(d *database) *table { return &d.pattern }
	b.single("coordOperationalMode.0", at+"1.0", operationalMode, 0, 255)
	b.single("coordCorrectionMode.0", at+"2.0", correctionMode, 2, 4)
	b.single("coordMaximumMode.0", at+"3.0", maximumMode, 2, 4)
	b.single("coordForceMode.0", at+"4.0", forceMode, 2, 3)
	b.constant("maxPatterns.0", at+"5.0", maxPatterns)
	b.constant("patternTableType.0", at+"6.0", 2)
	for n := 1; n <= maxPatterns; n++ {
		b.constant(fmt.Sprintf("patternNumber.%d", n), fmt.Sprintf("%s7.1.1.%d", at, n), n)
	}
	split := column{"patternSplitNumber", patSplit, 1, maxSplits, parameter, 0}
	if b.version > 1 {
		split.tag = status
	}
	b.table(at+"7.1.", maxPatterns, plain, pattern,
		column{"patternCycleTime", patCycle, 0, 255, parameter, 0},
		column{"patternOffsetTime", patOffset, 0, 255, parameter, 0},
		split,
		column{"patternSequenceNumber", patSequence, 1, maxSequences, parameter, 0})
	b.constant("maxSplits.0", at+"8.0", maxSplits)
	of := pair(maxPhases)
	for row := 1; row <= maxSplits*maxPhases; row++ {
		b.constant("splitNumber."+of(row), at+"9.1.1."+of(row), (row-1)/maxPhases+1)
		b.constant("splitPhase."+of(row), at+"9.1.2."+of(row), (row-1)%maxPhases+1)
	}
	b.table(at+"9.1.", maxSplits*maxPhases, of, func(d *database) *table { return &d.split },
		column{"splitTime", splitTime, 0, 255, parameter, 0},
		column{"splitMode", splitMode, 2, 7, parameter, 0},
		column{"splitCoordPhase", splitCoord, 0, 1, parameter, 0})
	b.number("coordPatternStatus.0", at+"10.0", func(c *Controller) int {
		switch {
		case c.flash == flashAutomatic:
			return patternFlash
		case c.plan.running > 0:
			return c.plan.running
		}
		return patternFree
	})
	b.number("localFreeStatus.0", at+"11.0", func(c *Controller) int { return max(1, c.plan.freeWhy) })
	b.number("coordCycleStatus.0", at+"12.0", func(c *Controller) int {
		if c.plan.running == 0 {
			return 0
		}
		return c.plan.cycle - int(c.plan.pos)
	})
	b.number("coordSyncStatus.0", at+"13.0", func(c *Controller) int {
		if c.plan.running == 0 {
			return 0
		}
		return int(c.systemPosition())
	})
	b.control("systemPatternControl.0", at+"14.0", 255, 0, func(k *controls) *int { return &k.pattern })
	sync := b.number("systemSyncControl.0", at+"15.0", func(c *Controller) int { return c.control.sync })
	limits(sync, control, 0, 255, 0, func(c *Controller, v int) {
		c.control.sync, c.control.syncAt = v, c.ticks
		c.contact()
	})

	at = ascOID + "5."
	b.single("timebaseAscPatternSync.0", at+"1.0", patternSync, 0, 65535)
	b.constant("maxTimebaseAscActions.0", at+"2.0", maxActions)
	for n := 1; n <= maxActions; n++ {
		b.constant(fmt.Sprintf("timebaseAscActionNumber.%d", n), fmt.Sprintf("%s3.1.1.%d", at, n), n)
	}
	b.table(at+"3.1.", maxActions, plain, func(d *database) *table { return &d.action },
		column{"timebaseAscPattern", actPattern, 0, 255, parameter, 0},
		column{"timebaseAscAuxillaryFunction", actAuxiliary, 0, 255, parameter, 0xf0},
		column{"timebaseAscSpecialFunction", actSpecial, 0, 255, parameter, 0})
	b.number("timebaseAscActionStatus.0", at+"4.0", func(c *Controller) int { return c.plan.action })
}

func (b *builder) preempts() {
	at := ascOID + "6."
	preempt := func(d *database) *table { return &d.preempt }
	b.constant("maxPreempts.0", at+"1.0", maxPreempts)
	for n := 1; n <= maxPreempts; n++ {
		b.constant(fmt.Sprintf("preemptNumber.%d", n), fmt.Sprintf("%s2.1.1.%d", at, n), n)
		b.number(fmt.Sprintf("preemptState.%d", n), fmt.Sprintf("%s2.1.16.%d", at, n), func(c *Controller) int { return c.pre.state(c, n) })
		b.constant(fmt.Sprintf("preemptControlNumber.%d", n), fmt.Sprintf("%s3.1.1.%d", at, n), n)
		b.control(fmt.Sprintf("preemptControlState.%d", n), fmt.Sprintf("%s3.1.2.%d", at, n), 1, 0, func(k *controls) *int { return &k.preempt[n] })
	}
	b.table(at+"2.1.", maxPreempts, plain, preempt,
		// Bit 3, to flash during the dwell, is optional; this one can't.
		column{"preemptControl", preControl, 0, 255, parameter, 0xf8},
		column{"preemptLink", preLink, 0, maxPreempts, parameter, 0},
		column{"preemptDelay", preDelay, 0, 600, parameter, 0},
		column{"preemptMinimumDuration", preMinDuration, 0, 65535, parameter, 0},
		column{"preemptMinimumGreen", preMinGreen, 0, 255, parameter, 0},
		column{"preemptMinimumWalk", preMinWalk, 0, 255, parameter, 0},
		column{"preemptEnterPedClear", prePedClear, 0, 255, parameter, 0},
		column{"preemptTrackGreen", preTrackGreen, 0, 255, parameter, 0},
		column{"preemptDwellGreen", preDwellGreen, 1, 255, parameter, 0},
		column{"preemptMaximumPresence", preMaxPresence, 0, 65535, parameter, 0})
	list := func(name string, n, highest int) {
		b.list(name, at+"2.1.", n, maxPreempts, highest, parameterInTransaction, plain, preempt)
	}
	list("preemptTrackPhase", preTrackPhase, maxPhases)
	list("preemptDwellPhase", preDwellPhase, maxPhases)
	list("preemptDwellPed", preDwellPed, maxPhases)
	list("preemptExitPhase", preExitPhase, maxPhases)
	if b.version == 1 {
		return
	}
	list("preemptTrackOverlap", preTrackOverlap, maxOverlaps)
	list("preemptDwellOverlap", preDwellOverlap, maxOverlaps)
	list("preemptCyclingPhase", preCyclePhase, maxPhases)
	list("preemptCyclingPed", preCyclePed, maxPhases)
	list("preemptCyclingOverlap", preCycleOverlap, maxOverlaps)
	b.table(at+"2.1.", maxPreempts, plain, preempt,
		column{"preemptEnterYellowChange", preEnterYellow, 0, 255, parameter, 0},
		column{"preemptEnterRedClear", preEnterRed, 0, 255, parameter, 0},
		column{"preemptTrackYellowChange", preTrackYellow, 0, 255, parameter, 0},
		column{"preemptTrackRedClear", preTrackRed, 0, 255, parameter, 0})
}

func (b *builder) ringObjects() {
	at := ascOID + "7."
	b.constant("maxRings.0", at+"1.0", maxRings)
	b.constant("maxSequences.0", at+"2.0", maxSequences)
	of := pair(maxRings)
	for row := 1; row <= maxSequences*maxRings; row++ {
		b.constant("sequenceNumber."+of(row), at+"3.1.1."+of(row), (row-1)/maxRings+1)
		b.constant("sequenceRingNumber."+of(row), at+"3.1.2."+of(row), (row-1)%maxRings+1)
	}
	b.list("sequenceData", at+"3.1.", 3, maxSequences*maxRings, maxPhases, parameterInTransaction, of, func(d *database) *table { return &d.sequence })
	b.constant("maxRingControlGroups.0", at+"4.0", 1)
	b.constant("ringControlGroupNumber.1", at+"5.1.1.1", 1)
	for i, name := range []string{"StopTime", "ForceOff", "Max2", "MaxInhibit", "PedRecycle", "RedRest", "OmitRedClear"} {
		b.control("ringControlGroup"+name+".1", fmt.Sprintf("%s5.1.%d.1", at, i+2), 255, 0, func(k *controls) *int { return &k.ring[i+2] })
	}
	if b.version > 1 {
		for r := range maxRings {
			b.number(fmt.Sprintf("ringStatus.%d", r+1), fmt.Sprintf("%s6.1.1.%d", at, r+1), func(c *Controller) int { return c.ringStatus(r) })
		}
	}
}

// lights tells which of red, yellow and green a channel shows.
func (c *Controller) lights(n int) (red, yellow, green bool) {
	source, kind, flash := c.db.channel.at(n, chanSource), c.db.channel.at(n, chanType), c.db.channel.at(n, chanFlash)
	if source == 0 || kind < 2 {
		return
	}
	if c.flash != flashNone {
		lit := c.flashing() != (flash&(1<<3) != 0)
		return lit && flash&(1<<2) != 0, lit && flash&(1<<1) != 0, false
	}
	color := stepRed
	switch {
	case kind == 4 && source <= maxOverlaps:
		if len(c.db.overlap.text(source, ovIncluded)) == 0 {
			return
		}
		color = c.overlaps[source].color
	case kind == 4 || source > maxPhases || !c.db.enabled(source):
		return
	default:
		g := c.ringOf(source)
		if kind == 3 {
			switch {
			case c.param(source, walk) == 0:
				return
			case g != nil && g.step == stepGreen && g.ped == pedWalk:
				return false, false, true
			case g != nil && g.step == stepGreen && g.ped == pedClearing:
				return c.flashing(), false, false
			}
			return true, false, false
		}
		if g != nil {
			color = g.step
		}
	}
	return color != stepGreen && color != stepYellow, color == stepYellow, color == stepGreen
}

func (b *builder) outputs() {
	at := ascOID + "8."
	b.constant("maxChannels.0", at+"1.0", maxChannels)
	for n := 1; n <= maxChannels; n++ {
		b.constant(fmt.Sprintf("channelNumber.%d", n), fmt.Sprintf("%s2.1.1.%d", at, n), n)
	}
	b.table(at+"2.1.", maxChannels, plain, func(d *database) *table { return &d.channel },
		column{"channelControlSource", chanSource, 0, maxPhases, parameter, 0},
		column{"channelControlType", chanType, 1, 4, parameter, 0},
		column{"channelFlash", chanFlash, 0, 255, parameter, 0xf1},
		column{"channelDim", chanDim, 0, 255, parameter, 0xf0})
	for _, o := range b.objects {
		if strings.HasPrefix(o.Name, "channelFlash.") {
			set := o.Set
			o.Set = func(c *Controller, v any) {
				if n := v.(int); n&(1<<2) != 0 {
					v = n &^ (1 << 1) // red goes before yellow
				}
				set(c, v)
			}
		}
	}
	b.constant("maxChannelStatusGroups.0", at+"3.0", maxChannels/8)
	b.lamps("channel", at+"4.1.", maxChannels, (*Controller).lights)

	at = ascOID + "9."
	overlap := func(d *database) *table { return &d.overlap }
	b.constant("maxOverlaps.0", at+"1.0", maxOverlaps)
	for n := 1; n <= maxOverlaps; n++ {
		b.constant(fmt.Sprintf("overlapNumber.%d", n), fmt.Sprintf("%s2.1.1.%d", at, n), n)
		// The type follows from whether there are modifier phases.
		kind := b.number(fmt.Sprintf("overlapType.%d", n), fmt.Sprintf("%s2.1.2.%d", at, n), func(c *Controller) int {
			if len(c.db.overlap.text(n, ovModifier)) > 0 {
				return 3
			}
			return 2
		})
		if b.version == 1 {
			limits(kind, parameter, 2, 3, 0, func(c *Controller, v int) {
				if v == 2 {
					c.db.overlap.setText(n, ovModifier, nil)
				}
			})
		}
	}
	b.list("overlapIncludedPhases", at+"2.1.", ovIncluded, maxOverlaps, maxPhases, parameterInTransaction, plain, overlap)
	b.list("overlapModifierPhases", at+"2.1.", ovModifier, maxOverlaps, maxPhases, parameterInTransaction, plain, overlap)
	b.table(at+"2.1.", maxOverlaps, plain, overlap,
		column{"overlapTrailGreen", ovTrailGreen, 0, 255, parameter, 0},
		column{"overlapTrailYellow", ovTrailYellow, 0, 255, parameter, 0},
		column{"overlapTrailRed", ovTrailRed, 0, 255, parameter, 0})
	b.constant("maxOverlapStatusGroups.0", at+"3.0", maxOverlaps/8)
	b.lamps("overlap", at+"4.1.", maxOverlaps, func(c *Controller, n int) (bool, bool, bool) {
		if len(c.db.overlap.text(n, ovIncluded)) == 0 {
			return false, false, false
		}
		color := c.overlaps[n].color
		if c.flash != flashNone {
			color = stepRed
		}
		return color != stepGreen && color != stepYellow, color == stepYellow, color == stepGreen
	})

	at = ascOID + "10."
	b.constant("maxPort1Addresses.0", at+"1.0", maxPort1)
	for n := 1; n <= maxPort1; n++ {
		b.constant(fmt.Sprintf("port1Number.%d", n), fmt.Sprintf("%s2.1.1.%d", at, n), n)
		b.number(fmt.Sprintf("port1Status.%d", n), fmt.Sprintf("%s2.1.4.%d", at, n), func(c *Controller) int {
			switch {
			case c.db.port1.at(n, 2) == 0:
				return 1
			case c.portFailed && n == 9:
				return 3
			}
			return 2
		})
		b.number(fmt.Sprintf("port1FaultFrame.%d", n), fmt.Sprintf("%s2.1.5.%d", at, n), func(c *Controller) int {
			if c.portFailed && n == 9 {
				return 20 // a detector rack
			}
			return 0
		})
	}
	b.table(at+"2.1.", maxPort1, plain, func(d *database) *table { return &d.port1 },
		column{"port1DevicePresent", 2, 0, 1, parameter, 0},
		column{"port1Frame40Enable", 3, 0, 1, parameter, 0})
}

func (b *builder) lamps(name, prefix string, count int, lights func(*Controller, int) (red, yellow, green bool)) {
	for g := 1; g <= count/8; g++ {
		b.constant(fmt.Sprintf("%sStatusGroupNumber.%d", name, g), fmt.Sprintf("%s1.%d", prefix, g), g)
		for i, color := range []string{"Reds", "Yellows", "Greens"} {
			b.number(fmt.Sprintf("%sStatusGroup%s.%d", name, color, g), fmt.Sprintf("%s%d.%d", prefix, i+2, g), func(c *Controller) int {
				return mask(g, func(n int) bool {
					r, y, gr := lights(c, n)
					return [3]bool{r, y, gr}[i]
				})
			})
		}
	}
}

func (b *builder) priority() {
	at := scpOID + "1."
	requested := func(i int) func(*Controller) *request {
		return func(c *Controller) *request { return &c.prio.requests[i-1] }
	}
	for i := 1; i <= maxRequests; i++ {
		q := requested(i)
		put := func(name string, column int, get func(c *Controller, q *request) int) {
			b.number(fmt.Sprintf("%s.%d", name, i), fmt.Sprintf("%s1.1.%d.%d", at, column, i), func(c *Controller) int { return get(c, q(c)) })
		}
		or := func(v, none int) int {
			if v == 0 {
				return none
			}
			return v
		}
		b.constant(fmt.Sprintf("priorityRequestEntryNumber.%d", i), fmt.Sprintf("%s1.1.1.%d", at, i), i)
		put("priorityRequestID", 2, func(_ *Controller, q *request) int { return or(q.id, 1) })
		b.bytes(fmt.Sprintf("priorityRequestVehicleID.%d", i), fmt.Sprintf("%s1.1.3.%d", at, i), func(c *Controller) []byte {
			if v := q(c).vehicle; v != "" {
				return []byte(v)
			}
			return []byte(noVehicle)
		})
		put("priorityRequestVehicleClassType", 4, func(_ *Controller, q *request) int { return or(q.class, 10) })
		put("priorityRequestVehicleClassLevel", 5, func(_ *Controller, q *request) int { return or(q.level, 10) })
		put("priorityRequestServiceStrategyNumber", 6, func(_ *Controller, q *request) int { return q.strategy })
		put("priorityRequestTimeOfServiceDesired", 7, func(_ *Controller, q *request) int { return or(q.arrive, 1) })
		put("priorityRequestTimeOfEstimatedDeparture", 8, func(_ *Controller, q *request) int { return or(q.depart, 1) })
		put("priorityRequestStatusInPRS", 9, func(_ *Controller, q *request) int { return or(q.status, reqIdle) })
		time := func(c *Controller, q *request, after int) int {
			if q.status <= reqIdle {
				return 0
			}
			return c.globalTime(q.received) + after
		}
		put("priorityRequestTimeOfMessage", 10, func(c *Controller, q *request) int { return time(c, q, 0) })
		put("priorityRequestTimeToLive", 11, func(c *Controller, q *request) int { return time(c, q, c.db.one(timeToLive)) })
		put("priorityRequestTimeOfServiceDesiredInPRS", 12, func(c *Controller, q *request) int { return time(c, q, q.arrive) })
		put("priorityRequestTimeOfEstimatedDepartureInPRS", 13, func(c *Controller, q *request) int { return time(c, q, q.depart) })
		if b.version > 1 {
			put("priorityRequestTimeOfRequest", 14, func(_ *Controller, q *request) int { return q.asked })
		}

		co := scpOID + "3.2.1."
		b.constant(fmt.Sprintf("priorityStrategyRequestNumber.%d", i), fmt.Sprintf("%s1.%d", co, i), i)
		for k, s := range []struct {
			name string
			get  func(c *Controller, q *request) int
		}{
			{"priorityStrategyRequested", func(_ *Controller, q *request) int { return q.strategy }},
			{"priorityStrategyRequestedTimeOfServiceDesired", func(c *Controller, q *request) int { return time(c, q, q.arrive) }},
			{"priorityStrategyRequestedTimeOfEstimatedDeparture", func(c *Controller, q *request) int { return time(c, q, q.depart) }},
			{"priorityStrategyRequestStatusInCO", func(_ *Controller, q *request) int { return or(q.status, reqIdle) }},
		} {
			b.number(fmt.Sprintf("%s.%d", s.name, i), fmt.Sprintf("%s%d.%d", co, k+2, i), func(c *Controller) int { return s.get(c, q(c)) })
		}
	}
	b.constant("prsBusy.0", at+"2.0", 0)
	b.number("priorityRequestTimeToLiveValue.0", at+"3.0", func(c *Controller) int { return c.db.one(timeToLive) })
	b.add("priorityRequestReserviceTimer.0", at+"4.0", gosnmp.Gauge32, func(c *Controller) any { return uint(c.prio.reservice / 10) })
	for i := range 10 {
		b.number(fmt.Sprintf("priorityRequestReserviceClass%dTime.0", i+1), fmt.Sprintf("%s%d.0", at, i+5), func(c *Controller) int { return c.db.one(reservice + i) })
	}

	at = scpOID + "2."
	send := func(name string, n, kind, size int) {
		o := b.add(name+".0", fmt.Sprintf("%s%d.0", at, n), gosnmp.OctetString, nil)
		o.Tag = message
		o.Check = func(_ *Controller, v any) gosnmp.SNMPError {
			if len(v.([]byte)) != size {
				return gosnmp.BadValue
			}
			if _, ok := parseRequest(v.([]byte)); !ok {
				return gosnmp.BadValue
			}
			return gosnmp.NoError
		}
	}
	send("prgPriorityRequest", 1, msgRequest, 25)
	send("prgPriorityUpdate", 2, msgUpdate, 25)
	send("prgPriorityStatusControl", 3, msgStatusControl, 21)
	b.bytes("prgPriorityStatusBuffer.0", at+"4.0", func(c *Controller) []byte {
		// The standard gives this 23 bytes, but lists fields for 22.
		q := c.prio.buffer
		if q == nil || q.id == 0 {
			q = &request{vehicle: noVehicle, id: 1, class: 10, level: 10, status: reqIdle}
		}
		out := append([]byte{byte(q.id)}, q.vehicle...)
		return append(out, byte(q.class), byte(q.level), byte(q.strategy), byte(q.status))
	})
	send("prgPriorityCancel", 5, msgCancel, 21)
	send("prgPriorityClear", 6, msgClear, 21)
	if b.version > 1 {
		send("prgPriorityRequestAbsolute", 8, msgRequest, 29)
		send("prgPriorityUpdateAbsolute", 9, msgUpdate, 29)
	}
	program := b.bytes("prsProgramData.0", at+"7.0", func(c *Controller) []byte {
		out := binary.BigEndian.AppendUint16(nil, uint16(c.db.one(timeToLive)))
		for i := range 10 {
			out = binary.BigEndian.AppendUint16(out, uint16(c.db.one(reservice+i)))
		}
		return out // 22 bytes, where the standard says 23
	})
	program.Tag = parameter
	program.Check = func(_ *Controller, v any) gosnmp.SNMPError {
		if len(v.([]byte)) != 22 {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	program.Set = func(c *Controller, v any) {
		word := func(i int) int32 { return int32(binary.BigEndian.Uint16(v.([]byte)[2*i:])) }
		c.db.single[timeToLive] = word(0)
		for i := range 10 {
			c.db.single[reservice+i] = word(i + 1)
		}
	}

	at = scpOID + "3."
	b.constant("maxStrategyRequestsToConsider.0", at+"1.0", maxRequests)
	b.constant("coBusy.0", at+"3.0", 0)
	b.constant("priorityStrategiesMax.0", at+"4.0", maxStrategies)
	for i, s := range strategies {
		b.constant(fmt.Sprintf("priorityStrategyNumber.%d", i+1), fmt.Sprintf("%s5.1.1.%d", at, i+1), i+1)
		b.bytes(fmt.Sprintf("priorityStrategyServicePhases.%d", i+1), fmt.Sprintf("%s5.1.2.%d", at, i+1), func(*Controller) []byte { return s.phases })
		b.bytes(fmt.Sprintf("priorityStrategyPhaseOmits.%d", i+1), fmt.Sprintf("%s5.1.3.%d", at, i+1), func(*Controller) []byte { return s.omits })
		b.bytes(fmt.Sprintf("priorityStrategyPedOmits.%d", i+1), fmt.Sprintf("%s5.1.4.%d", at, i+1), func(*Controller) []byte { return s.pedOmits })
		b.bytes(fmt.Sprintf("priorityStrategyDescription.%d", i+1), fmt.Sprintf("%s5.1.5.%d", at, i+1), func(*Controller) []byte { return []byte(s.text) })
	}
	b.table(at+"6.1.", maxSplits*maxPhases, pair(maxPhases), func(d *database) *table { return &d.split1211 },
		column{name: "priorityStrategyMaximumReductionTime", n: 1}, column{name: "priorityStrategyMaximumExtensionTime", n: 2})
	b.single("priorityStrategyDefaultCoordPattern.0", at+"7.0", defaultPattern, 1, 253)
}

// enumerations names the values of objects, for the log.
var enumerations = map[string][]string{
	"unitControlStatus":          {"", "other", "systemControl", "systemStandby", "backupMode", "manual", "timebase", "interconnect", "interconnectBackup"},
	"unitFlashStatus":            {"", "other", "notFlash", "automatic", "localManual", "faultMonitor", "mmu", "startup", "preempt"},
	"localFreeStatus":            {"", "other", "notFree", "commandFree", "transitionFree", "inputFree", "coordFree", "badPlan", "badCycleTime", "splitOverrun", "invalidOffset", "failed"},
	"preemptState":               {"", "other", "notActive", "notActiveWithCall", "entryStarted", "trackService", "dwell", "linkActive", "exitStarted", "maxPresence"},
	"dbCreateTransaction":        {"", "normal", "transaction", "verify", "", "", "done"},
	"coordCorrectionMode":        {"", "other", "dwell", "shortway", "addOnly"},
	"coordForceMode":             {"", "other", "floating", "fixed"},
	"splitMode":                  {"", "other", "none", "minimumVehicleRecall", "maximumVehicleRecall", "pedestrianRecall", "maximumVehicleAndPedestrianRecall", "phaseOmitted"},
	"priorityRequestStatusInPRS": {"", "idleNotValid", "readyQueued", "readyOverridden", "activeProcessing", "activeCancel", "activeOverride", "activeNotOverridden", "closedCanceled", "reserviceError", "closedTimeToLiveError", "closedTimerError", "closedStrategyError", "closedCompleted", "activeAdjustNotNeeded", "closedFlash"},
}
