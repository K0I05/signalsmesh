package esssim

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Where the standards live.
const (
	devices = "1.3.6.1.4.1.1206.4.2"
	ess     = devices + ".5"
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

type treeBuilder struct {
	s   *Station
	all []*object
	// extra is on for what a basic station lacks.
	extra bool
	// row is the index of the table row being added, or 0 outside tables.
	row int
}

func (s *Station) build() {
	t := &treeBuilder{s: s}
	t.system()
	t.station()
	t.wind()
	t.temperature()
	t.precipitation()
	t.radiation()
	t.pavement()
	t.treatments()
	t.surroundings()
	slices.SortFunc(t.all, func(a, b *object) int { return slices.Compare(a.oid, b.oid) })
	s.tree = t.all
}

func (t *treeBuilder) add(oid, name string, kind gosnmp.Asn1BER, get func() any) *object {
	o := &object{name: name, oid: parseOID(oid), kind: kind, get: get}
	t.all = append(t.all, o)
	return o
}

// has says whether the station has an object. Its status is a letter for
// each version of the standard: m(andatory), o(ptional), d(eprecated),
// x (obsolete) or - (not there).
func (t *treeBuilder) has(status string) bool {
	c := t.s.cfg
	switch status[c.Version-1] {
	case 'm':
		return !c.Basic || !t.extra
	case 'o':
		return !c.Basic
	case 'd':
		return c.Older
	}
	return false
}

// ess adds an object of NTCIP 1204, in the current row, if the version has
// it. What it returns can be made writable in any case.
func (t *treeBuilder) ess(status, oid, name string, kind gosnmp.Asn1BER, get func() any) *object {
	if !t.has(status) {
		return &object{kind: kind}
	}
	at := "." + strconv.Itoa(t.row)
	if t.row > 0 {
		name += at
	}
	return t.add(ess+"."+oid+at, name, kind, get)
}

func (t *treeBuilder) num(status, oid, name string, get func() int) *object {
	return t.ess(status, oid, name, gosnmp.Integer, func() any { return get() })
}

func (t *treeBuilder) fixed(status, oid, name string, n int) *object {
	return t.num(status, oid, name, func() int { return n })
}

func (t *treeBuilder) counter(status, oid, name string, get func() uint32) {
	t.ess(status, oid, name, gosnmp.Counter32, func() any { return get() })
}

// variable is a number that can be set within a range.
func (t *treeBuilder) variable(status, oid, name string, p *int, low, high int) {
	t.num(status, oid, name, func() int { return *p }).ranged(low, high, func(n int) { *p = n })
}

func (t *treeBuilder) text(status, oid, name string, p *string) *object {
	o := t.ess(status, oid, name, gosnmp.OctetString, func() any { return []byte(*p) })
	return o.sized(0, 255, func(b []byte) { *p = string(b) })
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

func round(f float64) int { return int(math.Round(f)) }

func within(f float64, low, high int) int { return min(high, max(low, round(f))) }

// reading is what a sensor says: v as a whole number from low to high, or
// the code for no reading, which is one above high.
func (t *treeBuilder) reading(status, oid, name, sensor string, low, high int, v func() float64) {
	t.num(status, oid, name, func() int {
		if t.s.failed[sensor] {
			return high + 1
		}
		return within(v(), low, high)
	})
}

// tenths is for temperatures: -100 to 100 °C in tenths.
func (t *treeBuilder) tenths(status, oid, name, sensor string, v func() float64) {
	t.reading(status, oid, name, sensor, -1000, 1000, func() float64 { return 10 * v() })
}

const (
	noValue   = 65535
	mostLat   = 90000000
	mostLong  = 180000000
	anyLength = 65534
)

// where adds what version 4 keeps about a sensor's place, at five columns.
func (t *treeBuilder) where(prefix string, columns [5]string, p *place) {
	const v4 = "---m"
	t.variable(v4, columns[0], prefix+"Height", &p.height, -1000, 1001)
	t.variable(v4, columns[1], prefix+"Latitude", &p.latitude, -mostLat, mostLat+1)
	t.variable(v4, columns[2], prefix+"Longitude", &p.longitude, -mostLong, mostLong+1)
	t.text(v4, columns[3], prefix+"Location", &p.location)
	t.variable(v4, columns[4], prefix+"ModelInformation", &p.module, 0, 255)
}

func columns(entry string, n ...int) (out [5]string) {
	for i := range out {
		out[i] = fmt.Sprintf("%s.%d", entry, n[i])
	}
	return out
}

// Rows of the module table, by kind of equipment. The last is left out where
// there is no sprayer.
var modules = [][4]string{
	{"SignalsMesh", "smess", "", "3"},
	{"SignalsMesh", "Simulated wind sensor", "1", "2"},
	{"SignalsMesh", "Simulated thermometer and hygrometer", "1", "2"},
	{"SignalsMesh", "Simulated barometer", "1", "2"},
	{"SignalsMesh", "Simulated precipitation and visibility sensor", "1", "2"},
	{"SignalsMesh", "Simulated radiometer", "1", "2"},
	{"SignalsMesh", "Simulated road sensor", "1", "2"},
	{"SignalsMesh", "Simulated subsurface probe", "1", "2"},
	{"SignalsMesh", "Simulated air quality sensor", "1", "2"},
	{"SignalsMesh", "Simulated water level sensor", "1", "2"},
	{"SignalsMesh", "Simulated sprayer", "1", "2"},
}

var moduleOf = map[string]int{"wind": 2, "temperature": 3, "humidity": 3, "pressure": 4, "precipitation": 5, "visibility": 5,
	"radiation": 6, "road": 7, "subsurface": 8, "air quality": 9, "water level": 10, "sprayer": 11}

// system is the identity and clock that every NTCIP device has (NTCIP 1201).
func (t *treeBuilder) system() {
	s := t.s
	text := func(oid, name string, get func() string) *object {
		return t.add(oid, name, gosnmp.OctetString, func() any { return []byte(get()) })
	}
	number := func(oid, name string, get func() int) *object {
		return t.add(oid, name, gosnmp.Integer, func() any { return get() })
	}
	text(system+".1.0", "sysDescr", func() string {
		return fmt.Sprintf("SignalsMesh simulated weather station, NTCIP 1204 version %d", s.cfg.Version)
	})
	t.add(system+".2.0", "sysObjectID", gosnmp.ObjectIdentifier, func() any { return "." + ess })
	t.add(system+".3.0", "sysUpTime", gosnmp.TimeTicks, func() any { return uint32(s.clock().Sub(s.started) / (10 * time.Millisecond)) })
	for _, v := range []struct {
		oid, name string
		p         *string
	}{{".4.0", "sysContact", &s.contact}, {".5.0", "sysName", &s.cfg.Name}, {".6.0", "sysLocation", &s.site}} {
		text(system+v.oid, v.name, func() string { return *v.p }).sized(0, 255, func(b []byte) { *v.p = string(b) })
	}
	number(system+".7.0", "sysServices", func() int { return 72 })

	parts := modules
	if !s.sprays() {
		parts = parts[:len(parts)-1]
	}
	g := global + ".1"
	number(g+".1.0", "globalSetIDParameter", s.setID)
	number(g+".2.0", "globalMaxModules", func() int { return len(parts) })
	for i, m := range parts {
		n := "." + strconv.Itoa(i+1)
		if i == 0 {
			m[2] = strconv.Itoa(s.cfg.Version)
		}
		kind, _ := strconv.Atoi(m[3])
		number(g+".3.1.1"+n, "moduleNumber"+n, func() int { return i + 1 })
		t.add(g+".3.1.2"+n, "moduleDeviceNode"+n, gosnmp.ObjectIdentifier, func() any { return "." + ess })
		text(g+".3.1.3"+n, "moduleMake"+n, func() string { return m[0] })
		text(g+".3.1.4"+n, "moduleModel"+n, func() string { return m[1] })
		text(g+".3.1.5"+n, "moduleVersion"+n, func() string { return m[2] })
		number(g+".3.1.6"+n, "moduleType"+n, func() int { return kind })
	}
	c := global + ".3"
	clock := t.add(c+".1.0", "globalTime", gosnmp.Counter32, func() any { return uint32(s.utc().Unix()) })
	clock.check = func(any) gosnmp.SNMPError { return gosnmp.NoError }
	clock.set = func(v any) { s.offset = time.Unix(int64(v.(uint32)), 0).Sub(s.clock()) }
	number(c+".2.0", "globalDaylightSaving", func() int { return s.daylight }).ranged(2, 3, func(n int) { s.daylight = n })
	number(c+".4.0", "globalLocalTimeDifferential", func() int { return s.zone }).ranged(-43200, 43200, func(n int) { s.zone = n })
	for _, p := range s.places {
		p.module = 0
	}
	for name, p := range s.places {
		p.module = moduleOf[name[:strings.LastIndexByte(name, ' ')]]
	}
	for _, r := range s.road {
		r.module = moduleOf["road"]
	}
	for _, r := range s.sub {
		r.module = moduleOf["subsurface"]
	}
	if s.sprays() {
		s.treat.module = moduleOf["sprayer"]
	}
}

// setID changes whenever something lasting that can be set does.
func (s *Station) setID() int {
	b := fmt.Appendf(nil, "%s %d %q %v %d %d", s.description, s.treat.duration, s.treat.detectors, s.treat.products, s.period, s.warning)
	for _, r := range s.road {
		b = fmt.Appendf(b, " %s %d %d %d", r.location, r.kind, r.elevation, r.exposure)
	}
	for _, r := range s.sub {
		b = fmt.Appendf(b, " %s %d %d", r.location, r.kind, r.depth)
	}
	for _, name := range sensorKinds {
		for i := 1; s.places[fmt.Sprint(name, " ", i)] != nil; i++ {
			b = fmt.Appendf(b, " %v", *s.places[fmt.Sprint(name, " ", i)])
		}
	}
	for _, c := range s.cameras {
		b = fmt.Appendf(b, " %s %s", c.description, c.file)
	}
	sum := uint32(2166136261)
	for _, c := range b {
		sum = (sum ^ uint32(c)) * 16777619
	}
	return int(sum>>16 ^ sum&0xffff)
}

func (t *treeBuilder) station() {
	s := t.s
	t.fixed("mmmm", "1.2.1", "essTypeofStation", 0) // automatic
	category, description, location := "2.1.1", "2.1.2", "2.2"
	if s.cfg.FirstEdition {
		t.ess("m---", "2.1.1", "essNtcipNum", gosnmp.IPAddress, func() any { return "127.0.0.1" }).check = func(any) gosnmp.SNMPError { return gosnmp.GenErr }
		category, description, location = "2.1.2", "2.1.3", "3"
	}
	kind := 2
	if s.cfg.Mobile {
		kind = 4
	}
	t.fixed("mmmm", category, "essNtcipCategory", kind)
	t.text("mmmm", description, "essNtcipSiteDescription", &s.description)
	t.num("mmmm", location+".1", "essLatitude", func() int { return micro(s.latitude) })
	t.num("mmmm", location+".2", "essLongitude", func() int { return micro(s.longitude) })
	if s.cfg.Mobile {
		t.num("mmmm", location+".3", "essVehicleSpeed", func() int { return round(s.vehicleSpeed()) })
		t.num("mmmm", location+".4", "essVehicleBearing", func() int { return 1 + round(s.bearing+359)%360 })
		t.counter("mmmm", location+".5", "essOdometer", func() uint32 { return uint32(s.odometer) })
	}
	t.fixed("mmmm", "2.3.1", "essReferenceHeight", 3446)

	pressure := func() float64 { return 10 * s.now.Pressure }
	p := s.places["pressure 1"]
	t.num("mmmd", "2.3.2", "essPressureHeight", func() int { return p.height })
	t.reading("mmmd", "1.7.4", "essAtmosphericPressure", "pressure", 0, anyLength, pressure)
	t.fixed("---m", "2.16.1", "essNumPressureSensors", 1)
	t.inRow(1, func() {
		t.fixed("---m", "2.16.2.1.1", "essPressureSensorIndex", 1)
		t.where("essPressureSensor", columns("2.16.2.1", 2, 3, 4, 5, 6), p)
		t.reading("---m", "2.16.2.1.7", "essPressureSensorAtmosphericPressure", "pressure", 0, anyLength, pressure)
	})

	t.num("-mmm", "2.15.1", "essDoorStatus", func() int {
		if s.door {
			return 1
		}
		return 0
	})
	t.num("-mmm", "2.15.2", "essBatteryStatus", func() int { return within(math.Ceil(s.battery), 0, 100) })
	t.num("-mmm", "2.15.3", "essLineVolts", func() int {
		if s.noLine {
			return 0
		}
		return 60 // half of 120 V
	})
	t.num("---m", "2.15.9", "essStatus", func() int {
		bad := len(s.failed) > 0
		for _, r := range s.road {
			bad = bad || r.fault != 2
		}
		for _, r := range s.sub {
			bad = bad || r.fault != 2
		}
		switch {
		case s.noLine:
			return 2
		case bad:
			return 3
		}
		return 0
	})
}

func (t *treeBuilder) inRow(n int, f func()) {
	t.row = n
	f()
	t.row = 0
}

func (t *treeBuilder) wind() {
	s := t.s
	if s.cfg.Wind == 0 {
		t.fixed("-mmm", "2.4.7", "windSensorTableNumSensors", 0)
		return
	}
	first := s.places["wind 1"]
	speed := func(status, oid, name string, pick func() gust) {
		t.reading(status, oid, name, "wind", 0, anyLength, func() float64 { return 10 * pick().speed })
	}
	// North is 360: 0 is for no wind.
	direction := func(status, oid, name string, pick func() gust) {
		t.reading(status, oid, name, "wind", 0, 360, func() float64 {
			g := pick()
			if g.speed < 0.05 {
				return 0
			}
			return 1 + float64(round(g.direction+359)%360)
		})
	}
	now := func() gust { g, _, _ := s.wind(); return g }
	avg := func() gust { _, g, _ := s.wind(); return g }
	peak := func() gust { _, _, g := s.wind(); return g }
	t.num("mddd", "2.3.3", "essWindSensorHeight", func() int { return first.height })
	direction("mddd", "1.11.1", "essAvgWindDirection", avg)
	speed("mddd", "1.11.2", "essAvgWindSpeed", avg)
	speed("mddd", "1.11.41", "essMaxWindGustSpeed", peak)
	direction("mddd", "1.11.43", "essMaxWindGustDir", peak)
	situation := func() int {
		if s.failed["wind"] {
			return 2
		}
		return s.beaufort()
	}
	t.extra = !s.cfg.Mobile
	direction("mddd", "2.4.1", "essSpotWindDirection", now)
	speed("mddd", "2.4.2", "essSpotWindSpeed", now)
	t.num("mddd", "2.4.3", "essWindSituation", situation)
	t.extra = false

	t.fixed("-mmm", "2.4.7", "windSensorTableNumSensors", s.cfg.Wind)
	for i := 1; i <= s.cfg.Wind; i++ {
		p := s.places[fmt.Sprint("wind ", i)]
		// A second sensor, higher up, has a little more wind.
		more := func(pick func() gust) func() gust {
			return func() gust { g := pick(); g.speed *= 1 + 0.08*float64(i-1); return g }
		}
		t.inRow(i, func() {
			const e = "2.4.8.1"
			t.fixed("-mmm", e+".1", "windSensorIndex", i)
			t.variable("-mmm", e+".2", "windSensorHeight", &p.height, -1000, 1001)
			t.text("-mmm", e+".3", "windSensorLocation", &p.location)
			speed("-mmm", e+".4", "windSensorAvgSpeed", more(avg))
			direction("-mmm", e+".5", "windSensorAvgDirection", more(avg))
			speed("-mmm", e+".6", "windSensorSpotSpeed", more(now))
			direction("-mmm", e+".7", "windSensorSpotDirection", more(now))
			speed("-mmm", e+".8", "windSensorGustSpeed", more(peak))
			direction("-mmm", e+".9", "windSensorGustDirection", more(peak))
			t.num("-mmm", e+".10", "windSensorSituation", situation)
			t.variable("---m", e+".11", "windSensorLatitude", &p.latitude, -mostLat, mostLat+1)
			t.variable("---m", e+".12", "windSensorLongitude", &p.longitude, -mostLong, mostLong+1)
			t.fixed("---m", e+".13", "windSensorModelInformation", p.module)
		})
	}
}

func (t *treeBuilder) temperature() {
	s := t.s
	t.fixed("mmmm", "2.5.1", "essNumTemperatureSensors", s.cfg.Temperature)
	for i := 1; i <= s.cfg.Temperature; i++ {
		p := s.places[fmt.Sprint("temperature ", i)]
		t.inRow(i, func() {
			const e = "2.5.2.1"
			t.fixed("mmmm", e+".1", "essTemperatureSensorIndex", i)
			t.variable("mmmm", e+".2", "essTemperatureSensorHeight", &p.height, -1000, 1001)
			t.tenths("mmmm", e+".3", "essAirTemperature", "temperature", func() float64 { return s.now.Temperature - 0.3*float64(i-1) })
			t.variable("---m", e+".4", "essTemperatureSensorLatitude", &p.latitude, -mostLat, mostLat+1)
			t.variable("---m", e+".5", "essTemperatureSensorLongitude", &p.longitude, -mostLong, mostLong+1)
			t.text("---m", e+".6", "essTemperatureSensorLocation", &p.location)
			t.variable("---m", e+".7", "essTemperatureSensorModelInformation", &p.module, 0, 255)
		})
	}
	if s.cfg.Temperature == 0 {
		return
	}
	t.tenths("mmmm", "2.5.3", "essWetbulbTemp", "humidity", s.wetBulb)
	t.tenths("mmmm", "2.5.4", "essDewpointTemp", "humidity", s.dewpoint)
	t.tenths("mmmm", "2.5.5", "essMaxTemp", "temperature", func() float64 {
		v := s.now.Temperature
		s.past(1440, func(m minute) { v = max(v, m.high) })
		return v
	})
	t.tenths("mmmm", "2.5.6", "essMinTemp", "temperature", func() float64 {
		v := s.now.Temperature
		s.past(1440, func(m minute) { v = min(v, m.low) })
		return v
	})
	humidity := func() float64 { return s.now.Humidity }
	t.reading("mmmd", "1.13.3", "essRelativeHumidity", "humidity", 0, 100, humidity)
	t.fixed("---m", "2.6.15", "humiditySensorTableNumSensors", 1)
	t.inRow(1, func() {
		const e = "2.6.16.1"
		row := 1
		t.fixed("---m", e+".1", "humiditySensorIndex", 1)
		t.where("humiditySensor", columns(e, 2, 3, 4, 5, 6), s.places["humidity 1"])
		t.reading("---m", e+".7", "humiditySensorRelativeHumidity", "humidity", 0, 100, humidity)
		t.variable("---m", e+".8", "humiditySensorTemperatureInformation", &row, 0, 255)
		t.tenths("---m", e+".9", "humiditySensorWetbulbTemp", "humidity", s.wetBulb)
		t.tenths("---m", e+".10", "humiditySensorDewpointTemp", "humidity", s.dewpoint)
	})
}

func (t *treeBuilder) precipitation() {
	s := t.s
	const sensor = "precipitation"
	yes := func() int {
		switch {
		case s.failed[sensor]:
			return 3
		case s.now.Precipitation > 0:
			return 1
		}
		return 2
	}
	situation := func() int {
		if s.failed[sensor] {
			return 2
		}
		return s.situation()
	}
	at := func(when *time.Time) func() int {
		return func() int {
			if when.IsZero() {
				return 0
			}
			return int(when.Unix())
		}
	}
	rate := func() float64 { return s.now.Precipitation / 0.36 }
	snowfall := func() float64 {
		if s.falls() != snows {
			return 0
		}
		return s.now.Precipitation * 10 / 0.36
	}
	fallen := func(minutes int) func() float64 {
		return func() float64 { return 10 * s.fallen(minutes) }
	}
	// Snow and ice on the road are the mean of what its sensors see.
	road := func(f func(r *roadSensor) float64) func() float64 {
		return func() float64 {
			sum := 0.0
			for _, r := range s.road {
				sum += f(r)
			}
			return sum / float64(max(1, len(s.road)))
		}
	}
	beside := func() float64 { return s.adjacentSnow }
	loose := road(func(r *roadSensor) float64 { return r.snow * 0.8 })
	packed := road(func(r *roadSensor) float64 { return r.snow * 0.05 })
	ice := road(func(r *roadSensor) float64 { return r.ice })

	t.num("mmmd", "2.6.5", "essPrecipYesNo", yes)
	t.reading("mmmd", "1.13.14", "essPrecipRate", sensor, 0, anyLength, rate)
	t.num("mmmd", "2.6.8", "essPrecipitationStartTime", at(&s.event.began))
	t.num("mmmd", "2.6.9", "essPrecipitationEndTime", at(&s.event.ended))
	t.extra = true
	t.num("mmmm", "2.6.6", "essPrecipSituation", situation)
	t.reading("mmmd", "1.13.15", "essSnowfallAccumRate", sensor, 0, anyLength, snowfall)
	for i, name := range []string{"OneHour", "ThreeHours", "SixHours", "TwelveHours", "24Hours"} {
		minutes := []int{60, 180, 360, 720, 1440}[i]
		t.reading("mmmd", fmt.Sprintf("1.13.%d", 19+i), "essPrecipitation"+name, sensor, 0, anyLength, fallen(minutes))
	}
	level := func() float64 { return s.level }
	t.reading("oddd", "2.6.1", "essWaterDepth", "water level", 0, anyLength, level)
	t.reading("mmmd", "2.6.2", "essAdjacentSnowDepth", sensor, 0, 3000, beside)
	t.reading("mmmd", "2.6.3", "essRoadwaySnowDepth", sensor, 0, 3000, loose)
	t.reading("mmmd", "2.6.4", "essRoadwaySnowPackDepth", sensor, 0, 3000, packed)
	t.reading("ommd", "2.6.7", "essIceThickness", sensor, 0, anyLength, ice)
	p := s.places["precipitation 1"]
	t.variable("-mmd", "2.6.10", "precipitationSensorModelInformation", &p.module, 0, 255)

	t.fixed("-mmm", "2.6.11", "waterLevelSensorTableNumSensors", 1)
	t.inRow(1, func() {
		const e = "2.6.12.1"
		w := s.places["water level 1"]
		t.fixed("-mmm", e+".1", "waterLevelSensorIndex", 1)
		t.reading("-mmm", e+".2", "waterLevelSensorReading", "water level", 0, anyLength, level)
		t.variable("---m", e+".3", "waterLevelSensorWarningLevel", &s.warning, 0, noValue)
		t.where("waterLevelSensor", columns(e, 4, 5, 6, 7, 8), w)
		t.text("---m", e+".9", "waterLevelSensorReferencePoint", &s.reference)
	})

	// The published version 4 has the situation in column 14. Drafts did
	// not, so theirs has the later columns one place earlier.
	t.extra = false
	t.fixed("---m", "2.6.13", "precipitationSensorTableNumSensors", 1)
	t.inRow(1, func() {
		const e = "2.6.14.1"
		t.fixed("---m", e+".1", "precipitationSensorIndex", 1)
		t.where("precipitationSensor", columns(e, 2, 3, 4, 5, 6), p)
		if n := len(t.all); t.has("---m") {
			t.all[n-1].name = "precipitationSensorModelInformationV4.1"
		}
		t.variable("---m", e+".7", "precipitationSensorPeriod", &s.period, 0, 86400)
		t.reading("---m", e+".8", "precipitationSensorAdjacentSnowDepth", sensor, 0, 3000, beside)
		t.reading("---m", e+".9", "precipitationSensorRoadwaySnowDepth", sensor, 0, 3000, loose)
		t.reading("---m", e+".10", "precipitationSensorRoadwaySnowPackDepth", sensor, 0, 3000, packed)
		t.num("---m", e+".11", "precipitationSensorPrecipYesNo", yes)
		t.reading("---m", e+".12", "precipitationSensorPrecipRate", sensor, 0, anyLength, rate)
		t.reading("---m", e+".13", "precipitationSensorSnowfallAccumRate", sensor, 0, anyLength, snowfall)
		t.num("---m", e+".14", "precipitationSensorPrecipSituation", situation)
		t.reading("---m", e+".15", "precipitationSensorIceThickness", sensor, 0, anyLength, ice)
		t.num("---m", e+".16", "precipitationSensorPrecipitationStartTime", at(&s.event.began))
		t.num("---m", e+".17", "precipitationSensorPrecipitationEndTime", at(&s.event.ended))
		for i, name := range []string{"OneHour", "ThreeHours", "SixHours", "TwelveHours", "24Hours"} {
			minutes := []int{60, 180, 360, 720, 1440}[i]
			t.reading("---m", fmt.Sprintf("%s.%d", e, 18+i), "precipitationSensorPrecipitation"+name, sensor, 0, anyLength, fallen(minutes))
		}
		t.reading("---m", e+".23", "precipitationSensorPrecipitationUserDefined", sensor, 0, anyLength,
			func() float64 { return 10 * s.fallen((s.period+59)/60) })
	})
}

func (t *treeBuilder) radiation() {
	s := t.s
	const sensor = "radiation"
	t.extra = true
	defer func() { t.extra = false }()
	terrestrial := func() float64 {
		k := s.now.Temperature + 273.15
		return 5.67e-8 * k * k * k * k * (0.72 + 0.03*s.now.Cloud)
	}
	const period = 3600
	total := func() float64 {
		sum, n := 0.0, 0
		s.past(period/60, func(m minute) { sum, n = sum+m.solar, n+1 })
		return sum / float64(max(1, n))
	}
	sun := func() float64 {
		n := 0
		s.past(1440, func(m minute) {
			if m.solar > 120 {
				n++
			}
		})
		return float64(n)
	}
	t.reading("-mmd", "1.14.17", "essInstantaneousTerrestrialRadiation", sensor, -2048, 2048, terrestrial)
	t.reading("-mmd", "1.14.18", "essInstantaneousSolarRadiation", sensor, -2048, 2048, s.solar)
	// A sunny day has many times what this object can hold.
	t.reading("mddd", "1.14.24", "essSolarRadiation", sensor, 0, anyLength, func() float64 {
		sum := 0.0
		s.past(1440, func(m minute) { sum += 60 * m.solar })
		return sum
	})
	t.reading("-mmd", "1.14.25", "essTotalRadiation", sensor, -2048, 2048, total)
	t.reading("mmmd", "1.14.31", "essTotalSun", sensor, 0, 1440, sun)
	t.num("mmmd", "2.7.1", "essCloudSituation", func() int {
		switch c := s.now.Cloud; {
		case c > 7.5:
			return 1
		case c > 5.5:
			return 2
		case c > 2.5:
			return 3
		case c > 0.5:
			return 4
		}
		return 5
	})
	t.fixed("-mmm", "2.7.2", "essTotalRadiationPeriod", period)
	t.fixed("---m", "2.7.3", "radiationSensorTableNumSensors", 1)
	t.inRow(1, func() {
		const e = "2.7.4.1"
		t.fixed("---m", e+".1", "radiationSensorIndex", 1)
		t.where("radiationSensor", columns(e, 2, 3, 4, 5, 6), s.places["radiation 1"])
		t.reading("---m", e+".7", "essTotalSunV4", sensor, 0, 1440, sun)
		t.reading("---m", e+".8", "essInstantaneousTerrestrialRadiationV4", sensor, -2048, 2048, terrestrial)
		t.reading("---m", e+".9", "essInstantaneousSolarRadiationV4", sensor, -2048, 2048, s.solar)
		t.reading("---m", e+".10", "essTotalRadiationV4", sensor, -2048, 2048, total)
	})
	t.num("---m", "2.7.5", "essCloudSituationV4", func() int { return within(s.now.Cloud, 0, 8) })

	// Deprecated in version 4, which has nothing in its place.
	t.reading("mmmm", "2.8.1", "essVisibility", "visibility", 0, 1000000, func() float64 { return 10 * s.now.Visibility })
	t.num("mmmm", "2.8.3", "essVisibilitySituation", func() int {
		if s.failed["visibility"] {
			return 2
		}
		return s.sight()
	})
	t.where("visibilitySensor", columns("2.8", 4, 5, 6, 7, 8), s.places["visibility 1"])
}

func (t *treeBuilder) pavement() {
	s := t.s
	t.fixed("mmmm", "2.9.1", "numEssPavementSensors", len(s.road))
	for i, r := range s.road {
		// A sensor with a fault reads nothing.
		read := func(status, column, name string, low, high int, v func() float64) {
			t.num(status, "2.9.2.1."+column, name, func() int {
				if r.fault != 2 {
					return high + 1
				}
				return within(v(), low, high)
			})
		}
		number := func(status, column, name string, get func() int) { t.num(status, "2.9.2.1."+column, name, get) }
		t.inRow(i+1, func() {
			const e = "2.9.2.1"
			t.fixed("mmmm", e+".1", "essPavementSensorIndex", i+1)
			t.text("mmmm", e+".2", "essPavementSensorLocation", &r.location)
			t.variable("mmmm", e+".3", "essPavementType", &r.kind, 1, 9)
			t.variable("mmmm", e+".4", "essPavementElevation", &r.elevation, -1000, 1001)
			t.variable("mmmm", e+".5", "essPavementExposure", &r.exposure, 0, 101)
			t.fixed("mmmm", e+".6", "essPavementSensorType", 2) // contact, passive
			number("mmmd", "7", "essSurfaceStatus", func() int { return r.status(s.dewpoint()) })
			read("mmmm", "8", "essSurfaceTemperature", -1000, 1000, func() float64 { return 10 * r.surface })
			t.extra = true
			read("ommm", "9", "essPavementTemperature", -1000, 1000, func() float64 { return 10 * r.below })
			read("oddd", "10", "essSurfaceWaterDepth", 0, 254, func() float64 { return r.water + r.ice })
			read("ommm", "11", "essSurfaceSalinity", 0, anyLength, func() float64 { return 100000 * r.strength() })
			read("oddd", "12", "essSurfaceConductivity", 0, anyLength, func() float64 { return 0 })
			read("ommm", "13", "essSurfaceFreezePoint", -1000, 1000, func() float64 { return 10 * r.freezePoint() })
			number("ommm", "14", "essSurfaceBlackIceSignal", r.blackIce)
			t.extra = false
			number("mmmm", "15", "essPavementSensorError", func() int { return r.fault })
			t.extra = true
			read("-mmm", "16", "essSurfaceIceOrWaterDepth", 0, anyLength, func() float64 { return 10 * (r.water + r.ice) })
			read("-mmm", "17", "essSurfaceConductivityV2", 0, anyLength, func() float64 { return 10 * 1400 * r.strength() })
			t.variable("-mmm", e+".18", "pavementSensorModelInformation", &r.module, 0, 255)
			t.fixed("-mmm", e+".19", "pavementSensorTemperatureDepth", 5)
			t.extra = false
			t.variable("---m", e+".20", "pavementSensorLatitude", &r.latitude, -mostLat, mostLat+1)
			t.variable("---m", e+".21", "pavementSensorLongitude", &r.long, -mostLong, mostLong+1)
			number("---m", "22", "pavementSensorSurfaceCondition", r.condition)
			t.extra = true
			number("---m", "23", "pavementSensorForecastCondition", func() int { return s.forecast(r) })
			read("---m", "24", "pavementSensorFrictionCoefficient", 0, 100, func() float64 { return float64(r.friction()) })
			t.variable("---m", e+".25", "pavementMonitorLatitude", &r.camLat, -mostLat, mostLat+1)
			t.variable("---m", e+".26", "pavementMonitorLongitude", &r.camLong, -mostLong, mostLong+1)
			read("---m", "27", "pavementIcePercentage", 0, 100, func() float64 {
				if r.water+r.ice+r.snow < film/2 {
					return 0
				}
				return 100 * r.ice / (r.water + r.ice + r.snow)
			})
			t.extra = false
		})
	}
	t.fixed("mmmm", "2.9.3", "numEssSubSurfaceSensors", len(s.sub))
	for i, p := range s.sub {
		read := func(status, oid, name string, low, high int, v func() float64) {
			t.num(status, oid, name, func() int {
				if p.fault != 2 {
					return high + 1
				}
				return within(v(), low, high)
			})
		}
		t.inRow(i+1, func() {
			const e = "2.9.4.1"
			t.fixed("mmmm", e+".1", "essSubSurfaceSensorIndex", i+1)
			t.text("mmmm", e+".2", "essSubSurfaceSensorLocation", &p.location)
			t.variable("mmmm", e+".3", "essSubSurfaceType", &p.kind, 1, 12)
			t.variable("mmmm", e+".4", "essSubSurfaceSensorDepth", &p.depth, 0, 1001)
			read("mmmm", e+".5", "essSubSurfaceTemperature", -1000, 1000, func() float64 { return 10 * p.temperature })
			// Version 2 numbers these two one lower than the others.
			moisture, fault := e+".7", e+".8"
			if s.cfg.Version == 2 {
				moisture, fault = e+".6", e+".7"
			}
			t.extra = true
			read("ommm", moisture, "essSubSurfaceMoisture", 0, 100, func() float64 { return p.moisture })
			t.extra = false
			t.num("mmmm", fault, "essSubSurfaceSensorError", func() int { return p.fault })
			t.variable("---m", e+".9", "essSubSurfaceSensorLatitude", &p.latitude, -mostLat, mostLat+1)
			t.variable("---m", e+".10", "essSubSurfaceSensorLongitude", &p.long, -mostLong, mostLong+1)
			t.variable("---m", e+".11", "essSubSurfaceSensorModelInformation", &p.module, 0, 255)
		})
	}
}

func (t *treeBuilder) treatments() {
	s := t.s
	r := &s.treat
	if s.cfg.Mobile {
		t.reading("mmmd", "2.10.1", "essMobileFriction", "", 0, 100, func() float64 { return float64(s.road0().friction()) })
	}
	if !s.sprays() && !s.cfg.Mobile {
		return
	}
	t.fixed("mmmm", "2.11.1", "numEssTreatments", len(r.products))
	for i := range r.products {
		p := &r.products[i]
		t.inRow(i+1, func() {
			const e = "2.11.2.1"
			t.fixed("mmmm", e+".1", "essPavementTreatmentIndex", i+1)
			t.variable("mmmm", e+".2", "essPaveTreatProductType", &p.kind, 1, 14)
			t.variable("mmmm", e+".3", "essPaveTreatProductForm", &p.form, 1, 4)
			t.variable("mmmm", e+".4", "essPercentProductMix", &p.percent, 0, 100)
		})
	}
	t.variable("mmmm", "2.11.3", "essPaveTreatmentAmount", &r.amount, 0, 255)
	t.variable("mmmm", "2.11.4", "essPaveTreatmentWidth", &r.width, 0, 255)
	t.variable("---m", "2.11.20", "essPavementTreatmentLatitude", &r.latitude, -mostLat, mostLat+1)
	t.variable("---m", "2.11.21", "essPavementTreatmentLongitude", &r.longitude, -mostLong, mostLong+1)
	t.text("---m", "2.11.22", "essPavementTreatmentLocation", &r.location)
	t.variable("---m", "2.11.23", "essPavementTreatmentModelInformation", &r.module, 0, 255)
	if !s.sprays() {
		return
	}
	mode := func(status, oid, name string) {
		t.num(status, oid, name, func() int { return r.mode }).ranged(modeOff, modeAutomatic, func(n int) {
			if r.mode = n; n == modeOff {
				s.stopSpraying()
			}
		})
	}
	command := func(status, oid, name string) {
		// Only activate does something.
		t.num(status, oid, name, func() int { return r.state }).ranged(1, active, func(n int) {
			if n == active {
				s.spray()
			}
		})
	}
	when := func(p *int64) func() uint32 { return func() uint32 { return uint32(*p) } }
	mode("-mxx", "2.11.6", "ptsOperationalMode")
	command("-mxx", "2.11.7", "ptsCommandState")
	t.num("-mmm", "2.11.8", "ptsSprayerState", func() int { return r.sprayer })
	t.variable("-mmm", "2.11.9", "ptsSignalDuration", &r.duration, 0, 3600000)
	t.counter("-mmm", "2.11.10", "ptsSignalEventCount", func() uint32 { return r.signals })
	t.counter("-mmm", "2.11.11", "ptsLastSignalEvent", when(&r.lastSignal))
	t.counter("-mmm", "2.11.12", "ptsActiveEventCount", func() uint32 { return r.on })
	t.counter("-mmm", "2.11.13", "ptsInactiveEventCount", func() uint32 { return r.off })
	t.counter("-mmm", "2.11.14", "ptsLastActiveEvent", when(&r.lastOn))
	t.counter("-mmm", "2.11.15", "ptsLastInactiveEvent", when(&r.lastOff))
	t.num("-mmm", "2.11.16", "ptsError", func() int { return r.fault })
	t.ess("-mmm", "2.11.17", "ptsMonitoringDetectors", gosnmp.OctetString, func() any { return slices.Clone(r.detectors) }).
		sized(4, 4, func(b []byte) { r.detectors = b })
	mode("--mm", "2.11.18", "ptsOperationalModeV3")
	command("--mm", "2.11.19", "ptsCommandStateV3")
}

func (s *Station) road0() *roadSensor {
	if len(s.road) == 0 {
		return &roadSensor{fault: 2}
	}
	return s.road[0]
}

// surroundings is the ground, the air and the pictures.
func (t *treeBuilder) surroundings() {
	s := t.s
	t.extra = true
	defer func() { t.extra = false }()
	ground := func() int {
		r := s.road0()
		switch {
		case s.adjacentSnow > 2:
			return 16 // full cover of dry snow
		case s.adjacentSnow > 0.1:
			return 14
		case r.ice > 0.04:
			return 10
		case r.water >= 0.2:
			return 4
		case r.water >= film:
			return 3
		}
		return 2
	}
	pavement := func() int {
		r := s.road0()
		switch {
		case r.frosty():
			return 19
		case r.snow > 5:
			return 10
		case r.snow > 0.05:
			return 9
		case r.ice > 0.04:
			return 23 // black ice
		case r.water >= film:
			return 3
		}
		return 2
	}
	t.num("mmmd", "2.10.2", "essMobileObservationGroundState", ground)
	t.num("mmmd", "2.10.3", "essMobileObservationPavement", pavement)
	t.num("---m", "2.10.4", "essMobileObservationGroundStateV4", ground)
	t.num("---m", "2.10.5", "essMobileObservationPavementV4", pavement)

	const sensor = "air quality"
	gas := func(status, oid, name string, high int, v float64) {
		t.num(status, "2.12."+oid, name, func() int {
			if s.failed[sensor] || v > float64(high) {
				return high + 1
			}
			return round(v)
		})
	}
	gas("mmmm", "1", "essCO", 254, 1)             // ppm
	gas("mmmd", "2", "essCO2", anyLength, 421000) // ppb, of which the air has more than fits
	gas("mmmd", "3", "essNO", 254, 0)             // ppm
	gas("mmmm", "4", "essNO2", 254, 18)           // ppb
	gas("mmmm", "5", "essSO2", anyLength, 3)      // ppb
	gas("mmmd", "6", "essO3", 254, 3100)          // parts per hundred billion: more than fits
	gas("mmmm", "7", "essPM10", anyLength, 22)    // µg/m3
	gas("---m", "9", "essPM25", anyLength, 9)     // µg/m3
	gas("---m", "13", "essCO2V4", anyLength, 421) // ppm
	gas("---m", "14", "essNOV4", 254, 12)         // ppb
	gas("---m", "15", "essO3V4", anyLength, 31)   // ppb
	t.fixed("---m", "2.12.10", "airQualitySensorTableNumSensors", 1)
	t.inRow(1, func() {
		const e = "2.12.11.1"
		t.fixed("---m", e+".1", "airQualitySensorIndex", 1)
		t.where("airQualitySensor", columns(e, 2, 3, 4, 5, 6), s.places["air quality 1"])
	})

	t.fixed("-mmm", "2.14.1", "essSnapshotNumberOfCameras", len(s.cameras))
	for i, c := range s.cameras {
		t.inRow(i+1, func() {
			const e = "2.14.2.1"
			t.fixed("-mmm", e+".1", "essSnapshotCameraIndex", i+1)
			t.text("-mmm", e+".2", "essSnapshotCameraDescription", &c.description).sized(1, 255, func(b []byte) { c.description = string(b) })
			t.ess("-mmm", e+".3", "essSnapshotCameraStoragePath", gosnmp.OctetString, func() any { return []byte(c.path) })
			t.num("-mmm", e+".4", "essSnapshotCameraCommand", func() int {
				if c.until.IsZero() {
					return 1
				}
				return 2
			}).ranged(1, 2, func(n int) {
				if n == 2 {
					s.capture(c)
				}
			})
			t.num("-mmm", e+".5", "essSnapshotCameraError", func() int { return c.fault })
			o := t.text("--mm", e+".6", "essSnapshotCameraFilename", &c.file)
			size := o.check
			o.check = func(v any) gosnmp.SNMPError {
				if e := size(v); e != gosnmp.NoError {
					return e
				}
				if !goodName(v.([]byte)) {
					return gosnmp.GenErr
				}
				return gosnmp.NoError
			}
		})
	}
}
