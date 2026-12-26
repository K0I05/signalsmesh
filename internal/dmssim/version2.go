package dmssim

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/gosnmp/gosnmp"
)

// What a version 2 sign has that a version 1 sign doesn't.

// Temperatures in the cabinet, °C. Past the critical ones the sign goes
// dark, though it goes on as if it showed its message.
const (
	warmCabinet  = 60
	hotCabinet   = 75
	coldCabinet  = -30
	frostCabinet = -40
)

func (s *Sign) critical() bool { return s.cfg.Version > 1 && s.beyond(frostCabinet, hotCabinet) != 0 }

// temperatures are those of the cabinet, the sign's housing and outside.
func (s *Sign) temperatures() []int {
	return []int{s.faults.cabinetTemp, s.things.temperature + 7, s.things.temperature}
}

// limit is what a limit for the cabinet is for another sensor: the housing
// and the weather may go further.
func limit(sensor, n int) int {
	if sensor > 0 {
		return n * 6 / 5
	}
	return n
}

// beyond is a bit per sensor that is outside the limits.
func (s *Sign) beyond(low, high int) byte {
	b := byte(0)
	for i, n := range s.temperatures() {
		if n < limit(i, low) || n > limit(i, high) {
			b |= 1 << i
		}
	}
	return b
}

func (s *Sign) activateName() string {
	// Version 2 gave two of them better names.
	switch {
	case s.cfg.Version > 1 && s.activateError == actStatus:
		return "messageStatus"
	case s.cfg.Version > 1 && s.activateError == actMemoryType:
		return "messageMemoryType"
	}
	return activateNames[s.activateError]
}

func (s *Sign) initVersion2() {
	for n := 1; n <= 255; n++ {
		s.blank = append(s.blank, row{priority: n, status: statusValid})
	}
	// Rows for more fonts start without the states, so that software for
	// version 1 can fill them.
	for _, f := range s.fonts {
		if f.status = tablePermanent; f.height == 0 {
			f.status = tableUnmanaged
		}
	}
	if s.cfg.Kind == "char" {
		s.fonts = append(s.fonts, &font{number: 2, status: tableUnmanaged})
	}
	for n := 1; n <= maxGraphics && s.cfg.Kind == "full"; n++ {
		s.graphics = append(s.graphics, newGraphic(n))
	}
	switch s.marks.scheme {
	case schemeAmber:
		s.defs.foreground = 1
	case schemeShades:
		s.defs.foreground = 255
	case schemeFull:
		s.defs.foreground = int(amber)
	}
}

// fixedMessage finishes a row that the sign fills in by itself. Requests to
// change it are refused as such, not as if it weren't there.
func (t *treeBuilder) fixedMessage(memory int, columns []*object, status *object) {
	s := t.s
	for _, o := range columns {
		o.check = func(any) gosnmp.SNMPError { return gosnmp.GenErr }
	}
	status.check = func(any) gosnmp.SNMPError { return gosnmp.BadValue }
	if memory == memSchedule {
		// This one takes the place of the scheduled message's own.
		columns[len(columns)-1].ranged(1, 255, func(n int) { s.schedulePriority = n })
	}
}

// messageStates has the refusals of version 2's state machine: asking for
// the state a row is in is fine, and a wrong one is a bad value.
func (t *treeBuilder) messageStates(status *object, r *row, memory int) {
	s := t.s
	status.check = func(v any) gosnmp.SNMPError {
		n, ok := v.(int), false
		switch r.status {
		case statusNotUsed:
			if n == statusModifyReq && s.freeMemory(memory) <= 0 {
				return gosnmp.GenErr
			}
			ok = n == statusNotUsedReq || n == statusModifyReq
		case statusModifying:
			ok = n == statusNotUsedReq || n == statusModifyReq || n == statusValidateReq
		case statusValidating:
			ok = n == statusNotUsedReq
		default:
			ok = n == statusNotUsedReq || n == statusModifyReq
		}
		if !ok {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
}

// tableStatus is the state of a font or graphic. Working out its checksum
// takes no time here, so it never reads calculatingID.
func (t *treeBuilder) tableStatus(oid, name, row string, p *int, shown, complete func() bool, unmanaged bool) {
	o := t.integer(oid, name, func() int {
		if *p == tableReady && shown() {
			return tableInUse
		}
		return *p
	})
	o.row, o.state, o.order = row, true, 1
	o.check = func(v any) gosnmp.SNMPError {
		allowed := []int{tableNotUsedReq, tableModifyReq}
		now := o.get().(int)
		switch now {
		case tableInUse, tablePermanent:
			return gosnmp.BadValue
		case tableModifying, tableReady:
			allowed = append(allowed, tableReadyReq)
		}
		if unmanaged && now != tableReady {
			allowed = append(allowed, tableUnmanagedReq)
		}
		if !slices.Contains(allowed, v.(int)) {
			return gosnmp.BadValue
		}
		if v.(int) == tableReadyReq && !complete() {
			return gosnmp.GenErr
		}
		return gosnmp.NoError
	}
	o.set = func(v any) {
		*p = map[int]int{tableNotUsedReq: tableNotUsed, tableModifyReq: tableModifying, tableReadyReq: tableReady, tableUnmanagedReq: tableUnmanaged}[v.(int)]
	}
}

// otherColor is a color of the ten on a sign that has other ones: it reads
// as the closest and can't be set.
func (t *treeBuilder) otherColor(oid, name string, p *int) {
	t.integer(oid, name, func() int {
		r, g, b := t.s.marks.byDefault(*p).parts()
		best, least := 0, 1<<30
		for i, c := range tenColors {
			r2, g2, b2 := c.parts()
			if d := (r-r2)*(r-r2) + (g-g2)*(g-g2) + (b-b2)*(b-b2); d < least {
				best, least = i, d
			}
		}
		return best
	}).check = func(any) gosnmp.SNMPError { return gosnmp.GenErr }
}

// colorOctets is a default color as its version 2 object has it.
func (s *Sign) colorOctets(n int) []byte {
	if s.marks.scheme == schemeFull {
		return []byte{byte(n >> 16), byte(n >> 8), byte(n)}
	}
	return []byte{byte(n)}
}

func (t *treeBuilder) version2() {
	s := t.s
	bit := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}
	mono := make([]byte, 6)
	if s.marks.scheme == schemeAmber || s.marks.scheme == schemeShades {
		copy(mono, colorBytes([]rgb{amber, 0}))
	}
	t.octets(dms+".2.7.0", "monochromeColor", func() []byte { return mono })
	t.constant(dms+".3.5.0", "fontMaxCharacterSize", (s.cfg.Width*s.cfg.Height+7)/8)

	m, d := dms+".4", &s.defs
	t.constant(m+".11.0", "dmsColorScheme", s.marks.scheme)
	for i, c := range []struct {
		name string
		p    *int
		at   *int
	}{{"defaultBackgroundRGB", &d.background, &s.atShow.background}, {"defaultForegroundRGB", &d.foreground, &s.atShow.foreground}} {
		o := t.octets(fmt.Sprintf("%s.%d.0", m, 12+i), c.name, func() []byte { return s.colorOctets(*c.p) })
		size := len(s.colorOctets(0))
		value := func(b []byte) (n int) {
			for _, x := range b {
				n = n<<8 | int(x)
			}
			return n
		}
		o.sized(size, size, func(b []byte) { *c.p = value(b) }).also(func(v any) bool {
			_, ok := s.marks.numbered(value(v.([]byte)))
			return ok || s.marks.scheme == schemeFull
		})
		t.octets(fmt.Sprintf("%s.%d.0", m, 24+i), c.name+"Activate", func() []byte { return s.colorOctets(*c.at) })
	}
	// The first tag is the lowest bit of the first octet, as in the maps of
	// failed pixels and sensors.
	tags := uint32(1<<29-1) &^ (1 << 8) // all but the maker's own
	if s.marks.charHeight > 0 {
		tags &^= 1 << 4 // graphics
	}
	if s.marks.charWidth > 0 {
		tags &^= 1<<9 | 1<<13 // moving text, character spacing
	}
	t.octets(m+".14.0", "dmsSupportedMultiTags", func() []byte { return []byte{byte(tags), byte(tags >> 8), byte(tags >> 16), byte(tags >> 24)} })
	t.constant(m+".15.0", "dmsMaxNumberPages", s.marks.maxPages)
	t.constant(m+".16.0", "dmsMaxMultiStringLength", maxMulti)
	for i, c := range []struct {
		name string
		p    *int
	}{{"FlashOn", &s.atShow.flashOn}, {"FlashOff", &s.atShow.flashOff}, {"Font", &s.atShow.font}, {"JustificationLine", &s.atShow.line},
		{"JustificationPage", &s.atShow.page}, {"PageOnTime", &s.atShow.pageOn}, {"PageOffTime", &s.atShow.pageOff}} {
		t.integer(fmt.Sprintf("%s.%d.0", m, 17+i), "default"+c.name+"Activate", func() int { return *c.p })
	}

	t.octets(dms+".6.24.0", "dmsActivateErrorMsgCode", func() []byte { return slices.Clone(s.triedCode[:]) })
	t.constant(dms+".6.25.0", "dmsActivateMessageState", 1) // changes at once

	// Subsystems, each with a map of the failed ones and a table.
	e := dms + ".9.7"
	text := func(oid, name, v string) { t.octets(oid, name, func() []byte { return []byte(v) }) }
	number := func(oid, name string, get func() int) { t.integer(oid, name, get) }
	rows := func(mapAt, table int, prefix string, names []string, failed func(i int) bool, one func(i int, col func(c int, name string) (string, string))) {
		size := (len(names) + 7) / 8
		t.octets(fmt.Sprintf("%s.%d.0", e, mapAt), prefix+map[bool]string{true: "FailureStatusMap", false: "StatusMap"}[prefix == "dmsPower"], func() []byte {
			b := make([]byte, size)
			for i := range names {
				b[i/8] |= byte(bit(failed(i))) << (i % 8)
			}
			return b
		})
		t.constant(fmt.Sprintf("%s.%d.0", e, table-1), prefix+"NumRows", len(names))
		for i, name := range names {
			col := func(c int, column string) (string, string) {
				return fmt.Sprintf("%s.%d.1.%d.%d", e, table, c, i+1), fmt.Sprintf("%s%s.%d", prefix, column, i+1)
			}
			oid, column := col(1, "Index")
			t.constant(oid, column, i+1)
			oid, column = col(2, "Description")
			text(oid, column, name)
			one(i, col)
		}
	}
	status := func(failed bool) int { return 2 + bit(failed) } // noError or fail
	noPower := func(i int) bool { return i == 0 && s.faults.power }
	rows(11, 13, "dmsPower", []string{"Line power", "Batteries", "Pixel supply"}, noPower, func(i int, col func(int, string) (string, string)) {
		oid, name := col(3, "MfrStatus")
		text(oid, name, "")
		oid, name = col(4, "Status")
		number(oid, name, func() int { return status(noPower(i)) })
		oid, name = col(5, "Voltage")
		number(oid, name, func() int {
			if noPower(i) {
				return 0
			}
			return []int{12000, 1280, 1200}[i]
		})
		oid, name = col(6, "Type")
		t.constant(oid, name, []int{2, 5, 6}[i])
	})
	names := make([]string, fans)
	for i := range names {
		names[i] = "Fan " + strconv.Itoa(i+1)
	}
	broken := func(i int) bool { return s.fanBits>>i&1 == 1 }
	rows(14, 17, "dmsClimateCtrl", names, broken, func(i int, col func(int, string) (string, string)) {
		oid, name := col(3, "MfrStatus")
		text(oid, name, "")
		oid, name = col(4, "ErrorStatus")
		number(oid, name, func() int { return status(broken(i)) })
		oid, name = col(5, "OnStatus")
		number(oid, name, func() int { return bit(s.faults.cabinetTemp > 30 || !s.climateEnd[i].IsZero()) })
		oid, name = col(6, "TestActivation")
		end := &s.climateEnd[i]
		t.integer(oid, name, func() int { return status(!end.IsZero()) }).valued(func(n int) {
			if *end = s.clock().Add(s.cfg.TestTime); n == 2 {
				*end = s.fanTestEnd // zero, or the end of the test of all fans
			}
		}, 2, 3)
		oid, name = col(7, "AbortReason")
		text(oid, name, "")
		oid, name = col(8, "Type")
		t.constant(oid, name, 2) // ventilation
	})
	t.pixels(e)
	none := func(int, func(int, string) (string, string)) {}
	t.constant(e+".23.0", "dmsLampNumRows", 0)
	rows(25, 27, "dmsDrum", nil, func(int) bool { return false }, none)
	rows(28, 30, "dmsLightSensor", []string{"Front photocell"}, func(int) bool { return s.faults.photocell }, func(i int, col func(int, string) (string, string)) {
		oid, name := col(3, "CurrentReading")
		number(oid, name, func() int {
			if s.faults.photocell {
				return 0
			}
			return s.light.photocell * 65535 / maxPhotocell
		})
		oid, name = col(4, "Status")
		number(oid, name, func() int { return status(s.faults.photocell) })
	})
	rows(31, 33, "dmsHumiditySensor", []string{"Sign housing"}, func(int) bool { return false }, func(i int, col func(int, string) (string, string)) {
		oid, name := col(3, "CurrentReading")
		number(oid, name, func() int { return s.humidity })
		oid, name = col(4, "Status")
		t.constant(oid, name, 2)
	})
	rows(34, 36, "dmsTempSensor", []string{"Cabinet", "Sign housing", "Outside"}, func(int) bool { return false }, func(i int, col func(int, string) (string, string)) {
		oid, name := col(3, "CurrentReading")
		number(oid, name, func() int { return s.temperatures()[i] })
		for c, v := range []int{warmCabinet, coldCabinet, hotCabinet, frostCabinet} {
			oid, name = col(4+c, []string{"HighWarningTemperature", "LowWarningTemperature", "HighCriticalTemperature", "LowCriticalTemperature"}[c])
			t.constant(oid, name, limit(i, v))
		}
		oid, name = col(8, "Status")
		t.constant(oid, name, 2)
	})
	t.constant(e+".37.0", "dmsTempSensorHighestCriticalTempThreshold", limit(1, hotCabinet))
	t.constant(e+".38.0", "dmsTempSensorLowestCriticalTempThreshold", limit(1, frostCabinet))
	t.octets(dms+".9.9.7.0", "tempSensorWarningMap", func() []byte { return []byte{s.beyond(coldCabinet, warmCabinet)} })
	t.octets(dms+".9.9.8.0", "tempSensorCriticalTempMap", func() []byte { return []byte{s.beyond(frostCabinet, hotCabinet)} })
	t.graphics()
}

// pixels adds the map of failed pixels, in blocks.
func (t *treeBuilder) pixels(e string) {
	s := t.s
	const block = 400
	size := (s.cfg.Width*s.cfg.Height + 7) / 8
	for i := 0; i*block < size; i++ {
		n := strconv.Itoa(i + 1)
		t.constant(e+".18.1.1."+n, "dmsPixelStatusIndex."+n, i+1)
		t.octets(e+".18.1.2."+n, "dmsPixelStatus."+n, func() []byte {
			b := make([]byte, size)
			for _, f := range s.pixelRows {
				at := (f.y-1)*s.cfg.Width + f.x - 1
				b[at/8] |= 1 << (at % 8)
			}
			return b[i*block : min((i+1)*block, size)]
		})
	}
	for i, name := range []string{"dmsPixelFailureTestRows", "dmsPixelFailureMessageRows"} {
		t.integer(fmt.Sprintf("%s.%d.0", e, 19+i), name, func() int {
			n := 0
			for _, r := range s.pixelRows {
				if r.kind == 2+i {
					n++
				}
			}
			return n
		})
	}
}

func (t *treeBuilder) graphics() {
	s := t.s
	g := dms + ".10"
	// Room for a graphic that covers the sign in its best colors.
	full := graphic{width: s.cfg.Width, height: min(s.cfg.Height, 255), kind: s.marks.scheme}
	blocks := min((full.size()+graphicBlock-1)/graphicBlock, 255)
	t.constant(g+".1.0", "dmsGraphicMaxEntries", len(s.graphics))
	t.integer(g+".2.0", "dmsGraphicNumEntries", func() int {
		n := 0
		for _, x := range s.graphics {
			if x.status != tableNotUsed {
				n++
			}
		}
		return n
	})
	t.constant(g+".3.0", "dmsGraphicMaxSize", blocks*graphicBlock)
	t.add(g+".4.0", "availableGraphicMemory", gosnmp.Counter32, func() any {
		n := len(s.graphics) * blocks * graphicBlock
		for _, x := range s.graphics {
			if x.status != tableNotUsed {
				n -= x.size()
			}
		}
		return uint32(max(n, 0))
	})
	t.constant(g+".5.0", "dmsGraphicBlockSize", graphicBlock)
	for i, x := range s.graphics {
		n := strconv.Itoa(i + 1)
		r := g + ".6.1"
		first := len(t.all)
		// Another size or kind makes the bitmap void.
		shape := func(column int, name string, p *int) *object {
			return t.integer(fmt.Sprintf("%s.%d.%s", r, column, n), name+"."+n, func() int { return *p }).valued(func(v int) {
				if v != *p {
					*p, x.bits = v, nil
				}
			})
		}
		upTo := func(o *object, most int) {
			o.check = func(v any) gosnmp.SNMPError {
				if v.(int) < 1 || v.(int) > most {
					return gosnmp.BadValue
				}
				return gosnmp.NoError
			}
		}
		t.constant(r+".1."+n, "dmsGraphicIndex."+n, i+1)
		t.variable(r+".2."+n, "dmsGraphicNumber."+n, &x.number, 1, 255).check = func(v any) gosnmp.SNMPError {
			if v.(int) < 1 || v.(int) > 255 || slices.ContainsFunc(s.graphics, func(o *graphic) bool { return o != x && o.number == v.(int) }) {
				return gosnmp.BadValue
			}
			return gosnmp.NoError
		}
		t.octets(r+".3."+n, "dmsGraphicName."+n, func() []byte { return []byte(x.name) }).sized(0, 64, func(b []byte) { x.name = string(b) })
		upTo(shape(4, "dmsGraphicHeight", &x.height), min(s.cfg.Height, 255))
		upTo(shape(5, "dmsGraphicWidth", &x.width), s.cfg.Width)
		shape(6, "dmsGraphicType", &x.kind).check = func(v any) gosnmp.SNMPError {
			// One bit per pixel, the sign's own colors, or on a sign with
			// full color the ten.
			if k := v.(int); k == schemeAmber || k == s.marks.scheme || k == schemeTen && s.marks.scheme == schemeFull {
				return gosnmp.NoError
			}
			return gosnmp.BadValue
		}
		t.integer(r+".7."+n, "dmsGraphicID."+n, x.id)
		t.variable(r+".8."+n, "dmsGraphicTransparentEnabled."+n, &x.transparent, 0, 1)
		t.octets(r+".9."+n, "dmsGraphicTransparentColor."+n, func() []byte { return x.through }).
			sized(1, 3, func(b []byte) { x.through = b }).also(func(v any) bool { return len(v.([]byte)) != 2 })
		for b := range blocks {
			k := n + "." + strconv.Itoa(b+1)
			t.constant(g+".7.1.1."+k, "dmsGraphicBitmapIndex."+k, i+1)
			t.constant(g+".7.1.2."+k, "dmsGraphicBlockNumber."+k, b+1)
			at := b * graphicBlock
			t.octets(g+".7.1.3."+k, "dmsGraphicBlockBitmap."+k, func() []byte {
				out := make([]byte, graphicBlock)
				if at < len(x.bits) {
					copy(out, x.bits[at:])
				}
				return out
			}).sized(0, graphicBlock, func(v []byte) {
				if need := at + graphicBlock; len(x.bits) < need {
					x.bits = append(x.bits, make([]byte, need-len(x.bits))...)
				}
				clear(x.bits[at+copy(x.bits[at:at+graphicBlock], v) : at+graphicBlock])
			}).order = 1 // after a new size in the same request
		}
		for _, o := range t.all[first:] {
			o.inRow("graphic "+n, func() bool { return x.status == tableModifying })
		}
		t.tableStatus(r+".10."+n, "dmsGraphicStatus."+n, "graphic "+n, &x.status, func() bool { return s.showing.graphics[x] },
			func() bool { return x.size() <= blocks*graphicBlock }, false)
	}
}
