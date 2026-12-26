package ntcip

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NTCIP 1213 objects, as versions 2 (02.20) and 3 (03.37) number them.
const (
	elms          = devices + ".13"
	zoneOfDevices = elms + ".9.1.1" // elmsZoneLogicalDeviceIDEntry
	photocell     = elms + ".10.1.0"
	photocells    = elms + ".10.3.1" // photocellEntry, version 3

	// The first of the values that stand for a missing reading.
	noTemperature = 1501
	noVoltage     = 660001
	noLampCurrent = 10000001
	noCurrent     = 100001 // of circuits and services
	noPower       = 1000000001
	noLightLevel  = 100001
)

// lightTable is a table of things that can be switched. A draft from before
// version 2, still found as MIB file 1213v0219, has one column more, so the
// columns from cut on are one further there.
type lightTable struct {
	name, entry string // name is what streams start with
	cut         int
	mode        int // column of the switch mode; its duration follows, but not for luminaires
	time, dim   int
}

var (
	lampTable    = lightTable{"light", elms + ".2.1.1", 5, 4, 24, 18}
	serviceTable = lightTable{"service", elms + ".3.1.1", 4, 6, 7, 22}
	circuitTable = lightTable{"circuit", elms + ".4.1.1", 4, 6, 7, 22}
	zoneTable    = lightTable{"zone", elms + ".5.1.1", 4, 5, 6, 11}
	lightTables  = []*lightTable{&lampTable, &serviceTable, &circuitTable, &zoneTable}
)

// lighting is what a client knows of a lighting controller.
type lighting struct {
	rows      map[*lightTable][]int
	draft     bool
	found     time.Time
	described bool // LightingAttributes gave it
}

func (l *lighting) at(t *lightTable, col, row int) string {
	if l.draft && col >= t.cut {
		col++
	}
	return fmt.Sprintf("%s.%d.%d", t.entry, col, row)
}

const (
	lampOn          = 5
	lampCondition   = 6
	lampBurning     = 7
	lampPole        = 8
	lampTemperature = 9
	lampHours       = 12
	lampVoltage     = 20
	lampCurrent     = 21
	lampBallast     = 22
	lampStarter     = 23
	lampEnergy      = 27

	// Circuits and services share these.
	feedCondition   = 9
	feedVoltages    = 10 // to 15
	feedCurrent     = 16
	feedPower       = 17
	feedGroundFault = 24

	serviceBreaker = 25
	serviceArc     = 26
	serviceOn      = 28
	circuitLeakage = 25
	circuitBreaker = 28
	circuitArc     = 29
	circuitOn      = 41
	circuitEnergy  = 49 // never set back
	circuitEnergy2 = 47 // since it was set back
)

var (
	phasePairs  = []string{"ab", "bc", "ca", "an", "bn", "cn"}
	switchModes = names("permanent_on", "permanent_off", "schedule", "transitory_on", "transitory_off", "timed_on", "timed_off", "none", "adaptive")
	dayOrNight  = names("day", "night", "no_communication")
)

// Values of a switch mode.
const (
	permanentOn = iota + 1
	permanentOff
	bySchedule
	transitoryOn
	transitoryOff
	timedOn
	timedOff
	noSchedule
)

// faultsShown is how many lines the list of faults has at most.
const faultsShown = 30

func (c *Client) findLights() error {
	if c.lights != nil && time.Since(c.lights.found) < recheck {
		return nil
	}
	l := &lighting{rows: map[*lightTable][]int{}, found: time.Now()}
	total := 0
	for _, t := range lightTables {
		found, err := c.column(t.entry + ".1")
		if err != nil {
			return err
		}
		for index := range found {
			if n, err := strconv.Atoi(index); err == nil {
				l.rows[t] = append(l.rows[t], n)
			}
		}
		slices.Sort(l.rows[t])
		total += len(l.rows[t])
	}
	if total == 0 {
		return errors.New("the device answers but has no lights, circuits or zones (NTCIP 1213)")
	}
	// The pole identifier is a text and the stagger interval next to it a
	// number, which tells the draft from the published standard.
	if lamps := l.rows[&lampTable]; len(lamps) > 0 {
		pole, stagger := l.at(&lampTable, 25, lamps[0]), l.at(&lampTable, 26, lamps[0])
		v, err := c.get(pole, stagger)
		if err != nil {
			return err
		}
		_, text := v.bytes(stagger)
		_, number := v.num(pole)
		l.draft = text && number
	}
	c.lights = l
	return nil
}

// ReadLights reads a lighting controller: luminaires, luminaires_on,
// luminaire_faults, photocell and light_level (lux, or what the sensor
// measures); for each light light<n>.on, .level (percent, 0 when it is out),
// .status, .temperature, .voltage, .current, .energy (kWh) and .burn_hours;
// for circuits and services .on, .status, .breaker, .voltage_an and so on,
// .current, .power (kW), .energy and .leakage (mA); for zones .switch_mode
// and .level; and error and faults, a line for each thing that is wrong.
// With a list of lights, only those get streams of their own; the numbers
// and faults are still about all of them.
func (c *Client) ReadLights(only []int) (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.findLights(); err != nil {
		return nil, []error{err}
	}
	l := c.lights
	var errs []error
	for _, n := range only {
		if !slices.Contains(l.rows[&lampTable], n) {
			errs = append(errs, fmt.Errorf("the controller has no light %d", n))
		}
	}
	shown := func(n int) bool { return len(only) == 0 || slices.Contains(only, n) }

	var ask []string
	add := func(t *lightTable, row int, cols ...int) {
		for _, col := range cols {
			ask = append(ask, l.at(t, col, row))
		}
	}
	for _, n := range l.rows[&lampTable] {
		add(&lampTable, n, lampOn, lampCondition, lampBurning, lampPole, lampBallast, lampStarter, lampTable.dim)
		if shown(n) {
			add(&lampTable, n, lampTemperature, lampHours, lampVoltage, lampCurrent)
			if !l.draft {
				add(&lampTable, n, lampEnergy)
			}
		}
	}
	feed := []int{feedCondition, feedVoltages, feedVoltages + 1, feedVoltages + 2, feedVoltages + 3, feedVoltages + 4, feedVoltages + 5, feedCurrent, feedPower, feedGroundFault}
	for _, n := range l.rows[&serviceTable] {
		add(&serviceTable, n, append(feed, serviceBreaker, serviceArc, serviceOn)...)
	}
	for _, n := range l.rows[&circuitTable] {
		add(&circuitTable, n, append(feed, circuitLeakage, circuitBreaker, circuitArc, circuitOn)...)
		if !l.draft {
			add(&circuitTable, n, circuitEnergy, circuitEnergy2)
		}
	}
	for _, n := range l.rows[&zoneTable] {
		add(&zoneTable, n, zoneTable.mode, zoneTable.dim)
	}
	sensor, sensor2, lux := photocell, photocells+".2.1", photocells+".4.1"
	if !l.draft {
		ask = append(ask, sensor, sensor2, lux)
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, append(errs, err)
	}

	out := map[string]any{}
	var faults []string
	r := reader{l, v, out}
	if s, ok := v.num(sensor); ok {
		out["photocell"] = dayOrNight(s)
	} else if s, ok := v.num(sensor2); ok {
		out["photocell"] = dayOrNight(s)
	}
	if out["photocell"] == "no_communication" {
		faults = append(faults, "Light sensor: no communication")
	}
	if n, ok := v.num(lux); ok && n < noLightLevel {
		out["light_level"] = float64(n)
	}
	for _, n := range l.rows[&serviceTable] {
		if s := r.feed(&serviceTable, n, serviceBreaker, serviceArc, serviceOn); s != "" {
			faults = append(faults, fmt.Sprintf("Service %d: %s", n, s))
		}
	}
	for _, n := range l.rows[&circuitTable] {
		if s := r.feed(&circuitTable, n, circuitBreaker, circuitArc, circuitOn); s != "" {
			faults = append(faults, fmt.Sprintf("Circuit %d: %s", n, s))
		}
		name := fmt.Sprintf("circuit%d", n)
		if x, ok := v.num(l.at(&circuitTable, circuitLeakage, n)); ok && x < noCurrent {
			out[name+".leakage"] = float64(x)
		}
		if !r.scaled(name+".energy", l.at(&circuitTable, circuitEnergy, n), 1000, noPower) {
			r.scaled(name+".energy", l.at(&circuitTable, circuitEnergy2, n), 1000, noPower)
		}
	}
	lit, wrong := 0, 0
	for _, n := range l.rows[&lampTable] {
		on, problems := r.lamp(n, shown(n))
		if on {
			lit++
		}
		if problems != "" {
			wrong++
			faults = append(faults, fmt.Sprintf("Light %d: %s", n, problems))
		}
	}
	out["luminaires"], out["luminaires_on"], out["luminaire_faults"] = float64(len(l.rows[&lampTable])), float64(lit), float64(wrong)
	for _, n := range l.rows[&zoneTable] {
		name := fmt.Sprintf("zone%d", n)
		if x, ok := v.num(l.at(&zoneTable, zoneTable.mode, n)); ok {
			out[name+".switch_mode"] = switchModes(x)
		}
		if x, ok := v.num(l.at(&zoneTable, zoneTable.dim, n)); ok {
			out[name+".level"] = float64(x)
		}
	}
	out["error"] = len(faults) > 0
	if more := len(faults) - faultsShown; more > 0 {
		faults = append(faults[:faultsShown:faultsShown], fmt.Sprintf("and %d more", more))
	}
	out["faults"] = strings.Join(faults, "\n")
	return out, errs
}

// reader turns the answers of a lighting controller into streams.
type reader struct {
	*lighting
	v   values
	out map[string]any
}

// scaled reports a reading, unless it is one of the values from missing on
// that stand for none.
func (r reader) scaled(stream, oid string, by float64, missing int64) bool {
	n, ok := r.v.num(oid)
	if ok = ok && n < missing; ok {
		r.out[stream] = float64(n) / by
	}
	return ok
}

// is says whether an object has a value.
func (r reader) is(t *lightTable, col, row int, value int64) bool {
	n, ok := r.v.num(r.at(t, col, row))
	return ok && n == value
}

const cutOff = "no_communication"

func status(problems []string) string {
	if len(problems) == 0 {
		return "ok"
	}
	return strings.Join(problems, ", ")
}

func (r reader) lamp(n int, show bool) (lit bool, problems string) {
	is := func(col int, value int64) bool { return r.is(&lampTable, col, n, value) }
	on := is(lampOn, 1)
	lit = is(lampBurning, 1)
	level, hasLevel := r.v.num(r.at(&lampTable, lampTable.dim, n))
	var wrong []string
	if is(lampCondition, 5) || is(lampBurning, 3) {
		wrong = []string{cutOff}
	} else {
		for _, f := range []struct {
			name string
			is   bool
		}{{"lamp_failed", is(lampCondition, 2)}, {"cycling", is(lampCondition, 3) || is(lampCondition, 4)}, {"ballast_failed", is(lampBallast, 2)},
			{"starter_failed", is(lampStarter, 2)}, {"pole_tilted", is(lampPole, 2)}} {
			if f.is {
				wrong = append(wrong, f.name)
			}
		}
		// Switched on and nothing wrong with it, but no light: no power.
		if len(wrong) == 0 && on && is(lampBurning, 2) && level > 0 {
			wrong = []string{"dark"}
		}
	}
	if len(wrong) > 0 {
		problems = strings.Join(wrong, ", ")
	}
	if !show {
		return lit, problems
	}
	name := fmt.Sprintf("light%d", n)
	r.out[name+".status"] = status(wrong)
	r.out[name+".on"] = on
	switch {
	case is(lampBurning, 2):
		r.out[name+".level"] = 0.0
	case lit && hasLevel:
		r.out[name+".level"] = float64(level)
	}
	r.scaled(name+".temperature", r.at(&lampTable, lampTemperature, n), 10, noTemperature)
	r.scaled(name+".burn_hours", r.at(&lampTable, lampHours, n), 3600, math.MaxInt64)
	r.scaled(name+".voltage", r.at(&lampTable, lampVoltage, n), 1000, noVoltage)
	r.scaled(name+".current", r.at(&lampTable, lampCurrent, n), 1000, noLampCurrent)
	r.scaled(name+".energy", r.at(&lampTable, lampEnergy, n), 1000, noPower)
	return lit, problems
}

// feed is a circuit or service.
func (r reader) feed(t *lightTable, n, breaker, arc, on int) (problems string) {
	name := fmt.Sprintf("%s%d", t.name, n)
	var wrong []string
	switch {
	case r.is(t, breaker, n, 4):
		wrong = append(wrong, "breaker_tripped")
	case r.is(t, breaker, n, 2):
		wrong = append(wrong, "breaker")
	}
	if r.is(t, feedGroundFault, n, 2) {
		wrong = append(wrong, "ground_fault")
	}
	if r.is(t, arc, n, 2) {
		wrong = append(wrong, "arc_fault")
	}
	if len(wrong) == 0 && r.is(t, feedCondition, n, 2) {
		wrong = append(wrong, "fault")
	}
	if r.is(t, feedCondition, n, 3) {
		wrong = append(wrong, cutOff)
	}
	r.out[name+".status"] = status(wrong)
	if s, ok := r.v.num(r.at(t, on, n)); ok && s <= 2 {
		r.out[name+".on"] = s == 1
	}
	for i, pair := range phasePairs {
		r.scaled(name+".voltage_"+pair, r.at(t, feedVoltages+i, n), 1000, noVoltage)
	}
	r.scaled(name+".current", r.at(t, feedCurrent, n), 1000, noCurrent)
	r.scaled(name+".power", r.at(t, feedPower, n), 1e6, noPower)
	return strings.Join(wrong, ", ")
}

// LightingInfo names what a lighting controller switches.
type LightingInfo struct {
	Lights   []LightInfo `json:"lights"`
	Circuits []LightInfo `json:"circuits,omitempty"`
	Services []LightInfo `json:"services,omitempty"`
	Zones    []LightInfo `json:"zones,omitempty"`
	// Draft is set for the numbering from before version 2.
	Draft bool `json:"draft,omitempty"`
}

// LightInfo is a light, circuit, service or zone.
type LightInfo struct {
	Number   int    `json:"number"`
	Name     string `json:"name,omitempty"`
	Location string `json:"location,omitempty"`
	Pole     string `json:"pole,omitempty"`
	Zones    []int  `json:"zones,omitempty"` // it is in
}

// LightingAttributes describes the controller for whoever switches its
// lights, as "lighting", a LightingInfo. It is nil when nothing is new
// since the last call.
func (c *Client) LightingAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lights == nil || c.lights.described {
		return nil, nil
	}
	l := c.lights
	info := LightingInfo{Draft: l.draft}
	// Columns of the name, location and pole; 0 for none.
	for _, x := range []struct {
		t    *lightTable
		to   *[]LightInfo
		cols [3]int
	}{{&lampTable, &info.Lights, [3]int{29, 2, 25}}, {&circuitTable, &info.Circuits, [3]int{61, 3, 4}},
		{&serviceTable, &info.Services, [3]int{0, 3, 4}}, {&zoneTable, &info.Zones, [3]int{13, 3, 0}}} {
		var ask []string
		oid := func(i, row int) string { return l.at(x.t, x.cols[i], row) }
		wanted := func(i int) bool { return x.cols[i] > 0 && !(l.draft && i == 0 && x.t != &zoneTable) }
		for _, n := range l.rows[x.t] {
			for i := range x.cols {
				if wanted(i) {
					ask = append(ask, oid(i, n))
				}
			}
		}
		v, err := c.get(ask...)
		if err != nil {
			return nil, err
		}
		for _, n := range l.rows[x.t] {
			e := LightInfo{Number: n}
			for i, to := range []*string{&e.Name, &e.Location, &e.Pole} {
				if b, ok := v.bytes(oid(i, n)); ok && wanted(i) {
					*to = strings.TrimSpace(strings.ToValidUTF8(string(b), "?"))
				}
			}
			*x.to = append(*x.to, e)
		}
	}
	if !l.draft {
		if err := c.zoneMembers(info.Lights); err != nil {
			return nil, err
		}
	}
	// Attributes hold 16 KiB. What doesn't fit goes by its number alone.
	for _, shorten := range []func(e *LightInfo){func(e *LightInfo) { e.Location = "" }, func(e *LightInfo) { e.Name = "" }, func(e *LightInfo) { e.Pole, e.Zones = "", nil }} {
		if b, err := json.Marshal(info); err != nil || len(b) <= 15<<10 {
			break
		}
		for i := range info.Lights {
			shorten(&info.Lights[i])
		}
	}
	l.described = true
	return map[string]any{"lighting": info}, nil
}

// zoneMembers finds the zones that lights are in.
func (c *Client) zoneMembers(lights []LightInfo) error {
	var cols [3]values // zone, kind of device, its number
	for i := range cols {
		var err error
		if cols[i], err = c.column(fmt.Sprintf("%s.%d", zoneOfDevices, i+2)); err != nil {
			return err
		}
	}
	for _, row := range slices.Sorted(maps.Keys(cols[0])) {
		zone, _ := cols[0].num(row)
		kind, _ := cols[1].num(row)
		number, _ := cols[2].num(row)
		if zone < 1 || kind != 1 {
			continue
		}
		for i := range lights {
			if e := &lights[i]; e.Number == int(number) && !slices.Contains(e.Zones, int(zone)) {
				e.Zones = append(e.Zones, int(zone))
				slices.Sort(e.Zones)
			}
		}
	}
	return nil
}

// Lights is an order to switch or dim a zone, light, circuit or service.
type Lights struct {
	Zone    int `json:"zone"`
	Light   int `json:"light"`
	Circuit int `json:"circuit"`
	Service int `json:"service"`
	// Switch is on, off, schedule (follow it again) or none (follow no
	// schedule, only the light sensor if the controller goes by one).
	Switch string `json:"switch"`
	Level  *int   `json:"level"` // percent
	// On and off last until the next event in the controller's schedule,
	// unless Minutes limits it or Hold keeps it until told otherwise.
	Minutes int  `json:"minutes"`
	Hold    bool `json:"hold"`
}

var lightStream = regexp.MustCompile(`^(zone|light|circuit|service)([1-9]\d{0,4})\.(on|level)$`)

// ParseLights reads an order for the stream lights, or for one like
// zone2.on or light4.level, which take a plain value.
func ParseLights(stream string, value json.RawMessage) (Lights, error) {
	var o Lights
	if stream == "lights" {
		if err := json.Unmarshal(value, &o); err != nil {
			return o, errors.New(`lights takes something like {"zone": 1, "switch": "on", "level": 80}`)
		}
		return o, o.check()
	}
	m := lightStream.FindStringSubmatch(stream)
	if m == nil {
		return o, fmt.Errorf("%q is not writable on a lighting controller", stream)
	}
	n, _ := strconv.Atoi(m[2])
	*map[string]*int{"zone": &o.Zone, "light": &o.Light, "circuit": &o.Circuit, "service": &o.Service}[m[1]] = n
	if m[3] == "level" {
		var x float64
		if err := json.Unmarshal(value, &x); err != nil || x != math.Round(x) || math.Abs(x) > 1000 {
			return o, errors.New("a level is a whole number from 0 to 100")
		}
		level := int(x)
		o.Level = &level
		return o, o.check()
	}
	switch strings.Trim(string(value), `"`) {
	case "true", "1", "on":
		o.Switch = "on"
	case "false", "0", "off":
		o.Switch = "off"
	default:
		return o, errors.New("switch it with true or false")
	}
	return o, o.check()
}

func (o Lights) check() error {
	count := 0
	for _, n := range []int{o.Zone, o.Light, o.Circuit, o.Service} {
		if n < 0 {
			return errors.New("zones, lights, circuits and services are numbered from 1")
		}
		if n > 0 {
			count++
		}
	}
	switch {
	case count != 1:
		return errors.New("name one zone, light, circuit or service")
	case o.Switch == "" && o.Level == nil:
		return errors.New("say what to do: switch, level or both")
	case !slices.Contains([]string{"", "on", "off", "schedule", "none"}, o.Switch):
		return errors.New("switch must be on, off, schedule or none")
	case o.Level != nil && (*o.Level < 0 || *o.Level > 100):
		return errors.New("the level must be 0 to 100")
	case o.Minutes < 0 || o.Minutes > 65535/60:
		return errors.New("minutes must be 1 to 1092")
	case (o.Minutes > 0 || o.Hold) && o.Switch != "on" && o.Switch != "off":
		return errors.New("minutes and hold go with switching on or off")
	case o.Minutes > 0 && o.Hold:
		return errors.New("use minutes or hold, not both")
	}
	return nil
}

func (o Lights) target() (*lightTable, int) {
	switch {
	case o.Zone > 0:
		return &zoneTable, o.Zone
	case o.Light > 0:
		return &lampTable, o.Light
	case o.Circuit > 0:
		return &circuitTable, o.Circuit
	}
	return &serviceTable, o.Service
}

func (o Lights) way() int {
	on := o.Switch == "on"
	pick := func(yes, no int) int {
		if on {
			return yes
		}
		return no
	}
	switch {
	case o.Switch == "schedule":
		return bySchedule
	case o.Switch == "none":
		return noSchedule
	case o.Minutes > 0:
		return pick(timedOn, timedOff)
	case o.Hold:
		return pick(permanentOn, permanentOff)
	}
	return pick(transitoryOn, transitoryOff)
}

// SetLights carries out an order, and returns once the controller says it
// has taken it.
func (c *Client) SetLights(o Lights) error {
	if err := o.check(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.findLights(); err != nil {
		return err
	}
	t, n := o.target()
	if !slices.Contains(c.lights.rows[t], n) {
		return fmt.Errorf("the controller has no %s %d", t.name, n)
	}
	if o.Level != nil {
		oid := c.lights.at(t, t.dim, n)
		if err := c.set(oid, *o.Level); err != nil {
			return fmt.Errorf("could not set the level: %w", err)
		}
		if err := c.took(oid, *o.Level, "level"); err != nil {
			return err
		}
	}
	if o.Switch == "" {
		return nil
	}
	if o.Minutes > 0 {
		if err := c.set(c.lights.at(t, t.time, n), o.Minutes*60); err != nil {
			return fmt.Errorf("could not set for how long: %w", err)
		}
	}
	oid := c.lights.at(t, t.mode, n)
	if err := c.set(oid, o.way()); err != nil {
		return fmt.Errorf("could not switch: %w", err)
	}
	return c.took(oid, o.way(), "switch mode")
}

// took checks that an object has the value just written.
func (c *Client) took(oid string, want int, what string) error {
	v, err := c.get(oid)
	if err != nil {
		return fmt.Errorf("sent, but could not check it: %w", err)
	}
	if got, ok := v.num(oid); ok && got != int64(want) {
		return fmt.Errorf("the controller accepted the %s but still has %d instead of %d", what, got, want)
	}
	return nil
}
