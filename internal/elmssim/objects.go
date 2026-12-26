package elmssim

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

// Where the standards live.
const (
	devices = "1.3.6.1.4.1.1206.4.2"
	elms    = devices + ".13"
	global  = devices + ".6"
	system  = "1.3.6.1.2.1.1"
)

// What the standard gives for a reading that is missing or in error.
const (
	noVolts  = 660001
	noAmps   = 10000001
	noPower  = 1000000001
	noFactor = 101
)

func (c *Controller) build() {
	t := &c.tree
	c.system(t)
	c.global(t)
	c.schedule(t)
	for _, l := range c.luminaires {
		c.luminaire(t, l)
	}
	c.electrical(t, elms+".3.1.1", "electricalservice", &c.service.unit, &c.service.hours, c.service.power(c))
	c.serviceOnly(t)
	for _, k := range c.circuits {
		k := k
		c.electrical(t, elms+".4.1.1", "branchcircuit", &k.unit, &k.hours, func() float64 { return k.power })
		c.circuitOnly(t, k)
	}
	c.zoneTables(t)
	c.sensors(t)
	t.Sort()
}

func (s *service) power(c *Controller) func() float64 {
	return func() float64 {
		sum := 0.0
		for _, k := range c.circuits {
			sum += k.power
		}
		return sum
	}
}

func (c *Controller) system(t *simagent.Tree) {
	t.Text(system+".1.0", "sysDescr", "SignalsMesh simulated lighting controller, NTCIP 1213 version "+c.cfg.Version)
	t.Add(system+".2.0", "sysObjectID", gosnmp.ObjectIdentifier, func() any { return "." + elms })
	t.Add(system+".3.0", "sysUpTime", gosnmp.TimeTicks, func() any { return uint32(c.now().Sub(c.started) / (10 * time.Millisecond)) })
	t.String(system+".4.0", "sysContact", &c.contact, 0, 255)
	t.String(system+".5.0", "sysName", &c.cfg.Name, 0, 255)
	t.String(system+".6.0", "sysLocation", &c.site, 0, 255)
	t.Constant(system+".7.0", "sysServices", 72)
}

// global is what NTCIP 1201 adds: identity, clock and schedule.
func (c *Controller) global(t *simagent.Tree) {
	g := global + ".1"
	t.Constant(g+".2.0", "globalMaxModules", 1)
	t.Constant(g+".3.1.1.1", "moduleNumber.1", 1)
	t.Add(g+".3.1.2.1", "moduleDeviceNode.1", gosnmp.ObjectIdentifier, func() any { return "." + elms })
	t.Text(g+".3.1.3.1", "moduleMake.1", "SignalsMesh")
	t.Text(g+".3.1.4.1", "moduleModel.1", "smlight "+c.cfg.Lamp)
	t.Text(g+".3.1.5.1", "moduleVersion.1", c.cfg.Version)
	t.Constant(g+".3.1.6.1", "moduleType.1", 3) // software

	p := &c.plan
	// Whatever changes the time or the schedule has it gone through again.
	again := func(o *simagent.Object) {
		set := o.Set
		o.Set = func(v any) { set(v); c.followed = time.Time{} }
	}
	clock := t.Counter(global+".3.1.0", "globalTime", func() uint32 { return uint32(c.now().Add(p.offset).Unix()) })
	clock.Check = func(any) gosnmp.SNMPError { return gosnmp.NoError }
	clock.Set = func(v any) { p.offset = time.Unix(int64(v.(uint32)), 0).Sub(c.now()) }
	again(clock)
	again(t.Variable(global+".3.2.0", "globalDaylightSaving", &p.daylightSaving, 2, 3))
	again(t.Variable(global+".3.4.0", "globalLocalTimeDifferential", &p.zone, -43200, 43200))
	b := global + ".3.3"
	t.Constant(b+".1.0", "maxTimeBaseScheduleEntries", len(p.entries))
	for i := range p.entries {
		e, n := &p.entries[i], strconv.Itoa(i+1)
		t.Constant(b+".2.1.1."+n, "timeBaseScheduleNumber."+n, i+1)
		again(t.Variable(b+".2.1.2."+n, "timeBaseScheduleMonth."+n, &e.month, 0, 65535))
		again(t.Variable(b+".2.1.3."+n, "timeBaseScheduleDay."+n, &e.day, 0, 255))
		// Day 31 is bit 31, which an SNMP integer shows as a negative number.
		again(t.Variable(b+".2.1.4."+n, "timeBaseScheduleDate."+n, &e.date, -1<<31, 1<<31-1))
		again(t.Variable(b+".2.1.5."+n, "timeBaseScheduleDayPlan."+n, &e.plan, 0, len(p.plans)))
	}
	t.Constant(b+".3.0", "maxDayPlans", len(p.plans))
	t.Constant(b+".4.0", "maxDayPlanEvents", len(p.plans[0]))
	row := simagent.ParseOID(elms + ".1.2.1.1")
	for i := range p.plans {
		for j := range p.plans[i] {
			e, n := &p.plans[i][j], fmt.Sprintf("%d.%d", i+1, j+1)
			t.Constant(b+".5.1.1."+n, "dayPlanNumber."+n, i+1)
			t.Constant(b+".5.1.2."+n, "dayPlanEventNumber."+n, j+1)
			again(t.Variable(b+".5.1.3."+n, "dayPlanHour."+n, &e.hour, 0, 23))
			again(t.Variable(b+".5.1.4."+n, "dayPlanMinute."+n, &e.minute, 0, 59))
			o := t.Add(b+".5.1.5."+n, "dayPlanActionNumberOID."+n, gosnmp.ObjectIdentifier, func() any {
				if e.action == 0 {
					return ".0.0"
				}
				return simagent.FormatOID(append(slices.Clone(row), uint32(e.action)))
			})
			// It must point to scheduleActionIndex of a row.
			read := func(v any) (int, bool) {
				oid := simagent.ParseOID(v.(string))
				if slices.Equal(oid, []uint32{0, 0}) {
					return 0, true
				}
				last := len(oid) - 1
				n := int(oid[last])
				return n, slices.Equal(oid[:last], row) && n >= 1 && n <= len(p.actions)
			}
			o.Check = func(v any) gosnmp.SNMPError {
				if _, ok := read(v); !ok {
					return gosnmp.GenErr
				}
				return gosnmp.NoError
			}
			o.Set = func(v any) { e.action, _ = read(v) }
			again(o)
		}
	}
	t.Integer(b+".6.0", "dayPlanStatus", func() int {
		if n := p.entry(c.local(c.now())); n > 0 {
			return p.entries[n-1].plan
		}
		return 0
	})
	t.Integer(b+".7.0", "timeBaseScheduleTableStatus", func() int { return p.entry(c.local(c.now())) })
}

func (c *Controller) schedule(t *simagent.Tree) {
	p := &c.plan
	t.Constant(elms+".1.1.0", "elmsScheduleActionNumEntries", len(p.actions))
	last, kinds, highest := actionAstronomical, kindZone, 255
	switch c.cfg.Version {
	case "3":
		last, highest = actionAdaptive, 65535
	case draft:
		last = actionNone
	}
	for i := range p.actions {
		a, n := &p.actions[i], strconv.Itoa(i+1)
		e := elms + ".1.2.1."
		if a.what == 0 {
			*a = action{what: actionNone, kind: kindLuminaire, number: 1}
		}
		t.Constant(e+"1."+n, "scheduleActionIndex."+n, i+1)
		for _, o := range []*simagent.Object{
			t.Variable(e+"2."+n, "scheduleAction."+n, &a.what, 1, last),
			t.Variable(e+"3."+n, "scheduleActionType."+n, &a.kind, 1, kinds),
			t.Variable(e+"4."+n, "scheduleActionNumber."+n, &a.number, 1, highest),
			t.Variable(e+"5."+n, "scheduleActionParameter."+n, &a.level, 0, 255),
			t.Variable(e+"6."+n, "scheduleActionParameter2."+n, &a.zone, 0, 65535),
		} {
			set := o.Set
			o.Set = func(v any) { set(v); c.followed = time.Time{} }
		}
	}
}

// columns puts objects in the row of a table. In the draft, the columns
// from cut on are one further, and those after last are missing.
type columns struct {
	c           *Controller
	t           *simagent.Tree
	entry, name string
	index       int
	cut, last   int
}

func (r columns) at(col int, name string) (oid, full string) {
	if r.c.cfg.Version == draft && col >= r.cut {
		col++
	}
	return fmt.Sprintf("%s.%d.%d", r.entry, col, r.index), fmt.Sprintf("%s%s.%d", r.name, name, r.index)
}

// has says whether this version has a column.
func (r columns) has(col int) bool { return r.c.cfg.Version != draft || col <= r.last }

func (r columns) variable(col int, name string, p *int, low, high int, u *unit) {
	oid, full := r.at(col, name)
	o := r.t.Variable(oid, full, p, low, high)
	if u == nil || u.kind != kindZone {
		return
	}
	// What a zone is set to goes for its members too.
	field := func(m *unit) *int {
		return map[string]*int{"Mode": &m.mode, "SwitchModeTime": &m.modeTime, "LightThreshold": &m.threshold, "HoldInterval": &m.hold,
			"LightHysteresis": &m.hysteresis, "DelayInterval": &m.delay, "DimLevel": &m.dim, "DimWarmUpInterval": &m.warmUp, "PhotocellIndex": &m.photocell}[name]
	}
	set := o.Set
	o.Set = func(v any) {
		set(v)
		for _, m := range u.members {
			if q := field(m); q != nil {
				*q = *p
			}
		}
	}
}

func (r columns) integer(col int, name string, get func() int) *simagent.Object {
	oid, full := r.at(col, name)
	return r.t.Integer(oid, full, get)
}

func (r columns) text(col int, name string, p *string, writable bool) {
	oid, full := r.at(col, name)
	if o := r.t.String(oid, full, p, 0, 64); !writable {
		o.Check = nil
	}
}

func (r columns) modes(col int, u *unit) {
	last := modeAstronomical
	switch {
	case r.c.cfg.Version == "3":
		last = modeAdaptive
	case r.c.cfg.Version == "2" && u.kind == kindCircuit:
		last = modePhotocell
	}
	r.variable(col, "Mode", &u.mode, 1, last, u)
	last = map[string]int{"2": noSchedule, "3": adaptive, draft: timedOff}[r.c.cfg.Version]
	oid, full := r.at(col+1, "SwitchMode")
	r.t.Integer(oid, full, func() int { return u.switchMode }).Ranged(1, last, func(n int) { r.c.override(u, n) })
}

// lighting is the columns for going by the light and dimming, which follow
// each other in every table.
func (r columns) lighting(col int, u *unit) {
	r.variable(col, "LightThreshold", &u.threshold, 0, 100000, u)
	r.variable(col+1, "HoldInterval", &u.hold, 0, 1000, u)
	r.variable(col+2, "LightHysteresis", &u.hysteresis, 0, 10000, u)
	r.variable(col+3, "DelayInterval", &u.delay, 0, 1000, u)
	r.variable(col+4, "DimLevel", &u.dim, 0, 100, u)
	r.variable(col+5, "DimWarmUpInterval", &u.warmUp, 0, 1000, u)
}

func onOff(on bool) int {
	if on {
		return 1
	}
	return 2
}

// Values of a condition.
const (
	fine    = 1
	fault   = 2
	unknown = 3
	tripped = 4
)

func condition(bad bool) int {
	if bad {
		return fault
	}
	return fine
}

func (c *Controller) luminaire(t *simagent.Tree, l *luminaire) {
	r := columns{c, t, elms + ".2.1.1", "luminaire", l.index, 5, 26}
	// known is a reading that needs the link to the lamp.
	known := func(missing int, get func() int) func() int {
		return func() int {
			if l.cut {
				return missing
			}
			return get()
		}
	}
	lampCond, burnCond := "LampCond", "LampBurnCond"
	if c.cfg.Version == "3" {
		lampCond, burnCond = "Cond", "BurnCond"
	}
	r.integer(1, "Index", func() int { return l.index })
	r.text(2, "Location", &l.location, true)
	r.modes(3, &l.unit)
	r.integer(5, "SwitchState", func() int { return onOff(l.on) })
	r.integer(6, lampCond, known(5, func() int {
		switch {
		case l.cycling && l.on:
			if l.level > 0 {
				return 3
			}
			return 4
		case l.failed || l.ballast || l.starter:
			return fault
		}
		return fine
	}))
	r.integer(7, burnCond, known(unknown, func() int { return onOff(l.level > 0) }))
	r.integer(8, "PoleCond", known(unknown, func() int { return condition(l.tilt) }))
	r.integer(9, "Temp", known(1501, func() int { return int(l.temperature * 10) }))
	counter := func(col int, name string, p *float64) *simagent.Object {
		oid, full := r.at(col, name)
		return t.Counter(oid, full, func() uint32 { return uint32(*p) })
	}
	counter(10, "MonthlyBurnTime", &l.month)
	r.variable(11, "MonthlyExpectedBurnTime", &l.monthly, 1, 4, nil)
	total := counter(12, "TotalBurnTime", &l.total)
	total.Check = func(any) gosnmp.SNMPError { return gosnmp.NoError }
	total.Set = func(v any) { l.total = float64(v.(uint32)) }
	r.variable(13, "LocationProfile", &l.profile, 1, 4, nil)
	r.lighting(14, &l.unit)
	r.integer(20, "Voltage", known(noVolts, func() int {
		if !c.live(l.circuit) {
			return 0
		}
		return 240000
	}))
	r.integer(21, "Current", known(noAmps, func() int { return int(c.draws(l) / 240 * 1000) }))
	r.integer(22, "BallastCond", known(unknown, func() int { return condition(l.ballast) }))
	r.integer(23, "StarterStatus", known(unknown, func() int { return condition(l.starter) }))
	r.variable(24, "SwitchModeTime", &l.modeTime, 0, 65535, nil)
	r.text(25, "PoleIdentifier", &l.pole, true)
	r.variable(26, "StaggerInterval", &l.stagger, 0, 255, nil)
	if !r.has(27) {
		return
	}
	r.integer(27, "Energy", known(noPower, func() int { return int(l.energy) })).Ranged(-1000000000, noPower, func(n int) { l.energy = float64(n) })
	r.integer(28, "CycleCount", func() int { return l.cycles })
	r.text(29, "DisplayName", &l.name, false)
	r.integer(30, "PrimaryCommStrength", known(16, func() int { return 9 + l.index%5 }))
	r.integer(31, "SecondaryCommStrength", known(16, func() int { return 7 + l.index%4 }))
	r.variable(32, "RampTime", &l.ramp, 0, 65535, nil)
	if c.cfg.Version == "2" {
		return
	}
	r.variable(33, "PhotocellIndex", &l.photocell, 0, 8, nil)
	source, driver := 3, "Simulated LED driver, 240 V"
	if c.cfg.Lamp == "hps" {
		source, driver = 2, "Simulated magnetic ballast, 240 V"
	}
	r.integer(34, "LightSourceType", func() int { return source })
	r.variable(35, "Wattage", &l.watts, 0, 65535, nil)
	r.variable(36, "SupplyVoltage", &l.supply, 0, 65535, nil)
	oid, full := r.at(37, "BallastDriverDescription")
	t.Text(oid, full, driver)
	r.integer(38, "CommProtocol", func() int { return 3 })
	r.text(39, "UnitsOfReading", &l.units, true)
	r.variable(40, "spectraloutput", &l.spectrum, 0, 10001, nil)
}

// electrical is the first 24 columns of services and circuits.
func (c *Controller) electrical(t *simagent.Tree, entry, name string, u *unit, hours *float64, power func() float64) {
	r := columns{c, t, entry, name, u.index, 4, 1000}
	dead := func() bool { return !u.on }
	r.integer(1, "Index", func() int { return u.index })
	r.variable(2, "LocationProfile", &u.profile, 1, 4, nil)
	r.text(3, "Location", &u.location, true)
	r.text(4, "PoleIdentifier", &u.pole, true)
	r.modes(5, u)
	r.variable(7, "SwitchModeTime", &u.modeTime, 0, 65535, nil)
	r.integer(8, "OpHours", func() int { return int(*hours) }).Ranged(0, 65535, func(n int) { *hours = float64(n) })
	r.integer(9, "OpCond", func() int { return condition(c.troubled(u)) })
	// A single phase of 240 V.
	for i, phases := range []string{"AB", "BC", "CA", "AN", "BN", "CN"} {
		r.integer(10+i, "Voltage"+phases, func() int { return volts(phases, dead()) })
	}
	r.integer(16, "Current", func() int { return int(power() / 240 * 1000) })
	r.integer(17, "Power", func() int { return int(power() * 1000) })
	r.lighting(18, u)
	r.integer(24, "GroundFaultCond", func() int { return condition(c.leaks(u)) })
}

func volts(phases string, dead bool) int {
	switch {
	case phases != "AN":
		return noVolts
	case dead:
		return 0
	}
	return 240000
}

func (c *Controller) leaks(u *unit) bool {
	return u.kind == kindCircuit && c.circuits[u.index-1].leaks()
}

func (k *circuit) leaks() bool { return k.groundDetector == 1 && k.leakage > k.leakageLimit }

func (c *Controller) troubled(u *unit) bool {
	if u.kind == kindService {
		return c.service.trip
	}
	k := c.circuits[u.index-1]
	return k.trip || k.arc || k.leaks()
}

func breaker(trip bool) int {
	if trip {
		return tripped
	}
	return fine
}

func (c *Controller) serviceOnly(t *simagent.Tree) {
	s := &c.service
	r := columns{c, t, elms + ".3.1.1", "electricalservice", s.index, 4, 28}
	r.integer(25, "MainBreakerCond", func() int { return breaker(s.trip) })
	r.integer(26, "ArcFaultCond", func() int { return fine })
	r.variable(27, "StaggerInterval", &s.stagger, 0, 255, nil)
	r.integer(28, "SwitchState", func() int { return onOff(s.on) })
	if c.cfg.Version == "3" {
		r.variable(29, "PhotocellIndex", &s.photocell, 0, 8, nil)
		r.text(30, "UnitsOfReading", &s.units, true)
	}
}

func (c *Controller) circuitOnly(t *simagent.Tree, k *circuit) {
	r := columns{c, t, elms + ".4.1.1", "branchcircuit", k.index, 4, 41}
	r.integer(25, "GroundFaultLeakageCurrent", func() int { return k.leakage })
	r.variable(26, "GroundFaultLeakageCurrentThreshold", &k.leakageLimit, 0, 100001, nil)
	r.variable(27, "GroundFaultDetectorSwitchState", &k.groundDetector, 1, 2, nil)
	r.integer(28, "BreakerCondition", func() int { return breaker(k.trip) })
	r.integer(29, "ArcFaultCond", func() int { return condition(k.arc && k.arcDetector == 1) })
	r.variable(30, "ArcFaultDetectorSwitchState", &k.arcDetector, 1, 2, nil)
	r.integer(31, "PowerMeterCond", func() int { return fine })
	metered := func(missing int, get func() int) func() int {
		return func() int {
			if k.meter == 2 {
				return missing
			}
			return get()
		}
	}
	amps := func() int { return int(k.power / 240 * 1000) }
	r.integer(32, "PowerMeterCurrent", metered(100001, amps))
	for i, phases := range []string{"AB", "BC", "CA", "AN", "BN", "CN"} {
		r.integer(33+i, "PowerMeterVoltage"+phases, metered(noVolts, func() int { return volts(phases, !k.on) }))
	}
	r.variable(39, "PowerMeterSwitchState", &k.meter, 1, 2, nil)
	r.variable(40, "StaggerInterval", &k.stagger, 0, 255, nil)
	r.integer(41, "SwitchState", func() int { return onOff(k.on) })
	if !r.has(42) {
		return
	}
	factor, power := func() int { return 95 }, func() int { return int(k.power * 1000) }
	never := func(n int) func() int { return func() int { return n } }
	r.integer(42, "PowerFactor", metered(noFactor, factor))
	r.integer(43, "PowerLineFequency", metered(1001, func() int { return 600 })) // as the standard spells it
	r.integer(44, "RealPowerA", metered(noPower, power))
	r.integer(45, "RealPowerB", never(noPower))
	r.integer(46, "RealPowerC", never(noPower))
	// Zero is all that can be written, and clears both.
	clear := func(int) { k.energy = 0 }
	r.integer(47, "EnergySum", metered(noPower, func() int { return int(k.energy) })).Ranged(0, 0, clear)
	r.integer(48, "EnergyPosSum", metered(noPower, func() int { return int(k.energy) })).Ranged(0, 0, clear)
	r.integer(49, "EnergySumNR", metered(noPower, func() int { return int(k.energyForever) }))
	r.integer(50, "EnergyPosSumNR", metered(noPower, func() int { return int(k.energyForever) }))
	r.integer(51, "PowerFactorA", metered(noFactor, factor))
	r.integer(52, "PowerFactorB", never(noFactor))
	r.integer(53, "PowerFactorC", never(noFactor))
	r.integer(54, "CurrentA", metered(noAmps, amps))
	r.integer(55, "CurrentB", never(noAmps))
	r.integer(56, "CurrentC", never(noAmps))
	r.integer(57, "PowerCountFailure", never(0))
	r.integer(58, "AverageVoltage", never(noVolts)) // between phases, of which there is one
	r.integer(59, "PeakLeakageCurrent", func() int { return k.peak }).Ranged(0, 0, func(int) { k.peak = k.leakage })
	r.integer(60, "ValleyLeakageCurrent", func() int { return k.valley }).Ranged(0, 0, func(int) { k.valley = k.leakage })
	r.text(61, "DisplayName", &k.name, false)
	if c.cfg.Version == "3" {
		r.variable(62, "PhotocellIndex", &k.photocell, 0, 8, nil)
		r.text(63, "UnitsOfReading", &k.units, true)
	}
}

func (c *Controller) zoneTables(t *simagent.Tree) {
	for _, z := range c.zones {
		r := columns{c, t, elms + ".5.1.1", "zone", z.index, 4, 13}
		r.integer(1, "Index", func() int { return z.index })
		r.variable(2, "LocationProfile", &z.profile, 1, 4, nil)
		r.text(3, "Location", &z.location, true)
		if c.cfg.Version == draft {
			t.Constant(fmt.Sprintf("%s.4.%d", r.entry, z.index), fmt.Sprintf("zoneID.%d", z.index), z.index)
		}
		r.modes(4, z)
		r.variable(6, "SwitchModeTime", &z.modeTime, 0, 65535, z)
		r.lighting(7, z)
		r.text(13, "FunctionalProfile", &z.name, true)
		if c.cfg.Version == "3" {
			r.variable(14, "PhotocellIndex", &z.photocell, 0, 8, z)
			r.text(15, "UnitsOfReading", &z.units, true)
		}
	}
	if c.cfg.Version == draft {
		return // its table doesn't say which zone a device is in
	}
	t.Variable(elms+".8.1.0", "elmsMaxNumZonesPerDevice", &c.limits[0], 0, 65535)
	t.Variable(elms+".8.2.0", "elmsMaxNumDevicesPerZone", &c.limits[1], 0, 65535)
	for len(c.assigned) < 2*len(c.luminaires) { // room for more
		c.assigned = append(c.assigned, member{0, kindLuminaire, 0})
	}
	kinds := kindService
	if c.cfg.Version == "3" {
		kinds = 5
	}
	for i := range c.assigned {
		m, n := &c.assigned[i], strconv.Itoa(i+1)
		e := elms + ".9.1.1."
		t.Constant(e+"1."+n, "elmsZoneLogicalDeviceIDIndex."+n, i+1)
		for _, o := range []*simagent.Object{
			t.Variable(e+"2."+n, "elmsZoneLogicalDeviceIDZoneID."+n, &m.zone, 0, 65535),
			t.Variable(e+"3."+n, "elmsZoneLogicalDeviceIDDeviceType."+n, &m.kind, 1, kinds),
			t.Variable(e+"4."+n, "elmsZoneLogicalDeviceIDDeviceID."+n, &m.id, 0, 65535),
		} {
			set := o.Set
			o.Set = func(v any) { set(v); c.assign() }
		}
	}
}

// sensors is the photocell and, in version 3, the astronomical clock.
func (c *Controller) sensors(t *simagent.Tree) {
	if c.cfg.Version == draft {
		return
	}
	p := elms + ".10"
	state := func() int {
		switch {
		case c.noSensor:
			return 3
		case c.light(c.now()) <= 20:
			return 2
		}
		return 1
	}
	t.Integer(p+".1.0", "photocellState", state)
	t.Octets(p+".2.0", "photocellDisplayName", func() []byte { return []byte(c.sensor) })
	if c.cfg.Version == "2" {
		return
	}
	t.Constant(p+".3.1.1.1", "photocellIndex.1", 1)
	t.Integer(p+".3.1.2.1", "photocellState2.1", state)
	t.String(p+".3.1.3.1", "photocellDisplayName2.1", &c.sensor, 0, 255)
	t.Integer(p+".3.1.4.1", "photocellReading.1", func() int { return min(c.light(c.now()), 100000) })
	t.Variable(p+".3.1.5.1", "photocellReverseOperation.1", &c.reverse, 1, 2)
	t.String(p+".3.1.6.1", "photocellUnitsOfReading.1", &c.units, 0, 64)

	d, plan := elms+".11", &c.plan
	angle := func(oid, name string, p *float64, limit float64) {
		t.Octets(oid, name, func() []byte { return binary.BigEndian.AppendUint32(nil, uint32(int32(*p*1e7))) }).
			Sized(4, 4, func(b []byte) { *p = float64(int32(binary.BigEndian.Uint32(b))) / 1e7 }).
			Also(func(v any) gosnmp.SNMPError {
				if x := float64(int32(binary.BigEndian.Uint32(v.([]byte)))) / 1e7; x < -limit || x > limit {
					return gosnmp.BadValue
				}
				return gosnmp.NoError
			})
	}
	angle(d+".1.0", "deviceLatitude", &plan.latitude, 90)
	angle(d+".2.0", "deviceLongitude", &plan.longitude, 180)
	t.Octets(d+".3.0", "deviceDate", func() []byte { return []byte(c.local(c.now()).Format("20060102")) }).
		Sized(8, 8, func(b []byte) {
			day, _ := time.Parse("20060102", string(b))
			at := c.local(c.now())
			today := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
			plan.offset += day.Sub(today)
			c.followed = time.Time{}
		}).
		Also(func(v any) gosnmp.SNMPError {
			if _, err := time.Parse("20060102", string(v.([]byte))); err != nil {
				return gosnmp.BadValue
			}
			return gosnmp.NoError
		})
	for i, name := range []string{"deviceSunriseTime", "deviceSunsetTime"} {
		set := []*string{&plan.sunrise, &plan.sunset}[i]
		t.Octets(fmt.Sprintf("%s.%d.0", d, i+4), name, func() []byte {
			up, down := plan.rises(c.now())
			s := []int{up, down}[i]
			return fmt.Appendf(nil, "%02d:%02d:%02d", s/3600, s/60%60, s%60)
		}).Sized(8, 8, func(b []byte) { *set = string(b) }).
			Also(func(v any) gosnmp.SNMPError {
				if _, ok := seconds(string(v.([]byte))); !ok {
					return gosnmp.BadValue
				}
				return gosnmp.NoError
			})
	}
}

func enumerations(version string) map[string][]string {
	modes := []string{"", "twentyFourHr", "photocell", "astronomical", "adaptive"}
	if version == draft {
		modes = []string{"", "24hr", "day", "night"}
	}
	ways := []string{"", "permanentOn", "permanentOff", "schedule", "transitoryOn", "transitoryOff", "timedOn", "timedOff", "none", "adaptive"}
	states, conditions := []string{"", "on", "off", "noDataComm"}, []string{"", "ok", "fault", "noDataComm", "trip"}
	lamp := []string{"", "ok", "noOp", "cyclingOn", "cyclingOff", "noDataComm"}
	out := map[string][]string{"luminaireCond": lamp, "luminaireLampCond": lamp, "luminaireBurnCond": states, "luminaireLampBurnCond": states,
		"luminairePoleCond": {"", "ok", "tilt", "noDataComm"}, "luminaireBallastCond": conditions, "luminaireStarterStatus": conditions,
		"branchcircuitBreakerCondition": conditions, "electricalserviceMainBreakerCond": conditions,
		"scheduleAction":     {"", "dim", "photo-control", "on", "off", "non-schedule", "astronomical-control", "adaptive"},
		"scheduleActionType": {"", "luminaire", "branchCircuit", "electricalService", "zone"},
		"photocellState":     {"", "day", "night", "noDataComm"}, "photocellState2": {"", "day", "night", "noDataComm"}}
	for _, k := range []string{"luminaire", "branchcircuit", "electricalservice", "zone"} {
		out[k+"Mode"], out[k+"SwitchMode"], out[k+"SwitchState"] = modes, ways, states
		out[k+"OpCond"], out[k+"GroundFaultCond"], out[k+"ArcFaultCond"] = conditions, conditions, conditions
	}
	return out
}
