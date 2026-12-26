// Package elmssim simulates an electrical and lighting management system: a
// controller of street lights, the circuits that feed them and the zones
// they are switched by, as NTCIP 1213 version 2 or 3 describes it. It shares
// no code with internal/ntcip on purpose.
package elmssim

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

// Config is what is built and how it is reached.
type Config struct {
	Name string
	// Version of NTCIP 1213: 2 (02.20), 3 (03.37c, the default) or draft,
	// which is the numbering of the MIB file 1213v0219 from before version 2
	// was published. Its columns are one further on after the third or fourth.
	Version string
	// Luminaires are spread over Circuits and two zones.
	Luminaires, Circuits      int
	Lamp                      string // led (default) or hps
	Community, WriteCommunity string
	V2c                       bool
	Clock                     func() time.Time // default time.Now
}

const draft = "draft"

// Kinds of things that are switched, as in the schedule.
const (
	kindLuminaire = iota + 1
	kindCircuit
	kindService
	kindZone
)

// Values of the operating mode (luminaireMode and the like).
const (
	modeAlways = iota + 1 // only the switch mode counts
	modePhotocell
	modeAstronomical
	modeAdaptive
)

// Values of the switch mode.
const (
	permanentOn = iota + 1
	permanentOff
	scheduled
	transitoryOn
	transitoryOff
	timedOn
	timedOff
	noSchedule
	adaptive
)

// unit is what luminaires, circuits, services and zones have in common.
type unit struct {
	kind, index                        int
	mode, switchMode, modeTime         int
	threshold, hold, hysteresis, delay int
	dim, warmUp, stagger, photocell    int
	profile                            int
	location, pole, name, units        string
	back                               int       // switch mode to return to after an override
	since                              time.Time // when the switch mode was set
	event                              time.Time // the scheduled event it follows
	action                             int       // and that event's action, from 1
	on                                 bool      // its relay
	onSince                            time.Time
	night                              bool // what its photocell comes to
	crossed                            time.Time
	members                            []*unit // of a zone
	zones                              []int   // it is in
}

type luminaire struct {
	unit
	circuit                             *circuit
	level                               float64 // percent of full power
	watts                               int
	month, total, energy                float64 // seconds, seconds, watt-hours
	monthly                             int     // expected burn time
	temperature                         float64
	cycles, ramp, supply, spectrum      int
	failed, ballast, starter, tilt, cut bool // cut: the controller can't reach it
	cycling                             bool
}

type circuit struct {
	unit
	hours                 float64
	power                 float64 // watts
	energy, energyForever float64 // watt-hours
	leakage               int     // mA
	leakageLimit          int
	peak, valley          int
	groundDetector        int // 1 enabled, 2 disabled
	arcDetector, meter    int
	trip, arc             bool
}

type service struct {
	unit
	hours float64
	trip  bool
}

// Controller is a simulated lighting controller.
type Controller struct {
	cfg        Config
	agent      simagent.Agent
	luminaires []*luminaire
	circuits   []*circuit
	service    service
	zones      []*unit
	plan       timetable
	tree       simagent.Tree
	assigned   []member  // which devices are in which zone
	followed   time.Time // the minute the schedule was last gone through

	started  time.Time
	skip     time.Duration // the clock was moved on by the page
	last     time.Time     // up to when it has been simulated
	nextOn   time.Time     // when another lamp may start, with a stagger interval
	off      bool
	lux      int  // set by hand, or -1 to follow the sun
	noSensor bool // the photocell failed
	reverse  int
	sensor   string
	contact  string
	site     string
	units    string
	limits   [2]int // zones per device and devices per zone
}

//go:embed page.html
var Page []byte

// New makes a controller with its lights on a schedule.
func New(cfg Config) (*Controller, error) {
	if cfg.Name == "" {
		cfg.Name = "lights"
	}
	if cfg.Version == "" {
		cfg.Version = "3"
	}
	if !slices.Contains([]string{"2", "3", draft}, cfg.Version) {
		return nil, errors.New("the version of NTCIP 1213 must be 2, 3 or draft")
	}
	if cfg.Luminaires == 0 {
		cfg.Luminaires = 24
	}
	if cfg.Circuits == 0 {
		cfg.Circuits = 3
	}
	if cfg.Luminaires < 2 || cfg.Luminaires > 1000 || cfg.Circuits < 1 || cfg.Circuits > 50 {
		return nil, errors.New("a controller has 2 to 1000 luminaires on 1 to 50 circuits")
	}
	if cfg.Version == draft && cfg.Luminaires > 255 {
		return nil, errors.New("the draft has at most 255 luminaires")
	}
	watts, warmUp := 120, 0
	switch cfg.Lamp {
	case "", "led":
		cfg.Lamp = "led"
	case "hps":
		watts, warmUp = 250, 240
	default:
		return nil, errors.New("the lamp must be led or hps")
	}
	if cfg.Community == "" {
		cfg.Community = "public"
	}
	if cfg.WriteCommunity == "" {
		cfg.WriteCommunity = cfg.Community
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	c := &Controller{cfg: cfg, lux: -1, reverse: 1, sensor: "Cabinet roof", units: "lux", limits: [2]int{4, 1000}}
	c.agent.V1, c.agent.V2c = true, cfg.V2c
	c.agent.Community, c.agent.WriteCommunity = cfg.Community, cfg.WriteCommunity
	c.agent.MaxPacket = 1472
	c.agent.Enumerations = enumerations(cfg.Version)
	c.agent.Update = c.update
	c.agent.Objects = func() simagent.Tree { return c.tree }

	c.started = c.now()
	c.last = c.started
	base := func(kind, index, mode, way int) unit {
		return unit{kind: kind, index: index, mode: mode, switchMode: way, back: way, threshold: 20, hysteresis: 2, hold: 5, delay: 5,
			dim: 100, warmUp: warmUp, photocell: 1, profile: 4, units: "lux", since: c.started}
	}
	c.service = service{unit: base(kindService, 1, modeAlways, permanentOn), hours: 8123}
	c.service.location, c.service.pole = "Cabinet, Main St at 1st Ave", "CAB-1"
	for i := range cfg.Circuits {
		k := &circuit{unit: base(kindCircuit, i+1, modeAlways, permanentOn), hours: 8123, leakage: 2, peak: 3, valley: 1, leakageLimit: 30,
			groundDetector: 1, arcDetector: 1, meter: 1}
		k.location, k.pole, k.name = "Cabinet, Main St at 1st Ave", "CAB-1", fmt.Sprintf("Circuit %c", 'A'+i%26)
		k.energy = 1.9e6
		k.energyForever = k.energy
		c.circuits = append(c.circuits, k)
	}
	main, side := new(unit), new(unit)
	*main, *side = base(kindZone, 1, modeAlways, scheduled), base(kindZone, 2, modePhotocell, noSchedule)
	main.name, main.location, side.name, side.location = "Main Street", "Main St, 1st Ave to 9th Ave", "Crossings", "Crossings of Main St"
	if cfg.Version == draft {
		side.switchMode, side.back = scheduled, scheduled // it has no such value
	}
	c.zones = []*unit{main, side}
	for i := range cfg.Luminaires {
		zone := main
		if i >= cfg.Luminaires*2/3 {
			zone = side
		}
		l := &luminaire{unit: base(kindLuminaire, i+1, zone.mode, zone.switchMode), circuit: c.circuits[i%cfg.Circuits],
			watts: watts, supply: 240, spectrum: 3000, ramp: 30, temperature: 15,
			total: float64(3+i%4) * 3.1e6, month: float64(c.started.Day()) * 11 * 3600, energy: float64(3+i%4) * 1e5}
		if cfg.Lamp == "hps" {
			l.spectrum = 2100
		}
		l.pole = fmt.Sprintf("P-%03d", 100+i+1)
		l.location, l.name = fmt.Sprintf("%d Main St", 100+20*i), fmt.Sprintf("Light %d", i+1)
		l.monthly = daysIn(c.local(c.started)) - 27
		c.assigned = append(c.assigned, member{zone.index, kindLuminaire, i + 1})
		c.luminaires = append(c.luminaires, l)
	}
	c.assign()
	c.plan.init(c.started)
	c.build()
	// It has been running for a while, so the lights are as they should be.
	c.follow(c.started)
	for _, u := range c.everything() {
		u.night = c.light(c.started) <= u.threshold
		if u.on = c.wanted(u, c.started); u.on {
			u.onSince = c.started.Add(-24 * time.Hour)
		}
	}
	for _, l := range c.luminaires {
		l.level = c.target(l, c.started)
		l.temperature = warmth(l.level)
	}
	c.measure()
	return c, nil
}

func (c *Controller) Agent() *simagent.Agent { return &c.agent }
func (c *Controller) Name() string           { return c.cfg.Name }

func (c *Controller) now() time.Time { return c.cfg.Clock().Add(c.skip) }

func (c *Controller) local(t time.Time) time.Time { return c.plan.local(t) }

func daysIn(t time.Time) int { return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// everything is all that can be switched, zones last.
func (c *Controller) everything() []*unit {
	var out []*unit
	for _, l := range c.luminaires {
		out = append(out, &l.unit)
	}
	for _, k := range c.circuits {
		out = append(out, &k.unit)
	}
	return append(append(out, &c.service.unit), c.zones...)
}

// update simulates up to now, in steps of at most a minute, and says
// whether the controller runs.
func (c *Controller) update() bool {
	now := c.now()
	for c.last.Before(now) {
		to := c.last.Add(time.Minute)
		if to.After(now) {
			to = now
		}
		c.step(c.last, to)
		c.last = to
	}
	return !c.off
}

func (c *Controller) step(from, to time.Time) {
	seconds := to.Sub(from).Seconds()
	if c.local(from).Month() != c.local(to).Month() {
		for _, l := range c.luminaires {
			l.month, l.monthly = 0, daysIn(c.local(to))-27
		}
	}
	if !c.off {
		c.follow(to)
		lux := c.light(to)
		for _, u := range c.everything() {
			c.sense(u, lux, to)
			want := c.wanted(u, to)
			if want && !u.on && u.kind == kindLuminaire {
				if to.Before(c.nextOn) {
					continue
				}
				c.nextOn = to.Add(time.Duration(u.stagger) * time.Second)
			}
			if want && !u.on {
				u.onSince = to
			}
			u.on = want
		}
	}
	for _, l := range c.luminaires {
		target := c.target(l, to)
		was := l.level
		change := 100.0
		if l.ramp > 0 && target > 0 {
			change = seconds * 1000 / float64(l.ramp)
		}
		l.level += max(-change, min(change, target-l.level))
		if was > 0 && l.level == 0 && l.cycling {
			l.cycles++
		}
		if l.level > 0 {
			l.month += seconds
			l.total += seconds
			l.energy += c.draws(l) * seconds / 3600
		}
		l.temperature += (warmth(l.level) - l.temperature) * (1 - math.Exp(-seconds/600))
	}
	c.measure()
	for _, k := range c.circuits {
		if k.on {
			k.hours += seconds / 3600
		}
		k.energy += k.power * seconds / 3600
		k.energyForever += k.power * seconds / 3600
		k.peak, k.valley = max(k.peak, k.leakage), min(k.valley, k.leakage)
	}
	if c.service.on {
		c.service.hours += seconds / 3600
	}
}

func warmth(level float64) float64 { return 15 + level*0.32 }

// draws is the power a lamp takes, in watts. Drivers take a little even
// when dimmed all the way.
func (c *Controller) draws(l *luminaire) float64 {
	if l.level == 0 {
		return 0
	}
	return float64(l.watts) * (0.05 + 0.95*l.level/100)
}

func (c *Controller) measure() {
	for _, k := range c.circuits {
		k.power = 0
	}
	for _, l := range c.luminaires {
		l.circuit.power += c.draws(l)
	}
}

func (c *Controller) live(k *circuit) bool {
	return !c.off && c.service.on && !c.service.trip && k.on && !k.trip
}

// target is the level a lamp heads for.
func (c *Controller) target(l *luminaire, now time.Time) float64 {
	if !l.on || !c.live(l.circuit) || l.failed || l.ballast || l.starter || l.cycling && now.Second()%20 >= 10 {
		return 0
	}
	if now.Sub(l.onSince) < time.Duration(l.warmUp)*time.Second {
		return 100
	}
	return float64(l.dim)
}

// sense goes by a unit's own light threshold: the light must stay past it
// for the hold interval, and the delay interval comes on top.
func (c *Controller) sense(u *unit, lux int, now time.Time) {
	past := !u.night && lux <= u.threshold-u.hysteresis || u.night && lux >= u.threshold+u.hysteresis
	if c.noSensor {
		past = !u.night // better light than none
	}
	switch {
	case !past:
		u.crossed = time.Time{}
	case u.crossed.IsZero():
		u.crossed = now
	}
	if past && now.Sub(u.crossed) >= time.Duration(u.hold+u.delay)*time.Second {
		u.night, u.crossed = !u.night, time.Time{}
	}
}

// follow carries out scheduled events and ends overrides.
func (c *Controller) follow(now time.Time) {
	units := c.everything()
	for _, u := range units {
		if (u.switchMode == timedOn || u.switchMode == timedOff) && now.Sub(u.since) >= time.Duration(u.modeTime)*time.Second {
			u.switchMode = u.back
			c.followed = time.Time{}
		}
	}
	// Events come on the minute.
	minute := now.Truncate(time.Minute)
	if minute.Equal(c.followed) {
		return
	}
	c.followed = minute
	for _, u := range units {
		at, action := c.plan.latest(now, func(a action) bool { return c.concerns(a, u) })
		if at.Equal(u.event) && action == u.action {
			continue
		}
		u.event, u.action = at, action
		if u.switchMode == transitoryOn || u.switchMode == transitoryOff {
			u.switchMode = u.back
		}
		if action > 0 && u.switchMode == scheduled {
			switch a := c.plan.actions[action-1]; a.what {
			case actionDim:
				u.dim = min(a.level, 100)
			case actionOn:
				u.dim = 100
			}
		}
	}
}

// concerns says whether a scheduled action is for a unit.
func (c *Controller) concerns(a action, u *unit) bool {
	if a.kind != kindZone {
		return a.kind == u.kind && a.number == u.index
	}
	zone := a.zone
	if zone == 0 {
		zone = a.number
	}
	return u.kind == kindZone && zone == u.index || slices.Contains(u.zones, zone)
}

// wanted says whether a unit's relay should be closed.
func (c *Controller) wanted(u *unit, now time.Time) bool {
	byMode := func(otherwise bool) bool {
		switch u.mode {
		case modePhotocell:
			return u.night
		case modeAstronomical:
			return c.plan.dark(now)
		}
		return otherwise
	}
	switch u.switchMode {
	case permanentOn, transitoryOn, timedOn:
		return true
	case permanentOff, transitoryOff, timedOff:
		return false
	case scheduled:
		if u.action > 0 {
			switch c.plan.actions[u.action-1].what {
			case actionOff:
				return false
			case actionOn, actionDim:
				return byMode(true) // with a photocell, both have to agree
			case actionPhotocell:
				return u.night
			case actionAstronomical:
				return c.plan.dark(now)
			}
		}
	}
	return byMode(u.on)
}

// override sets a switch mode, on the members of a zone too.
func (c *Controller) override(u *unit, way int) {
	switch way {
	case permanentOn, permanentOff, scheduled, noSchedule, adaptive:
		u.back = way
	}
	u.switchMode, u.since = way, c.now()
	c.followed = time.Time{}
	if way == scheduled {
		u.action = 0 // so that the present action is carried out again
	}
	for _, m := range u.members {
		c.override(m, way)
	}
}

// member is a row of the table of devices in zones.
type member struct{ zone, kind, id int }

// assign works out the members of the zones from that table.
func (c *Controller) assign() {
	for _, u := range c.everything() {
		u.members, u.zones = nil, nil
	}
	for _, m := range c.assigned {
		u := c.device(m.kind, m.id)
		if u == nil || m.zone < 1 || m.zone > len(c.zones) || slices.Contains(u.zones, m.zone) {
			continue
		}
		z := c.zones[m.zone-1]
		z.members, u.zones = append(z.members, u), append(u.zones, m.zone)
	}
	c.followed = time.Time{}
}

func (c *Controller) device(kind, n int) *unit {
	switch {
	case kind == kindLuminaire && n >= 1 && n <= len(c.luminaires):
		return &c.luminaires[n-1].unit
	case kind == kindCircuit && n >= 1 && n <= len(c.circuits):
		return &c.circuits[n-1].unit
	case kind == kindService && n == 1:
		return &c.service.unit
	}
	return nil
}

// light is what the photocell sees, in lux.
func (c *Controller) light(now time.Time) int {
	if c.lux >= 0 {
		return c.lux
	}
	return c.plan.daylight(now)
}
