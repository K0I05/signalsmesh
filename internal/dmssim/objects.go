package dmssim

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Where the standards live.
const (
	devices = "1.3.6.1.4.1.1206.4.2"
	dms     = devices + ".3"
	global  = devices + ".6"
	system  = "1.3.6.1.2.1.1"
)

// object is one instance in the MIB. A write is first checked, together
// with everything else in its request, and then carried out.
type object struct {
	name  string // with its index
	oid   []uint32
	kind  gosnmp.Asn1BER
	get   func() any
	check func(v any) gosnmp.SNMPError // nil when it is read-only
	set   func(v any)
	order int // writes with a higher one are carried out later

	row   string // the row it belongs to, where rows have a state
	state bool   // it is that state, or the control mode
}

func parseOID(s string) []uint32 {
	var out []uint32
	for _, p := range strings.Split(strings.TrimPrefix(s, "."), ".") {
		n, _ := strconv.ParseUint(p, 10, 32)
		out = append(out, uint32(n))
	}
	return out
}

func formatOID(o []uint32) string {
	var b strings.Builder
	for _, n := range o {
		fmt.Fprintf(&b, ".%d", n)
	}
	return b.String()
}

// objects is the whole tree in SNMP order.
func (s *Sign) objects() []*object {
	if !s.stale {
		return s.tree
	}
	s.stale = false
	byOID := func(a, b *object) int { return slices.Compare(a.oid, b.oid) }
	if s.fixed == nil {
		t := &treeBuilder{s: s}
		t.build()
		slices.SortFunc(t.all, byOID)
		s.fixed = t.all
	}
	// Only a few rows come and go.
	t := &treeBuilder{s: s}
	t.passing()
	slices.SortFunc(t.all, byOID)
	s.tree = make([]*object, 0, len(s.fixed)+len(t.all))
	rest := s.fixed
	for _, o := range t.all {
		i, _ := slices.BinarySearchFunc(rest, o, byOID)
		s.tree = append(append(s.tree, rest[:i]...), o)
		rest = rest[i:]
	}
	s.tree = append(s.tree, rest...)
	return s.tree
}

type treeBuilder struct {
	s   *Sign
	all []*object
}

func (t *treeBuilder) add(oid, name string, kind gosnmp.Asn1BER, get func() any) *object {
	o := &object{name: name, oid: parseOID(oid), kind: kind, get: get}
	t.all = append(t.all, o)
	return o
}

func (t *treeBuilder) integer(oid, name string, get func() int) *object {
	return t.add(oid, name, gosnmp.Integer, func() any { return get() })
}

func (t *treeBuilder) constant(oid, name string, n int) {
	t.integer(oid, name, func() int { return n })
}

func (t *treeBuilder) octets(oid, name string, get func() []byte) *object {
	return t.add(oid, name, gosnmp.OctetString, func() any { return get() })
}

// variable is a number that can be set within a range.
func (t *treeBuilder) variable(oid, name string, p *int, low, high int) *object {
	o := t.integer(oid, name, func() int { return *p })
	return o.ranged(low, high, func(n int) { *p = n })
}

func (o *object) ranged(low, high int, set func(n int)) *object {
	o.check = func(v any) gosnmp.SNMPError {
		if n := v.(int); n < low || n > high {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.set = func(v any) { set(v.(int)) }
	return o
}

// also adds a condition that is refused with a genErr.
func (o *object) also(ok func(v any) bool) *object {
	first := o.check
	o.check = func(v any) gosnmp.SNMPError {
		if e := first(v); e != gosnmp.NoError {
			return e
		}
		if !ok(v) {
			return gosnmp.GenErr
		}
		return gosnmp.NoError
	}
	return o
}

func (o *object) sized(low, high int, set func(b []byte)) *object {
	o.check = func(v any) gosnmp.SNMPError {
		if n := len(v.([]byte)); n < low || n > high {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.set = func(v any) { set(slices.Clone(v.([]byte))) }
	return o
}

// valued takes a list of values.
func (o *object) valued(set func(n int), values ...int) *object {
	o.check = func(v any) gosnmp.SNMPError {
		if !slices.Contains(values, v.(int)) {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.set = func(v any) { set(v.(int)) }
	return o
}

// inRow makes an object part of a row that can only be written at times.
func (o *object) inRow(row string, open func() bool) *object {
	o.row = row
	if first := o.check; first != nil {
		o.check = func(v any) gosnmp.SNMPError {
			if !open() {
				return gosnmp.GenErr
			}
			return first(v)
		}
	}
	return o
}

// code is a MessageIDCode.
func (t *treeBuilder) code(oid, name string, p *[5]byte) *object {
	return t.octets(oid, name, func() []byte { return slices.Clone(p[:]) }).
		sized(5, 5, func(b []byte) { *p = [5]byte(b) })
}

func (t *treeBuilder) build() {
	s := t.s
	t.system()
	t.global()

	// Sign configuration and VMS configuration.
	cfg := dms + ".1"
	c := &s.cfg
	const pitch, border = 66, 300 // mm
	kind := map[string]int{"char": 4, "line": 5, "full": 6}[c.Kind]
	beacons := 9 // four, one diagonal after the other
	if c.NoBeacons {
		beacons = 2
	}
	charHeight, charWidth := s.marks.charHeight, s.marks.charWidth
	t.constant(cfg+".1.0", "dmsSignAccess", 1<<1) // walk-in
	t.constant(cfg+".2.0", "dmsSignType", kind)
	t.constant(cfg+".3.0", "dmsSignHeight", c.Height*pitch+2*border)
	t.constant(cfg+".4.0", "dmsSignWidth", c.Width*pitch+2*border)
	t.constant(cfg+".5.0", "dmsHorizontalBorder", border)
	t.constant(cfg+".6.0", "dmsVerticalBorder", border)
	t.constant(cfg+".7.0", "dmsLegend", 2)
	t.constant(cfg+".8.0", "dmsBeaconType", beacons)
	t.constant(cfg+".9.0", "dmsSignTechnology", 1<<1) // LED
	vms := dms + ".2"
	t.constant(vms+".1.0", "vmsCharacterHeightPixels", charHeight)
	t.constant(vms+".2.0", "vmsCharacterWidthPixels", charWidth)
	t.constant(vms+".3.0", "vmsSignHeightPixels", c.Height)
	t.constant(vms+".4.0", "vmsSignWidthPixels", c.Width)
	t.constant(vms+".5.0", "vmsHorizontalPitch", pitch)
	t.constant(vms+".6.0", "vmsVerticalPitch", pitch)

	t.fonts()

	m, d := dms+".4", &s.defs
	color := func(v any) bool { _, ok := s.marks.numbered(v.(int)); return ok }
	if s.cfg.Version == 1 || s.marks.scheme == schemeTen {
		t.variable(m+".1.0", "defaultBackgroundColor", &d.background, 0, 255).also(color)
		t.variable(m+".2.0", "defaultForegroundColor", &d.foreground, 0, 255).also(color)
	} else {
		t.otherColor(m+".1.0", "defaultBackgroundColor", &d.background)
		t.otherColor(m+".2.0", "defaultForegroundColor", &d.foreground)
	}
	t.variable(m+".3.0", "defaultFlashOn", &d.flashOn, 0, 255)
	t.variable(m+".4.0", "defaultFlashOff", &d.flashOff, 0, 255)
	t.variable(m+".5.0", "defaultFont", &d.font, 1, 255)
	t.variable(m+".6.0", "defaultJustificationLine", &d.line, 2, 5)
	t.variable(m+".7.0", "defaultJustificationPage", &d.page, 2, 4)
	t.variable(m+".8.0", "defaultPageOnTime", &d.pageOn, 1, 255)
	t.variable(m+".9.0", "defaultPageOffTime", &d.pageOff, 0, 255)
	characters := 2 // eightBit
	t.variable(m+".10.0", "defaultCharacterSet", &characters, 2, 2)

	t.messages()
	t.control()
	t.illumination()

	a := dms + ".8"
	t.constant(a+".1.0", "numActionTableEntries", len(s.plan.actions))
	for i := range s.plan.actions {
		n := strconv.Itoa(i + 1)
		t.constant(a+".2.1.1."+n, "dmsActionIndex."+n, i+1)
		t.code(a+".2.1.2."+n, "dmsActionMsgCode."+n, &s.plan.actions[i])
	}
	t.status()
	if s.cfg.Version > 1 {
		t.version2()
	} else {
		t.auxiliary()
	}
}

func (t *treeBuilder) system() {
	s := t.s
	text := func(b string) func() []byte { return func() []byte { return []byte(b) } }
	t.octets(system+".1.0", "sysDescr", text(fmt.Sprintf("SignalsMesh simulated message sign, NTCIP 1203 version %d", s.cfg.Version)))
	t.add(system+".2.0", "sysObjectID", gosnmp.ObjectIdentifier, func() any { return "." + dms })
	t.add(system+".3.0", "sysUpTime", gosnmp.TimeTicks, func() any { return uint32(s.clock().Sub(s.started) / (10 * time.Millisecond)) })
	str := func(oid, name string, p *string) {
		t.octets(oid, name, func() []byte { return []byte(*p) }).sized(0, 255, func(b []byte) { *p = string(b) })
	}
	str(system+".4.0", "sysContact", &s.contact)
	str(system+".5.0", "sysName", &s.cfg.Name)
	str(system+".6.0", "sysLocation", &s.site)
	t.constant(system+".7.0", "sysServices", 72)
}

// global is what NTCIP 1201 adds: identity, clock and schedule.
func (t *treeBuilder) global() {
	s := t.s
	g := global + ".1"
	t.integer(g+".1.0", "globalSetIDParameter", s.setID)
	t.constant(g+".2.0", "globalMaxModules", 1)
	t.constant(g+".3.1.1.1", "moduleNumber.1", 1)
	t.add(g+".3.1.2.1", "moduleDeviceNode.1", gosnmp.ObjectIdentifier, func() any { return "." + dms })
	for i, v := range []string{"SignalsMesh", "smsign " + s.cfg.Kind, strconv.Itoa(s.cfg.Version)} {
		t.octets(fmt.Sprintf("%s.3.1.%d.1", g, i+3), []string{"moduleMake.1", "moduleModel.1", "moduleVersion.1"}[i],
			func() []byte { return []byte(v) })
	}
	t.constant(g+".3.1.6.1", "moduleType.1", 3) // software

	p := &s.plan
	c := global + ".3"
	clock := t.add(c+".1.0", "globalTime", gosnmp.Counter32, func() any { return uint32(p.utc(s.clock()).Unix()) })
	clock.check = func(any) gosnmp.SNMPError { return gosnmp.NoError }
	clock.set = func(v any) { p.offset = time.Unix(int64(v.(uint32)), 0).Sub(s.clock()) }
	t.variable(c+".2.0", "globalDaylightSaving", &p.daylight, 2, 3)
	t.variable(c+".4.0", "globalLocalTimeDifferential", &p.zone, -43200, 43200)
	t.variable(c+".5.0", "controllerStandardTimeZone", &p.zone, -43200, 43200)
	t.add(c+".6.0", "controllerLocalTime", gosnmp.Counter32, func() any {
		at := p.local(s.clock())
		_, zone := at.Zone()
		return uint32(at.Unix() + int64(zone))
	})
	b := c + ".3"
	t.constant(b+".1.0", "maxTimeBaseScheduleEntries", len(p.entries))
	for i := range p.entries {
		e, n := &p.entries[i], strconv.Itoa(i+1)
		t.constant(b+".2.1.1."+n, "timeBaseScheduleNumber."+n, i+1)
		t.variable(b+".2.1.2."+n, "timeBaseScheduleMonth."+n, &e.month, 0, 65535)
		t.variable(b+".2.1.3."+n, "timeBaseScheduleDay."+n, &e.day, 0, 255)
		// Day 31 is bit 31, which an SNMP integer shows as a negative number.
		t.variable(b+".2.1.4."+n, "timeBaseScheduleDate."+n, &e.date, -1<<31, 1<<31-1)
		t.variable(b+".2.1.5."+n, "timeBaseScheduleDayPlan."+n, &e.plan, 0, len(p.plans))
	}
	t.constant(b+".3.0", "maxDayPlans", len(p.plans))
	t.constant(b+".4.0", "maxDayPlanEvents", len(p.plans[0]))
	action := parseOID(dms + ".8.2.1.1.0")
	for i := range p.plans {
		for j := range p.plans[i] {
			e, n := &p.plans[i][j], fmt.Sprintf("%d.%d", i+1, j+1)
			t.constant(b+".5.1.1."+n, "dayPlanNumber."+n, i+1)
			t.constant(b+".5.1.2."+n, "dayPlanEventNumber."+n, j+1)
			t.variable(b+".5.1.3."+n, "dayPlanHour."+n, &e.hour, 0, 23)
			t.variable(b+".5.1.4."+n, "dayPlanMinute."+n, &e.minute, 0, 59)
			o := t.add(b+".5.1.5."+n, "dayPlanActionNumberOID."+n, gosnmp.ObjectIdentifier, func() any {
				if e.action == 0 {
					return ".0.0"
				}
				action[len(action)-1] = uint32(e.action)
				return formatOID(action)
			})
			// It must point to an action: dmsActionIndex of a row.
			read := func(v any) (int, bool) {
				oid := parseOID(v.(string))
				if slices.Equal(oid, []uint32{0, 0}) {
					return 0, true
				}
				n := int(oid[len(oid)-1])
				return n, len(oid) == len(action) && slices.Equal(oid[:len(oid)-1], action[:len(action)-1]) && n >= 1 && n <= len(p.actions)
			}
			o.check = func(v any) gosnmp.SNMPError {
				if _, ok := read(v); !ok {
					return gosnmp.GenErr
				}
				return gosnmp.NoError
			}
			o.set = func(v any) { e.action, _ = read(v) }
		}
	}
	t.integer(b+".6.0", "dayPlanStatus", func() int {
		if n := p.entry(s.clock()); n > 0 {
			return p.entries[n-1].plan
		}
		return 0
	})
	t.integer(b+".7.0", "timeBaseScheduleTableStatus", func() int { return p.entry(s.clock()) })
}

// setID changes whenever something lasting that can be set does.
func (s *Sign) setID() int {
	b := fmt.Appendf(nil, "%v %v %v %v %v %v", s.defs, s.plan.entries, s.plan.plans, s.plan.actions, s.plan.zone, s.plan.daylight)
	for _, r := range s.changeable {
		if r.status == statusValid {
			b = fmt.Appendf(b, " %d %d %s", r.crc, r.priority, r.owner)
		} else {
			b = append(b, '-')
		}
	}
	for _, f := range s.fonts {
		b = fmt.Appendf(b, " %d %d", f.number, f.versionID())
	}
	for _, g := range s.graphics {
		if g.status == tableReady {
			b = fmt.Appendf(b, " %d", g.id())
		}
	}
	return int(crc16(b))
}

func (t *treeBuilder) fonts() {
	s := t.s
	f := dms + ".3"
	t.constant(f+".1.0", "numFonts", len(s.fonts))
	t.constant(f+".3.0", "maxFontCharacters", maxFontChars)
	for i, ft := range s.fonts {
		n := strconv.Itoa(i + 1)
		r := f + ".2.1"
		first := len(t.all)
		t.constant(r+".1."+n, "fontIndex."+n, i+1)
		t.variable(r+".2."+n, "fontNumber."+n, &ft.number, 1, 255).also(func(v any) bool {
			for _, other := range s.fonts {
				if other != ft && other.number == v.(int) {
					return false
				}
			}
			return true
		})
		t.octets(r+".3."+n, "fontName."+n, func() []byte { return []byte(ft.name) }).
			sized(0, 64, func(b []byte) { ft.name = string(b) })
		if s.cfg.Version > 1 {
			// A number that is taken is a bad value here, not a general error.
			number := t.all[len(t.all)-2]
			unique := number.check
			number.check = func(v any) gosnmp.SNMPError {
				if unique(v) != gosnmp.NoError {
					return gosnmp.BadValue
				}
				return gosnmp.NoError
			}
		}
		// Another height makes the characters drawn for the old one void.
		t.integer(r+".4."+n, "fontHeight."+n, func() int { return ft.height }).ranged(0, s.cfg.Height, func(h int) {
			if h != ft.height {
				ft.height, ft.chars = h, map[int]glyph{}
			}
		}).also(func(v any) bool { return s.marks.charHeight == 0 || v.(int) == 0 || v.(int) == s.marks.charHeight })
		t.variable(r+".5."+n, "fontCharSpacing."+n, &ft.charSpacing, 0, 255)
		t.variable(r+".6."+n, "fontLineSpacing."+n, &ft.lineSpacing, 0, 255)
		t.integer(r+".7."+n, "fontVersionID."+n, ft.versionID)
		for ch := 1; ch <= maxFontChars; ch++ {
			k := n + "." + strconv.Itoa(ch)
			t.constant(f+".4.1.1."+k, "characterNumber."+k, ch)
			t.integer(f+".4.1.2."+k, "characterWidth."+k, func() int { return ft.chars[ch].width }).ranged(0, 255, func(w int) {
				g := ft.chars[ch]
				g.width = w
				ft.put(ch, g)
			}).also(func(v any) bool {
				return v.(int) <= s.cfg.Width && (s.marks.charWidth == 0 || v.(int) == 0 || v.(int) == s.marks.charWidth)
			})
			t.octets(f+".4.1.3."+k, "characterBitmap."+k, func() []byte { return ft.chars[ch].bits }).
				sized(0, (s.cfg.Width*s.cfg.Height+7)/8, func(b []byte) {
					g := ft.chars[ch]
					g.bits = b
					ft.put(ch, g)
				})
		}
		if s.cfg.Version > 1 {
			for _, o := range t.all[first:] {
				o.inRow("font "+n, func() bool { return ft.status == tableModifying || ft.status == tableUnmanaged })
			}
			t.tableStatus(r+".8."+n, "fontStatus."+n, "font "+n, &ft.status, func() bool { return s.showing.fonts[ft] }, func() bool { return true }, true)
		}
	}
}

func (f *font) put(ch int, g glyph) {
	if f.chars == nil {
		f.chars = map[int]glyph{}
	}
	f.chars[ch] = g
}

// maxMulti is the longest message the sign takes.
const maxMulti = 1024

func (t *treeBuilder) messages() {
	s := t.s
	m := dms + ".5"
	used := func(memory int) func() int {
		return func() int {
			n := 0
			for _, r := range s.rows(memory) {
				if r.status == statusValid {
					n++
				}
			}
			return n
		}
	}
	t.integer(m+".1.0", "dmsNumPermanentMsg", used(memPermanent))
	t.integer(m+".2.0", "dmsNumChangeableMsg", used(memChangeable))
	t.constant(m+".3.0", "dmsMaxChangeableMsg", len(s.changeable))
	t.integer(m+".4.0", "dmsFreeChangeableMemory", func() int { return s.freeMemory(memChangeable) })
	t.integer(m+".5.0", "dmsNumVolatileMsg", used(memVolatile))
	t.constant(m+".6.0", "dmsMaxVolatileMsg", len(s.volatile))
	t.integer(m+".7.0", "dmsFreeVolatileMemory", func() int { return s.freeMemory(memVolatile) })
	t.integer(m+".9.0", "dmsValidateMessageError", func() int { return s.validateError })
	for memory := memPermanent; memory <= memBlank; memory++ {
		count := len(s.rows(memory))
		if memory == memCurrent || memory == memSchedule {
			count = 1
		}
		for n := 1; n <= count; n++ {
			t.message(memory, n)
		}
	}
}

func (t *treeBuilder) message(memory, number int) {
	s := t.s
	r := s.find(memory, number)
	k := fmt.Sprintf("%d.%d", memory, number)
	e := dms + ".5.8.1"
	t.constant(e+".1."+k, "dmsMessageMemoryType."+k, memory)
	t.constant(e+".2."+k, "dmsMessageNumber."+k, number)
	columns := []*object{
		t.octets(e+".3."+k, "dmsMessageMultiString."+k, func() []byte { return r.multi }).
			sized(0, maxMulti, func(b []byte) { r.multi = b }).
			also(func(v any) bool { return len(v.([]byte))-len(r.multi) <= s.freeMemory(memory) }),
		t.octets(e+".4."+k, "dmsMessageOwner."+k, func() []byte { return []byte(r.owner) }).
			sized(0, 127, func(b []byte) { r.owner = string(b) }).
			also(func(v any) bool { return len(v.([]byte))-len(r.owner) <= s.freeMemory(memory) }),
		t.variable(e+".6."+k, "dmsMessageBeacon."+k, &r.beacon, 0, 1),
		t.variable(e+".7."+k, "dmsMessagePixelService."+k, &r.pixel, 0, 1),
		t.variable(e+".8."+k, "dmsMessageRunTimePriority."+k, &r.priority, 1, 255),
	}
	t.integer(e+".5."+k, "dmsMessageCRC."+k, func() int { return r.crc })
	status := t.integer(e+".9."+k, "dmsMessageStatus."+k, func() int { return r.status })
	if memory != memChangeable && memory != memVolatile {
		for _, o := range columns {
			o.check, o.set = nil, nil
		}
		if s.cfg.Version > 1 {
			t.fixedMessage(memory, columns, status)
		}
		return
	}
	for _, o := range columns {
		// Columns can only be written while the row is being modified.
		o.also(func(any) bool { return r.status == statusModifying })
		o.row = "message " + k
	}
	status.row, status.state = "message "+k, true
	status.order = 1
	status.ranged(1, 8, func(n int) {
		switch n {
		case statusModifyReq:
			r.status = statusModifying
		case statusValidateReq:
			r.status, r.validated = statusValidating, s.clock().Add(s.cfg.ValidateTime)
			if s.cfg.ValidateTime < 0 {
				s.validate(r)
			}
		case statusNotUsedReq:
			*r = emptyRow()
		}
	}).also(func(v any) bool {
		switch v.(int) {
		case statusModifyReq:
			return r.status == statusNotUsed && s.freeMemory(memory) > 0 || r.status == statusValid || r.status == statusError
		case statusValidateReq:
			return r.status == statusModifying
		case statusNotUsedReq:
			return r.status != statusNotUsed
		}
		return false // the states themselves can't be set
	})
	if s.cfg.Version > 1 {
		t.messageStates(status, r, memory)
	}
}

func (t *treeBuilder) control() {
	s := t.s
	c := dms + ".6"
	mode := t.integer(c+".1.0", "dmsControlMode", func() int { return s.mode }).ranged(1, 6, func(n int) { s.mode = n }).
		also(func(v any) bool {
			switch v.(int) {
			case modeLocal, modeOverride:
				return true
			case modeCentral:
				return !s.localSwitch // it takes an override
			}
			return false
		})
	if s.cfg.Version > 1 {
		mode.state = true
		mode.check = func(v any) gosnmp.SNMPError {
			// Only the cabinet switch goes back to the others.
			if v.(int) != modeOverride || s.mode == modeCentral {
				return gosnmp.BadValue
			}
			return gosnmp.NoError
		}
	}
	reset := t.constantRW(c+".2.0", "dmsSWReset", 0, 0, 1)
	reset.set = func(v any) {
		if v.(int) == 1 {
			s.power.shutdown = s.clock().Add(200 * time.Millisecond)
		}
	}
	act := t.octets(c+".3.0", "dmsActivateMessage", func() []byte { return slices.Clone(s.lastCode[:]) })
	act.order = 2
	act.check = func(v any) gosnmp.SNMPError {
		b := v.([]byte)
		if len(b) != 12 {
			return gosnmp.BadValue
		}
		s.triedCode = [12]byte(b)
		why, bad := actLocalMode, (*syntaxError)(nil)
		if s.cfg.Version > 1 || s.mode != modeLocal {
			why, _, bad = s.refusal([5]byte(b[3:8]), int(b[2]), true)
		}
		if why == actNone {
			return gosnmp.NoError
		}
		if s.activateError = why; why == actSyntax {
			s.setSyntax(bad)
		} else if s.cfg.Version > 1 && why == actLocalMode {
			s.setSyntax(nil)
		}
		return gosnmp.GenErr
	}
	act.set = func(v any) {
		b := v.([]byte)
		s.show([5]byte(b[3:8]), int(binary.BigEndian.Uint16(b)), int(b[2]), netip.AddrFrom4([4]byte(b[8:12])), sourceCentral)
	}
	t.integer(c+".4.0", "dmsMessageTimeRemaining", s.minutesLeft).ranged(0, infinite, s.setMinutes)
	t.octets(c+".5.0", "dmsMsgTableSource", func() []byte { return slices.Clone(s.source[:]) })
	t.add(c+".6.0", "dmsMsgRequesterID", gosnmp.IPAddress, func() any { return netip.AddrFrom4(s.requester).String() })
	t.integer(c+".7.0", "dmsMsgSourceMode", func() int { return s.sourceMode })
	t.code(c+".8.0", "dmsShortPowerRecoveryMessage", &s.shortRecovery)
	t.code(c+".9.0", "dmsLongPowerRecoveryMessage", &s.longRecovery)
	t.variable(c+".10.0", "dmsShortPowerLossTime", &s.shortPowerLoss, 0, 65535)
	t.code(c+".11.0", "dmsResetMessage", &s.resetMessage)
	t.code(c+".12.0", "dmsCommunicationsLossMessage", &s.commLossMessage)
	t.variable(c+".13.0", "dmsTimeCommLoss", &s.commLossTime, 0, 65535)
	t.code(c+".14.0", "dmsPowerLossMessage", &s.powerLossMessage)
	t.code(c+".15.0", "dmsEndDurationMessage", &s.endMessage)
	memory := t.constantRW(c+".16.0", "dmsMemoryMgmt", 2, 2, 4)
	memory.set = func(v any) {
		// 3 clears the changeable messages, 4 the volatile ones.
		if n := v.(int); n > 2 {
			for i := range s.rows(n) {
				s.rows(n)[i] = emptyRow()
			}
		}
	}
	t.integer(c+".17.0", "dmsActivateMsgError", func() int { return s.activateError })
	t.integer(c+".18.0", "dmsMultiSyntaxError", func() int { return s.syntax })
	t.integer(c+".19.0", "dmsMultiSyntaxErrorPosition", func() int { return s.syntaxPos })
	other := t.octets(c+".20.0", "dmsMultiOtherErrorDescription", func() []byte { return []byte(s.otherError) })
	if s.cfg.Version == 1 {
		other.sized(0, 50, func(b []byte) { s.otherError = string(b) })
	}
	t.variable(c+".21.0", "vmsPixelServiceDuration", &s.pixelDuration, 0, 65535)
	t.variable(c+".22.0", "vmsPixelServiceFrequency", &s.pixelFrequency, 0, 1440)
	t.variable(c+".23.0", "vmsPixelServiceTime", &s.pixelTime, 0, 1440)
}

// constantRW always reads the same, and does something when set.
func (t *treeBuilder) constantRW(oid, name string, value, low, high int) *object {
	return t.integer(oid, name, func() int { return value }).ranged(low, high, func(int) {})
}

func (t *treeBuilder) illumination() {
	s := t.s
	i, l := dms+".7", &s.light
	ways := 4
	if s.cfg.Version > 1 {
		ways = 6
	}
	t.integer(i+".1.0", "dmsIllumControl", func() int { return l.control }).ranged(1, ways, l.change).
		also(func(v any) bool { return v.(int) == lightPhotocell || v.(int) >= lightManual })
	t.constant(i+".2.0", "dmsIllumMaxPhotocellLevel", maxPhotocell)
	t.integer(i+".3.0", "dmsIllumPhotocellLevelStatus", func() int {
		if s.faults.photocell {
			return 0
		}
		return l.photocell
	})
	t.constant(i+".4.0", "dmsIllumNumBrightLevels", brightLevels)
	t.integer(i+".5.0", "dmsIllumBrightLevelStatus", l.current)
	t.variable(i+".6.0", "dmsIllumManLevel", &l.level, 0, brightLevels).check = func(v any) gosnmp.SNMPError {
		if n := v.(int); n < 0 || n > l.highest() {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	table := t.octets(i+".7.0", "dmsIllumBrightnessValues", l.encode)
	table.check = func(v any) gosnmp.SNMPError {
		_, l.err = parseLight(v.([]byte))
		if l.err != 2 {
			return gosnmp.GenErr
		}
		return gosnmp.NoError
	}
	table.set = func(v any) { l.rows, _ = parseLight(v.([]byte)) }
	t.integer(i+".8.0", "dmsIllumBrightnessValuesError", func() int { return l.err })
	t.integer(i+".9.0", "dmsIllumLightOutputStatus", l.output)
}

// auxiliary adds the ports for other equipment, which version 1 puts under
// NEMA's experimental node.
func (t *treeBuilder) auxiliary() {
	s := t.s
	const root = "1.3.6.1.4.1.1206.2.1.1"
	const analog, digital = 2, 3
	const output, input = 1, 2
	count := map[int]int{}
	for i := range s.ports {
		p := &s.ports[i]
		count[p.kind]++
		number := count[p.kind]
		add := func(column int, name string, get func() int) *object {
			k := fmt.Sprintf("%d.%d", p.kind, number)
			return t.integer(fmt.Sprintf("%s.3.1.%d.%s", root, column, k), name+"."+k, get)
		}
		// Version 1 lets these be set, but the hardware decides them.
		fixed := func(column int, name string, n, low, high int) {
			add(column, name, func() int { return n }).ranged(low, high, func(int) {}).also(func(v any) bool { return v.(int) == n })
		}
		add(1, "auxIOPortType", func() int { return p.kind })
		add(2, "auxIOPortNumber", func() int { return number })
		k := fmt.Sprintf("%d.%d", p.kind, number)
		t.octets(root+".3.1.3."+k, "auxIODescription."+k, func() []byte { return []byte(p.description) }).
			sized(0, 50, func(b []byte) { p.description = string(b) })
		fixed(4, "auxIOResolution", p.bits, 1, 255)
		value := add(5, "auxIOValue", func() int {
			if p.read != nil {
				return p.read(s)
			}
			return p.value
		}).ranged(0, 1<<p.bits-1, func(n int) { p.value = n })
		direction := output
		if p.read != nil {
			direction = input
			value.also(func(any) bool { return false })
		}
		fixed(6, "auxIOPortDirection", direction, 1, 3)
	}
	t.constant(root+".1.0", "maxAuxIODigital", count[digital])
	t.constant(root+".2.0", "maxAuxIOAnalog", count[analog])
}

const fans = 4

// passing adds the rows that depend on the message showing and on the
// pixels found to have failed.
func (t *treeBuilder) passing() {
	s := t.s
	d := dms + ".9"
	var fields []token
	if s.showing != nil {
		fields = s.showing.fields()
	}
	t.constant(d+".1.0", "statMultiFieldRows", len(fields))
	for i, f := range fields {
		n := strconv.Itoa(i + 1)
		t.constant(d+".2.1.1."+n, "statMultiFieldIndex."+n, i+1)
		t.constant(d+".2.1.2."+n, "statMultiFieldCode."+n, f.field)
		t.octets(d+".2.1.3."+n, "statMultiCurrentFieldValue."+n, func() []byte { return []byte(fieldText(f.field, f.width, s.markup().around)) })
	}
	e := d + ".7"
	t.constant(e+".2.0", "pixelFailureTableNumRows", len(s.pixelRows))
	numbers := map[int]int{}
	for _, r := range s.pixelRows {
		numbers[r.kind]++
		k := fmt.Sprintf("%d.%d", r.kind, numbers[r.kind])
		for c, v := range []int{r.kind, numbers[r.kind], r.x, r.y, r.status} {
			name := []string{"pixelFailureDetectionType.", "pixelFailureIndex.", "pixelFailureXLocation.", "pixelFailureYLocation.", "pixelFailureStatus."}[c]
			t.constant(fmt.Sprintf("%s.3.1.%d.%s", e, c+1, k), name+k, v)
		}
	}
}

func (t *treeBuilder) status() {
	s := t.s
	d := dms + ".9"
	t.integer(d+".3.0", "dmsCurrentSpeed", func() int { return s.things.speed })
	t.variable(d+".4.0", "dmsCurrentSpeedLimit", &s.speedLimit, 0, 255)
	t.add(d+".5.0", "watchdogFailureCount", gosnmp.Counter32, func() any { return uint32(s.watchdog) })
	bit := func(on *bool, n int) func() int {
		return func() int {
			if *on {
				return n
			}
			return 0
		}
	}
	t.integer(d+".6.0", "dmsStatDoorOpen", bit(&s.faults.door, 1))

	e := d + ".7"
	t.integer(e+".1.0", "shortErrorStatus", s.shortError)
	// Tests read 3 while they run and 2 otherwise.
	test := func(oid, name string, end *time.Time, begin func()) *object {
		return t.integer(oid, name, func() int {
			if end.IsZero() {
				return 2
			}
			return 3
		}).ranged(1, 3, func(n int) {
			if n == 3 {
				*end = s.clock().Add(s.cfg.TestTime)
				begin()
			}
		}).also(func(v any) bool { return v.(int) != 1 })
	}
	clearPixels := func() { s.pixelRows, s.stale = nil, true }
	test(e+".4.0", "pixelTestActivation", &s.pixelTestEnd, clearPixels).ranged(2, 4, func(n int) {
		switch n {
		case 3:
			s.pixelTestEnd = s.clock().Add(s.cfg.TestTime)
			clearPixels()
		case 4:
			clearPixels()
		}
	})
	// An LED sign has no lamps.
	t.octets(e+".5.0", "lampFailureStuckOn", func() []byte { return nil })
	t.octets(e+".6.0", "lampFailureStuckOff", func() []byte { return nil })
	test(e+".7.0", "lampTestActivation", &s.lampTestEnd, func() {})
	t.octets(e+".8.0", "fanFailures", func() []byte { return []byte{s.fanBits} })
	test(e+".9.0", "fanTestActivation", &s.fanTestEnd, func() {})
	t.integer(e+".10.0", "controllerErrorStatus", bit(&s.faults.controller, 1<<1)) // PROM

	p := d + ".8"
	t.constant(p+".1.0", "signVolts", 1280)
	most := 255
	if s.cfg.Version > 1 {
		most = 100
	}
	t.variable(p+".2.0", "lowFuelThreshold", &s.lowFuel, 0, most)
	t.constant(p+".3.0", "fuelLevel", fuelLevel)
	t.constant(p+".4.0", "engineRPM", 0)
	t.integer(p+".5.0", "lineVolts", func() int {
		if s.faults.power {
			return 0
		}
		return 120
	})
	t.integer(p+".6.0", "powerSource", func() int {
		if s.faults.power {
			return 7 // battery
		}
		return 4 // the mains
	})
	h := d + ".9"
	for i, v := range []struct {
		name string
		p    *int
		plus int
	}{{"tempMinCtrlCabinet", &s.faults.cabinetTemp, 0}, {"tempMaxCtrlCabinet", &s.faults.cabinetTemp, 0},
		{"tempMinAmbient", &s.things.temperature, 0}, {"tempMaxAmbient", &s.things.temperature, 0},
		{"tempMinSignHousing", &s.things.temperature, 6}, {"tempMaxSignHousing", &s.things.temperature, 9}} {
		t.integer(fmt.Sprintf("%s.%d.0", h, i+1), v.name, func() int {
			n := *v.p + v.plus
			if v.name == "tempMaxSignHousing" && s.cfg.Version == 1 {
				n = max(n, 0) // the one of these that can't be negative there
			}
			return n
		})
	}
}
