package ascsim

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// The states of dbCreateTransaction.
const (
	txNormal      = 1
	txTransaction = 2
	txVerify      = 3
	txDone        = 6
)

type change = snmpsim.Change[*Controller]

// transaction is a set of changes to the parameters that count together or
// not at all (section 2.3.1 of NTCIP 1201).
type transaction struct {
	state    int
	owner    string // the community that began it
	id       int
	changes  []change
	checked  *database // with the changes, once they are in order
	verified bool
	error    string
}

// global adds the objects of NTCIP 1201 that controllers have.
func (b *builder) global() {
	at := globalOID + "1."
	b.number("globalSetIDParameter.0", at+"1.0", func(c *Controller) int { return (1202 + 251*c.dbMakeID) % 65536 })
	b.constant("globalMaxModules.0", at+"2.0", 2)
	for i, m := range [][3]string{{"SignalsMesh", "Simulated signal controller", "1"}, {"SignalsMesh", "smsignal", "1"}} {
		row := i + 1
		b.constant(fmt.Sprintf("moduleNumber.%d", row), fmt.Sprintf("%s3.1.1.%d", at, row), row)
		b.add(fmt.Sprintf("moduleDeviceNode.%d", row), fmt.Sprintf("%s3.1.2.%d", at, row), gosnmp.ObjectIdentifier, func(*Controller) any { return ".1.3.6.1.4.1.1206.4.2.1" })
		for k, name := range []string{"moduleMake", "moduleModel", "moduleVersion"} {
			b.bytes(fmt.Sprintf("%s.%d", name, row), fmt.Sprintf("%s3.1.%d.%d", at, k+3, row), func(*Controller) []byte { return []byte(m[k]) })
		}
		b.constant(fmt.Sprintf("moduleType.%d", row), fmt.Sprintf("%s3.1.6.%d", at, row), row+1)
	}
	if b.version > 1 {
		b.bytes("controllerBaseStandards.0", at+"4.0", func(*Controller) []byte {
			return []byte("NTCIP 1201 v02; NTCIP 1202 v02; NTCIP 1211 v02")
		})
	}

	at = globalOID + "2."
	create := b.number("dbCreateTransaction.0", at+"1.0", func(c *Controller) int { return c.tx.state })
	limits(create, transact, 1, 3, 0, nil)
	b.constant("dbErrorType.0", at+"2.0", 7)
	b.add("dbErrorID.0", at+"3.0", gosnmp.ObjectIdentifier, func(*Controller) any { return ".0.0" })
	limits(b.number("dbTransactionID.0", at+"4.0", func(c *Controller) int { return c.tx.id }), control, 0, 255, 0,
		func(c *Controller, v int) { c.tx.id = v })
	b.number("dbMakeID.0", at+"5.0", func(c *Controller) int { return c.dbMakeID })
	b.number("dbVerifyStatus.0", at+"6.0", func(c *Controller) int {
		v := 1
		if c.tx.verified {
			v = 2
			if c.tx.checked != nil {
				v = 3
			}
		}
		return v - (2 - b.version) // counted from 0 in the first edition
	})
	b.bytes("dbVerifyError.0", at+"7.0", func(c *Controller) []byte { return []byte(c.tx.error) })

	at = globalOID + "3."
	clock := b.add("globalTime.0", at+"1.0", gosnmp.Counter32, func(c *Controller) any { return uint32(c.now().Unix()) })
	clock.Tag = control
	clock.Check = func(*Controller, any) gosnmp.SNMPError { return gosnmp.NoError }
	clock.Set = func(c *Controller, v any) {
		c.clock += time.Unix(int64(v.(uint32)), 0).Sub(c.now().Truncate(100 * time.Millisecond))
	}
	last := 4
	if b.version == 1 {
		last = 3 // the United States or none
	}
	b.single("globalDaylightSaving.0", at+"2.0", daylightSaving, 2, last)
	limits(b.number("globalLocalTimeDifferential.0", at+"4.0", func(c *Controller) int {
		return int(c.local().Sub(c.now().UTC()) / time.Second)
	}), parameter, -43200, 43200, 0, func(c *Controller, v int) {
		c.db.single[standardZone] = int32(v)
		if c.summer(c.local()) {
			c.db.single[standardZone] -= 3600
		}
	})
	if b.version > 1 {
		b.single("controllerStandardTimeZone.0", at+"5.0", standardZone, -43200, 43200)
		b.add("controllerLocalTime.0", at+"6.0", gosnmp.Counter32, func(c *Controller) any { return uint32(c.local().Unix()) })
	}

	at += "3."
	b.constant("maxTimeBaseScheduleEntries.0", at+"1.0", maxSchedules)
	schedule := func(d *database) *table { return &d.schedule }
	for row := 1; row <= maxSchedules; row++ {
		b.constant(fmt.Sprintf("timeBaseScheduleNumber.%d", row), fmt.Sprintf("%s2.1.1.%d", at, row), row)
	}
	b.table(at+"2.1.", maxSchedules, plain, schedule,
		column{"timeBaseScheduleMonth", scheduleMonth, 0, 65535, parameter, 0},
		column{"timeBaseScheduleDay", scheduleDay, 0, 255, parameter, 0},
		column{"timeBaseScheduleDayPlan", schedulePlan, 0, maxDayPlans, parameter, 0})
	for row := 1; row <= maxSchedules; row++ {
		o := b.number(fmt.Sprintf("timeBaseScheduleDate.%d", row), fmt.Sprintf("%s2.1.%d.%d", at, scheduleDate, row), func(c *Controller) int {
			// All 32 bits are in use, but an SNMP integer has a sign, so
			// that day 31 makes it negative.
			return c.db.schedule.at(row, scheduleDate)
		})
		limits(o, parameter, -1<<31, 1<<32-1, 0, func(c *Controller, v int) { c.db.schedule.set(row, scheduleDate, v) })
	}
	b.constant("maxDayPlans.0", at+"3.0", maxDayPlans)
	b.constant("maxDayPlanEvents.0", at+"4.0", maxDayEvents)
	of := pair(maxDayEvents)
	for row := 1; row <= maxDayPlans*maxDayEvents; row++ {
		b.constant("dayPlanNumber."+of(row), at+"5.1.1."+of(row), (row-1)/maxDayEvents+1)
		b.constant("dayPlanEventNumber."+of(row), at+"5.1.2."+of(row), (row-1)%maxDayEvents+1)
		o := b.add("dayPlanActionNumberOID."+of(row), at+"5.1.5."+of(row), gosnmp.ObjectIdentifier, func(c *Controller) any {
			return string(c.db.dayPlan.text(row, eventAction))
		})
		o.Tag = parameter
		o.Check = func(_ *Controller, v any) gosnmp.SNMPError {
			oid := "." + strings.Trim(v.(string), ".")
			if n, ok := strings.CutPrefix(oid, actionOID+"."); ok {
				if k, err := strconv.Atoi(n); err == nil && k >= 1 && k <= maxActions {
					return gosnmp.NoError
				}
			}
			if oid == ".0.0" {
				return gosnmp.NoError
			}
			return gosnmp.BadValue
		}
		o.Set = func(c *Controller, v any) {
			c.db.dayPlan.setText(row, eventAction, []byte("."+strings.Trim(v.(string), ".")))
		}
	}
	b.table(at+"5.1.", maxDayPlans*maxDayEvents, of, func(d *database) *table { return &d.dayPlan },
		column{"dayPlanHour", eventHour, 0, 23, parameter, 0},
		column{"dayPlanMinute", eventMinute, 0, 59, parameter, 0})
	b.number("dayPlanStatus.0", at+"6.0", func(c *Controller) int { _, plan := c.scheduled(c.local()); return plan })
	if b.version > 1 {
		b.number("timeBaseScheduleTableStatus.0", at+"7.0", func(c *Controller) int { n, _ := c.scheduled(c.local()); return n })
	}
}

// commit carries out the writes of one request.
func (c *Controller) commit(changes []change, community string) (int, gosnmp.SNMPError) {
	x := &c.tx
	first := slices.IndexFunc(changes, func(k change) bool { return k.Object.Tag == parameter || k.Object.Tag == parameterInTransaction })
	if i := slices.IndexFunc(changes, func(k change) bool { return k.Object.Tag == transact }); i >= 0 {
		if first >= 0 {
			return i, gosnmp.GenErr // one thing at a time
		}
		if x.state != txNormal && community != x.owner {
			return -1, gosnmp.GenErr
		}
		if !c.move(changes[i].Value.(int), community) {
			return i, gosnmp.BadValue
		}
	}
	if first >= 0 {
		switch {
		case x.state == txNormal:
			if i := slices.IndexFunc(changes, func(k change) bool { return k.Object.Tag == parameterInTransaction }); i >= 0 {
				return i, gosnmp.GenErr
			}
		case x.state != txTransaction || community != x.owner:
			return -1, gosnmp.GenErr
		}
	}
	if len(changes) > 1 && slices.ContainsFunc(changes, func(k change) bool { return k.Object.Tag == message }) {
		return -1, gosnmp.GenErr
	}
	changed := false
	for i, k := range changes {
		switch k.Object.Tag {
		case transact:
		case message:
			if code := c.receive(k.Object.Name, k.Value.([]byte)); code != gosnmp.NoError {
				return i, code
			}
		case parameter, parameterInTransaction:
			if x.state == txTransaction {
				x.changes = append(x.changes, k)
				continue
			}
			k.Object.Set(c, k.Value)
			changed = true
		default:
			k.Object.Set(c, k.Value)
		}
	}
	if changed {
		c.changed()
	}
	return 0, gosnmp.NoError
}

func (c *Controller) receive(name string, b []byte) gosnmp.SNMPError {
	q, _ := parseRequest(b)
	q.received = c.ticks
	if q.asked > 0 {
		// Count from when it was sent, within reason.
		q.received = min(c.ticks, max(c.ticks-600, c.ticks+10*(q.asked-c.globalTime(c.ticks))))
	}
	kind := map[string]int{"prgPriorityRequest.0": msgRequest, "prgPriorityRequestAbsolute.0": msgRequest, "prgPriorityUpdate.0": msgUpdate,
		"prgPriorityUpdateAbsolute.0": msgUpdate, "prgPriorityStatusControl.0": msgStatusControl, "prgPriorityCancel.0": msgCancel, "prgPriorityClear.0": msgClear}
	return c.message(kind[name], q)
}

// changed follows a change to the parameters.
func (c *Controller) changed() {
	c.dbMakeID = (c.dbMakeID + 1) % 256
	sequence := 1
	if c.plan.running > 0 {
		sequence = c.plan.sequence
	}
	c.arrange(sequence)
}

// move takes the transaction to another state, if the standard allows.
func (c *Controller) move(to int, community string) bool {
	x := &c.tx
	switch {
	case x.state == txNormal && to == txTransaction || x.state == txDone && to == txTransaction:
		if x.state == txNormal {
			x.owner, x.changes = community, nil
		}
		x.state, x.verified, x.checked, x.error = txTransaction, false, nil, ""
	case x.state == txTransaction && to == txNormal:
		*x = transaction{state: txNormal, id: x.id}
	case x.state == txTransaction && to == txVerify:
		// Checking takes no time here, so it is done at once.
		current := c.db
		c.db = current.clone()
		for _, k := range x.changes {
			k.Object.Set(c, k.Value)
		}
		x.checked, x.error = c.db, c.db.check(c.cfg.Version)
		if c.db = current; x.error != "" {
			x.checked = nil
		} else {
			x.error = "NO VERIFICATION ERROR"
		}
		x.state, x.verified = txDone, true
	case x.state == txDone && to == txNormal:
		if x.checked != nil {
			c.db = x.checked
			c.replaced()
		}
		*x = transaction{state: txNormal, id: x.id, verified: x.verified, checked: x.checked, error: x.error}
	default:
		return false
	}
	return true
}

// replaced puts a new database to work. Phases that it no longer has, or
// that can't stay on together, make the controller start over.
func (c *Controller) replaced() {
	c.changed()
	for r, g := range c.rings {
		gone := func(p int) bool { return p > 0 && (!c.db.enabled(p) || c.db.phase.at(p, ring) != r+1) }
		clash := slices.ContainsFunc(c.rings[r+1:], func(o ringState) bool {
			return g.phase > 0 && o.phase > 0 && !c.concurrent(g.phase, o.phase)
		})
		if gone(g.phase) || gone(g.next) || clash {
			if c.flash == flashNone {
				c.flash, c.restart = flashStartup, max(30, c.db.one(startUpFlash)*10)
				c.rings, c.pre = [maxRings]ringState{}, preemptor{}
			}
			return
		}
	}
	for r := range c.rings {
		if n := c.rings[r].next; n > 0 {
			c.group = c.groupOf(n)
		}
	}
}

// check is the consistency check of Annex B. It returns the first fault,
// or nothing.
func (d *database) check(version int) string {
	concurrent := func(p, q int) bool { return slices.Contains(d.phase.text(p, concurrency), byte(q)) }
	together := func(list []byte, what string) string {
		for i, a := range list {
			p := int(a)
			if !d.enabled(p) {
				return what + " DISABLE FAULT"
			}
			for _, b := range list[:i] {
				q := int(b)
				if d.phase.at(p, ring) == d.phase.at(q, ring) {
					return what + " RING FAULT"
				}
				if !concurrent(p, q) {
					return what + " CG FAULT"
				}
			}
		}
		return ""
	}
	for p := 1; p <= maxPhases; p++ {
		for _, b := range d.phase.text(p, concurrency) {
			q := int(b)
			if q == p || d.phase.at(p, ring) == d.phase.at(q, ring) {
				return fmt.Sprintf("PHASE %02d CONCURRENCY FAULT", p)
			}
			if !concurrent(q, p) {
				return fmt.Sprintf("PHASE %02d MUTUAL FAULT", p)
			}
		}
	}
	// The phases of a ring that go with the same others make a stretch
	// between barriers.
	group := map[int]int{}
	for p := 1; p <= maxPhases; p++ {
		if !d.enabled(p) || group[p] > 0 {
			continue
		}
		n := len(group) + 1
		reach := []int{p}
		group[p] = n
		for i := 0; i < len(reach); i++ {
			for _, b := range d.phase.text(reach[i], concurrency) {
				if q := int(b); d.enabled(q) && group[q] == 0 {
					group[q] = n
					reach = append(reach, q)
				}
			}
		}
	}
	for s := 1; s <= maxSequences; s++ {
		seen := map[int]bool{}
		var passes [maxRings][]int
		for r := 1; r <= maxRings; r++ {
			for _, b := range d.sequence.text(sequenceRow(s, r), 3) {
				p := int(b)
				switch {
				case seen[p]:
					return fmt.Sprintf("SEQ %02d SAME PHASE FAULT", s)
				case d.phase.at(p, ring) != r:
					return fmt.Sprintf("SEQ %02d RING %d FAULT", s, r)
				}
				seen[p] = true
				if g := group[p]; g > 0 && (len(passes[r-1]) == 0 || passes[r-1][len(passes[r-1])-1] != g) {
					if slices.Contains(passes[r-1], g) {
						return fmt.Sprintf("SEQ %02d CG SEQ FAULT", s)
					}
					passes[r-1] = append(passes[r-1], g)
				}
			}
		}
		for p := 1; p <= maxPhases; p++ {
			if d.enabled(p) && !seen[p] {
				return fmt.Sprintf("SEQ %02d RING %d PHS OMITTED", s, d.phase.at(p, ring))
			}
		}
		// All rings have to cross the barriers in the same order.
		for r := range passes {
			for _, other := range passes[r+1:] {
				common := func(a, b []int) (out []int) {
					for _, g := range a {
						if slices.Contains(b, g) {
							out = append(out, g)
						}
					}
					return
				}
				if !slices.Equal(common(passes[r], other), common(other, passes[r])) {
					return fmt.Sprintf("SEQ %02d SEQUENCING FAULT", s)
				}
			}
		}
	}
	var begin, exit []byte
	for p := 1; p <= maxPhases; p++ {
		if !d.enabled(p) {
			continue
		}
		if d.phase.at(p, startup) > startNotOn {
			begin = append(begin, byte(p))
		}
		if d.phase.at(p, options)&optFlashExit != 0 {
			exit = append(exit, byte(p))
		}
	}
	if e := together(begin, "START PHASE"); e != "" {
		return e
	}
	if e := together(exit, "FLASH EXIT"); e != "" {
		return e
	}
	repeated := func(list []byte) bool {
		for i, b := range list {
			if slices.Contains(list[:i], b) {
				return true
			}
		}
		return false
	}
	for n := 1; n <= maxOverlaps; n++ {
		if repeated(d.overlap.text(n, ovIncluded)) {
			return "OVLP INC PHASE MULTI FAULT"
		}
		if repeated(d.overlap.text(n, ovModifier)) {
			return "OVLP MOD PHASE MULTI FAULT"
		}
	}
	for n := 1; n <= maxPreempts; n++ {
		for _, k := range []struct {
			column int
			what   string
		}{{preTrackPhase, "PE TRACK PHASE"}, {preDwellPhase, "PE DWELL PHASE"}, {preExitPhase, "PE EXIT PHASE"}} {
			if e := together(d.preempt.text(n, k.column), k.what); e != "" {
				return e
			}
		}
		for _, p := range d.preempt.text(n, preDwellPed) {
			if !slices.Contains(d.preempt.text(n, preDwellPhase), p) {
				return "PE DWELL PED PARENT FAULT"
			}
		}
		if version == 1 {
			continue
		}
		for _, k := range []struct {
			overlaps, phases int
			what             string
		}{{preTrackOverlap, preTrackPhase, "TRACK"}, {preDwellOverlap, preDwellPhase, "DWELL"}} {
			list := d.preempt.text(n, k.overlaps)
			if repeated(list) {
				return "PE " + k.what + " OVLP MULTI FAULT"
			}
			for _, o := range list {
				if !slices.ContainsFunc(d.overlap.text(int(o), ovIncluded), func(p byte) bool { return slices.Contains(d.preempt.text(n, k.phases), p) }) {
					return "PE " + k.what + " OVERLAP FAULT"
				}
			}
		}
	}
	return ""
}
