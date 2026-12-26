// Package rsusim simulates a roadside unit: the radio at the side of the
// road that sends signal timing and warnings to vehicles and hears them, as
// NTCIP 1218 version 1 or 1A describes its management. It shares no code
// with internal/ntcip on purpose.
package rsusim

import (
	_ "embed"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

// Config is what is built and how it is reached.
type Config struct {
	Name string
	// Version of NTCIP 1218: 1 (01.38) or 1A (01A.46, the default).
	Version string
	// User and the rest are for SNMP version 3, the only one a roadside unit
	// may speak. AuthPassword signs and PrivPassword (default the same)
	// encrypts.
	User                       string // default rsu
	AuthProtocol, PrivProtocol string // default SHA256 and AES256
	AuthPassword, PrivPassword string // default simulated-rsu
	Clock                      func() time.Time
}

// Modes of operation. In the standard's fault mode it only takes software.
const (
	standby = iota + 2
	operate
	faulty
)

// Values of a status.
const (
	okay = iota + 2
	warning
	critical
)

// Sources of the time.
const (
	crystal = iota + 2
	gnss
	ntp
)

type radio struct {
	name                 string
	enabled, kind        int
	mode, ch1, ch2       int
	power1, power2, unit int
}

type message struct {
	index                       int
	psid                        []byte
	channel, interval, priority int
	start, stop                 time.Time
	payload, payload2           []byte
	enable                      int
	options                     []byte
}

type certificate struct {
	psid    []byte
	expires time.Time
	request int
}

type counter struct {
	psid      []byte
	direction int // 1 received, 2 sent
	since     time.Time
	count     float64
}

type service struct {
	name, desc string
	status     int
	since      time.Time
}

type place struct{ lat, lon, elv int } // tenths of a microdegree, cm

// Unit is a simulated roadside unit.
type Unit struct {
	cfg   Config
	agent simagent.Agent
	tree  simagent.Tree

	radios   []*radio
	messages []*message
	certs    []*certificate
	counters []*counter
	services []*service

	skip         time.Duration
	last         time.Time // up to when it has been simulated
	booted       time.Time // or when it will be up again
	mode         int       // as commanded
	fault        bool
	off          bool
	reference    place
	moved        int // meters away from the reference
	maxDeviation int
	vehicles     int
	temperature  int
	skyBlocked   bool // no satellites
	noNTP        bool
	ntpEnable    int
	noSCMS       bool // no certificates to be had
	storageFull  bool
	enrolled     time.Time // until when
	pending      int       // hours before its end that a certificate is renewed
	ints         map[string]*int
	texts        map[string]*string
	times        map[string]*time.Time
}

//go:embed page.html
var Page []byte

// How messages are told apart (IEEE 1609.12), in the P-encoding.
var (
	psidBSM  = []byte{0x20}
	psidSPaT = []byte{0x80, 0x02} // and MAP
	psidTIM  = []byte{0x80, 0x03}
	psidRTCM = []byte{0x80, 0x00}
	psidSRM  = []byte{0xe0, 0x00, 0x00, 0x16}
)

// rebootTime is how long it is away.
const rebootTime = 10 * time.Second

// New makes a unit that sends what an intersection sends.
func New(cfg Config) (*Unit, error) {
	set := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	set(&cfg.Name, "rsu")
	set(&cfg.Version, "1A")
	set(&cfg.User, "rsu")
	set(&cfg.AuthProtocol, "SHA256")
	set(&cfg.PrivProtocol, "AES256")
	set(&cfg.AuthPassword, "simulated-rsu")
	set(&cfg.PrivPassword, cfg.AuthPassword)
	if !slices.Contains([]string{"1", "1A"}, cfg.Version) {
		return nil, errors.New("the version of NTCIP 1218 must be 1 or 1A")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	user, err := simagent.NewUser(cfg.User, cfg.AuthProtocol, cfg.AuthPassword, cfg.PrivProtocol, cfg.PrivPassword, cfg.Name)
	if err != nil {
		return nil, err
	}
	u := &Unit{cfg: cfg, mode: operate, reference: place{454215000, -756972000, 7850}, maxDeviation: 20, vehicles: 12, temperature: 38,
		ntpEnable: 1, pending: 24, ints: map[string]*int{}, texts: map[string]*string{}, times: map[string]*time.Time{}}
	now := u.now()
	u.last, u.booted = now, now.Add(-26*time.Hour)
	u.enrolled = now.AddDate(3, 0, 0)
	u.radios = []*radio{
		{name: "C-V2X (LTE-V2X PC5), 20 MHz", enabled: 1, kind: 3, mode: 3, ch1: 183, ch2: 183, power1: 20, power2: 20},
		{name: "DSRC, spare", kind: 2, mode: 3, ch1: 180, ch2: 180, power1: 20, power2: 20},
	}
	for i, r := range u.radios {
		r.unit = i
	}
	begin, end := now.Truncate(24*time.Hour), now.Truncate(24*time.Hour).AddDate(1, 0, 0)
	for i, m := range []struct {
		psid     []byte
		interval int
		size     int
		enable   int
	}{{psidSPaT, 1000, 412, 1}, {psidTIM, 1000, 186, 1}, {psidTIM, 2000, 240, 0}} {
		u.messages = append(u.messages, &message{index: i + 1, psid: m.psid, channel: 183, interval: m.interval, priority: 5, start: begin, stop: end,
			payload: made(m.size), enable: m.enable, options: []byte{0x40}})
	}
	for i, p := range [][]byte{psidSPaT, psidTIM, psidRTCM} {
		u.certs = append(u.certs, &certificate{psid: p, expires: now.Add(time.Duration(100+20*i) * time.Hour)})
	}
	for _, c := range []counter{{psid: psidSPaT, direction: 2}, {psid: psidTIM, direction: 2}, {psid: psidRTCM, direction: 2}, {psid: psidBSM, direction: 1}, {psid: psidSRM, direction: 1}} {
		c.since = u.booted
		u.counters = append(u.counters, &c)
	}
	for _, name := range []string{"RSU system", "GNSS", "Time source", "Storage", "Firewall", "Network", "Layers 1 and 2", "Layers 3 and 4", "Security", "SCMS", "NTP"} {
		u.services = append(u.services, &service{name: name, status: okay, since: u.booted})
	}
	u.agent.User = user
	u.agent.MaxPacket = 1472
	u.agent.Enumerations = enumerations
	u.agent.Update = u.update
	u.agent.Objects = func() simagent.Tree { return u.tree }
	u.agent.Refuse = u.refuse
	u.count(26 * 3600)
	u.build()
	u.check(now)
	return u, nil
}

// made is a message payload; what it says doesn't matter here.
func made(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*37 + n)
	}
	return b
}

func (u *Unit) Agent() *simagent.Agent { return &u.agent }
func (u *Unit) Name() string           { return u.cfg.Name }
func (u *Unit) now() time.Time         { return u.cfg.Clock().Add(u.skip) }

// update simulates up to now and says whether the unit runs.
func (u *Unit) update() bool {
	now := u.now()
	if u.running(now) {
		from := u.last
		if from.Before(u.booted) {
			from = u.booted
		}
		u.count(now.Sub(from).Seconds())
		u.renew(now)
		u.check(now)
	}
	u.last = now
	return u.running(now)
}

func (u *Unit) running(now time.Time) bool { return !u.off && !now.Before(u.booted) }

// state is the mode it is in, whatever was commanded.
func (u *Unit) state() int {
	if u.fault {
		return faulty
	}
	return u.mode
}

// onAir says whether a radio is on: all are off in standby.
func (u *Unit) onAir(r *radio) bool { return u.state() == operate && r.enabled == 1 }

// sends says whether messages go out. LTE-V2X can't without the exact time
// that satellites give.
func (u *Unit) sends() bool {
	return !u.skyBlocked && slices.ContainsFunc(u.radios, u.onAir)
}

func (u *Unit) count(seconds float64) {
	if seconds <= 0 || !slices.ContainsFunc(u.radios, u.onAir) {
		return
	}
	for _, c := range u.counters {
		switch {
		case c.direction == 1 && c.psid[0] == psidBSM[0]:
			c.count += 10 * seconds * float64(u.vehicles)
		case c.direction == 1:
			c.count += seconds / 60 // a bus asks for green now and then
		case !u.sends() || !u.signed(c.psid):
		case slices.Equal(c.psid, psidRTCM):
			c.count += seconds
		case slices.Equal(c.psid, psidSPaT):
			c.count += 10*seconds + u.repeated(c.psid)*seconds // signal timing, from the signal controller
		default:
			c.count += u.repeated(c.psid) * seconds
		}
	}
}

// repeated is how many stored messages go out per second.
func (u *Unit) repeated(psid []byte) float64 {
	n := 0.0
	for _, m := range u.messages {
		if m.enable == 1 && slices.Equal(m.psid, psid) && !u.last.Before(m.start) && u.last.Before(m.stop) {
			n += 1000 / float64(m.interval)
		}
	}
	return n
}

// signed says whether there is a certificate to send such messages with.
func (u *Unit) signed(psid []byte) bool {
	for _, c := range u.certs {
		if slices.Equal(c.psid, psid) {
			return u.last.Before(c.expires)
		}
	}
	return true
}

// renew gets new certificates, a week at a time.
func (u *Unit) renew(now time.Time) {
	if u.noSCMS || !now.Before(u.enrolled) {
		return
	}
	for _, c := range u.certs {
		if c.expires.Sub(now) < time.Duration(u.pending)*time.Hour {
			c.expires = now.Add(168 * time.Hour)
		}
	}
}

// clock is where the time comes from.
func (u *Unit) clock() int {
	switch {
	case !u.skyBlocked:
		return gnss
	case u.ntpEnable == 1 && !u.noNTP:
		return ntp
	}
	return crystal
}

// check works out the state of the services.
func (u *Unit) check(now time.Time) {
	expired, soon := 0, 0
	for _, c := range u.certs {
		switch left := c.expires.Sub(now); {
		case left <= 0:
			expired++
		case left < time.Duration(u.pending)*time.Hour:
			soon++
		}
	}
	say := func(i, status int, desc string) {
		if s := u.services[i-1]; s.status != status || s.desc != desc {
			s.status, s.desc, s.since = status, desc, now
		}
	}
	pick := func(i int, bad bool, status int, desc string) {
		if bad {
			say(i, status, desc)
		} else {
			say(i, okay, "")
		}
	}
	switch low, high := *u.number("low", -34), *u.number("high", 74); {
	case u.fault:
		say(1, critical, "Startup failed, waiting for software")
	case u.temperature > high:
		say(1, warning, "Too hot inside")
	case u.temperature < low:
		say(1, warning, "Too cold inside")
	default:
		say(1, okay, "")
	}
	switch {
	case u.skyBlocked:
		say(2, critical, "No satellites")
	case u.maxDeviation > 0 && u.moved > u.maxDeviation:
		say(2, warning, "Not at the reference location")
	default:
		say(2, okay, "")
	}
	switch u.clock() {
	case gnss:
		say(3, okay, "")
	case ntp:
		say(3, warning, "On network time, not exact enough to send")
	default:
		say(3, critical, "Time source lost")
	}
	pick(4, u.storageFull, warning, "Storage nearly full")
	pick(7, u.skyBlocked, critical, "Sending suspended")
	switch {
	case expired > 0:
		say(9, critical, "Certificates expired")
	case soon > 0:
		say(9, warning, "Certificates expire soon")
	default:
		say(9, okay, "")
	}
	pick(10, u.noSCMS, warning, "Credential management system can't be reached")
	pick(11, u.noNTP, warning, "No NTP server answers")
}

// status is the worst of the services.
func (u *Unit) status() int {
	worst := okay
	for _, s := range u.services {
		worst = max(worst, s.status)
	}
	return worst
}

func (u *Unit) reboot() {
	u.booted = u.now().Add(rebootTime)
	u.agent.User.Restart()
	for _, c := range u.counters {
		c.count, c.since = 0, u.booted
	}
}

// here is where the satellites put it, a little off as always.
func (u *Unit) here() place {
	t := float64(u.last.Unix())
	meters := float64(u.moved) + 1.2 + math.Sin(t/70)
	bearing := 0.6
	if u.moved == 0 {
		bearing = math.Mod(t/200, 2*math.Pi)
	}
	perDegree := 111320.0
	lat := float64(u.reference.lat) + meters*math.Cos(bearing)/perDegree*1e7
	lon := float64(u.reference.lon) + meters*math.Sin(bearing)/(perDegree*math.Cos(float64(u.reference.lat)/1e7*math.Pi/180))*1e7
	return place{int(lat), int(lon), u.reference.elv + int(80*math.Sin(t/90))}
}

func (u *Unit) deviation() int {
	h := u.here()
	dy := float64(h.lat-u.reference.lat) / 1e7 * 111320
	dx := float64(h.lon-u.reference.lon) / 1e7 * 111320 * math.Cos(float64(u.reference.lat)/1e7*math.Pi/180)
	return min(int(math.Round(math.Hypot(dx, dy))), 20000)
}
