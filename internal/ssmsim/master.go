// Package ssmsim is a simulated field master for traffic signals, the
// signal system master (SSM) of NTCIP 1210: a computer at the road that
// chooses timing plans for sections of intersections, passes them on to the
// signal controllers there, and collects how those are doing. It speaks
// NTCIP 1210 to a central system and NTCIP 1202 to the controllers, both
// over SNMP. It shares no code with internal/ntcip, so that a misreading of
// the standards on one side shows up when the two meet.
package ssmsim

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

const (
	maxSections  = 4
	maxPatterns  = 16
	maxActions   = 8
	maxAddresses = 255

	pollEvery  = 5 * time.Second // the standard's own default is a minute
	renewEvery = time.Minute     // well within the backup time of controllers
)

// Config describes a master.
type Config struct {
	Controllers    []string // host:port of each signal controller
	Community      string   // for reading; default public
	WriteCommunity string   // default Community
	V2c            bool     // also answer SNMP version 2c
	// ControllerCommunity is the one that the controllers take writes
	// from; default public.
	ControllerCommunity string

	Now func() time.Time // for tests
}

// Master is a simulated field master.
type Master struct {
	cfg   Config
	mu    sync.Mutex
	agent *snmpsim.Agent[*Master]
	setID int
	clock time.Duration // how far its clock is from ours

	sections      [maxSections + 1]section
	intersections []*intersection // from 1
	cycles        [maxSections + 1][maxPatterns + 1]int
	actions       [maxActions + 1][maxSections + 1]task
	reSync        int // minutes past midnight, or 65535
	backupTime    int // seconds

	contact time.Time // the last word from the central system; zero in backup
	silent  bool
}

// section is a row of the section setup and control mode tables. Of each
// pair, the first is for the pattern and the second for the special
// functions.
type section struct {
	address     string
	description []byte
	manualOn    [2]bool
	manual      [2]int
	centralOn   [2]bool
	central     [2]int
	timebaseOn  [2]int // 1 not, 2 enabled, 3 until the algorithm wants a longer cycle
	timebase    [2]int
	output      [2]int
	mode        [2]int
	syncOn      bool
	minActive   int
	failTime    int
	started     time.Time // of the action that runs, for its sync reference
}

// outputPatternInEffectMode
const (
	modeTimebase = 4
	modeCentral  = 5
	modeManual   = 6
	modeFailed   = 7
)

// task is a row of the timebase action table.
type task struct {
	sections int // bit 0 is section 1
	on       [2]int
	value    [2]int
}

// intersection is a signal controller as the master knows it.
type intersection struct {
	address     string
	description []byte
	section     int

	link      *gosnmp.GoSNMP
	comm      int // intersectionCommStatus
	downSince time.Time
	polled    time.Time
	sent      int // pattern and sync that it was told last
	sentSync  int
	sentAt    time.Time
	status    [len(statusColumns)]int
}

// intersectionCommStatus
const (
	commNotResponding = 2
	commResponding    = 3
	commNoAttempt     = 4
)

// statusColumns are the columns of intersectionStatusTable that hold an
// image of an object in the controller.
var statusColumns = [...]struct {
	name   string
	column int
	source string // under NEMA's devices
	start  int
}{
	{"intersectionCoordPatternStatus", 1, "1.4.10.0", 0},
	{"intersectionShortAlarmStatus", 2, "1.3.9.0", 0},
	{"intersectionUnitAlarmStatus1", 3, "1.3.8.0", 0},
	{"intersectionUnitAlarmStatus2", 4, "1.3.7.0", 0},
	{"intersectionUnitControlStatus", 5, "1.3.5.0", 4},
	{"intersectionCoorSyncStatus", 7, "1.4.13.0", 0},
	{"intersetionGlobalSetIDParameter", 9, "6.1.1.0", 0}, // spelled so in the standard
}

const (
	devicesOID        = "1.3.6.1.4.1.1206.4.2."
	systemPatternOID  = devicesOID + "1.4.14.0"
	systemSyncOID     = devicesOID + "1.4.15.0"
	syncByController  = 255
	patternFree       = 254
	patternFlash      = 255
	syncAtActionStart = 65535
)

// dayPlan is when the timebase actions begin. NTCIP 1210 takes it from the
// schedule of NTCIP 1201, which this master doesn't show.
var dayPlan = []struct{ hour, minute, action int }{{0, 0, 5}, {6, 0, 1}, {9, 0, 2}, {15, 0, 3}, {19, 0, 2}, {22, 0, 5}}

// New makes a master for some controllers. Section 1 has the first half and
// goes by the master's schedule; section 2 has the rest and is left to the
// controllers.
func New(cfg Config) (*Master, error) {
	if len(cfg.Controllers) == 0 || len(cfg.Controllers) > maxAddresses {
		return nil, fmt.Errorf("a field master has 1 to %d controllers", maxAddresses)
	}
	if cfg.Community == "" {
		cfg.Community = "public"
	}
	if cfg.WriteCommunity == "" {
		cfg.WriteCommunity = cfg.Community
	}
	if cfg.ControllerCommunity == "" {
		cfg.ControllerCommunity = "public"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	m := &Master{cfg: cfg, setID: 1210, backupTime: 900, intersections: make([]*intersection, max(8, len(cfg.Controllers))+1)}
	for n := 1; n <= maxSections; n++ {
		m.sections[n] = section{address: "0.0.0.0", description: []byte(fmt.Sprintf("Section %d", n)), timebaseOn: [2]int{1, 1}, minActive: 1, failTime: 300}
		for p, cycle := range []int{100, 80, 110, 75, 120} {
			m.cycles[n][p+1] = cycle
		}
	}
	m.sections[1].description, m.sections[2].description = []byte("Main Street"), []byte("Side streets")
	for a, pattern := range map[int]int{1: 2, 2: 1, 3: 3, 4: 5, 5: patternFree} {
		m.actions[a][1] = task{sections: 1, on: [2]int{2, 1}, value: [2]int{pattern, 0}}
	}
	for a := range m.actions {
		for t := range m.actions[a] {
			for i := range 2 {
				m.actions[a][t].on[i] = max(1, m.actions[a][t].on[i])
			}
		}
	}
	half := (len(cfg.Controllers) + 1) / 2
	for n := 1; n < len(m.intersections); n++ {
		x := &intersection{address: "0.0.0.0", description: []byte(fmt.Sprintf("Intersection %d", n)), comm: commNoAttempt, sent: -1}
		for i, k := range statusColumns {
			x.status[i] = k.start
		}
		m.intersections[n] = x
		if n > len(cfg.Controllers) {
			continue
		}
		host, port, err := net.SplitHostPort(cfg.Controllers[n-1])
		if err != nil {
			return nil, err
		}
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		if ip := net.ParseIP(host).To4(); ip != nil {
			x.address = ip.String()
		}
		if x.section = 1; n > half {
			x.section = 2
		}
		x.link = &gosnmp.GoSNMP{Target: host, Port: uint16(p), Community: cfg.ControllerCommunity, Version: gosnmp.Version1,
			Timeout: time.Second, Retries: 1, MaxOids: gosnmp.MaxOids}
	}
	m.agent = &snmpsim.Agent[*Master]{Device: m, Tree: tree(len(m.intersections) - 1), Lock: &m.mu,
		Community: cfg.Community, WriteCommunity: cfg.WriteCommunity, V2c: cfg.V2c, MaxPacket: 1472,
		Awake: func() bool { m.decide(); return !m.silent }, Commit: m.commit, Enumerations: enumerations}
	return m, nil
}

// Serve answers SNMP and looks after the controllers until the context
// ends.
func (m *Master) Serve(ctx context.Context, conn net.PacketConn) error {
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.round()
			}
		}
	}()
	return m.agent.Serve(ctx, conn)
}

// now is the master's own clock.
func (m *Master) now() time.Time { return m.cfg.Now().Add(m.clock) }

// decide works out what each section should run, by figures 13 and 14 of
// the standard. There is no traffic-responsive algorithm here.
func (m *Master) decide() {
	now := m.now()
	if back := time.Duration(m.backupTime) * time.Second; back > 0 && !m.contact.IsZero() && m.cfg.Now().Sub(m.contact) >= back {
		m.contact = time.Time{}
		for n := range m.sections {
			m.sections[n].centralOn, m.sections[n].central = [2]bool{}, [2]int{}
		}
	}
	action, started := scheduled(now)
	for n := 1; n <= maxSections; n++ {
		s := &m.sections[n]
		s.timebaseOn, s.timebase = [2]int{1, 1}, [2]int{}
		for t := 1; t <= maxSections; t++ { // the last that names the section counts
			if k := m.actions[action][t]; k.sections>>(n-1)&1 == 1 {
				s.timebaseOn, s.timebase = k.on, k.value
			}
		}
		s.started = started
		up := 0
		for _, x := range m.intersections[1:] {
			if x.section == n && x.comm == commResponding {
				up++
			}
		}
		for i := range 2 {
			switch {
			case up < s.minActive:
				s.output[i], s.mode[i] = 0, modeFailed
			case s.manualOn[i]:
				s.output[i], s.mode[i] = s.manual[i], modeManual
			case s.centralOn[i]:
				s.output[i], s.mode[i] = s.central[i], modeCentral
			case s.timebaseOn[i] != 1:
				s.output[i], s.mode[i] = s.timebase[i], modeTimebase
			default:
				s.output[i], s.mode[i] = 0, modeFailed
			}
		}
	}
}

// scheduled is the action that runs at a time, and since when.
func scheduled(now time.Time) (action int, started time.Time) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, e := range dayPlan {
		if at := midnight.Add(time.Duration(e.hour*60+e.minute) * time.Minute); !at.After(now) {
			action, started = e.action, at
		}
	}
	return action, started
}

// position is where a section is in the cycle that the master counts, or
// 255 if the controllers are to count by themselves.
func (m *Master) position(n int) int {
	s := &m.sections[n]
	cycle := 0
	if p := s.output[0]; p >= 1 && p <= maxPatterns {
		cycle = m.cycles[n][p]
	}
	if !s.syncOn || cycle == 0 {
		return syncByController
	}
	now := m.now()
	reference := s.started
	if m.reSync != syncAtActionStart {
		reference = time.Date(now.Year(), now.Month(), now.Day(), 0, m.reSync, 0, 0, now.Location())
	}
	seconds := int(now.Sub(reference) / time.Second)
	return min(254, ((seconds%cycle)+cycle)%cycle)
}

// failed is how many intersections of a section have been out of reach for
// too long.
func (m *Master) failed(n int) int {
	count := 0
	for _, x := range m.intersections[1:] {
		if x.section == n && x.comm == commNotResponding && m.cfg.Now().Sub(x.downSince) > time.Duration(m.sections[n].failTime)*time.Second {
			count++
		}
	}
	return count
}

// round looks after every controller once.
func (m *Master) round() {
	var all sync.WaitGroup
	for _, x := range m.intersections[1:] {
		if x.link != nil {
			all.Go(func() { m.visit(x) })
		}
	}
	all.Wait()
}

// visit asks a controller how it is when that is due, and tells it what to
// run when that is new or due again.
func (m *Master) visit(x *intersection) {
	m.mu.Lock()
	m.decide()
	now := m.cfg.Now()
	ask := now.Sub(x.polled) >= pollEvery
	pattern, position := 0, syncByController
	if x.section > 0 {
		pattern, position = m.sections[x.section].output[0], m.position(x.section)
	}
	counts := position != syncByController
	// In standby a controller is told so once, and then left alone.
	tell := x.comm == commResponding && (pattern != x.sent && (pattern > 0 || x.sent > 0) || counts != (x.sentSync != syncByController) && pattern > 0 ||
		pattern > 0 && now.Sub(x.sentAt) >= renewEvery)
	m.mu.Unlock()
	if !ask && !tell {
		return
	}

	err := x.connect()
	var got [len(statusColumns)]int
	if err == nil && ask {
		got, err = x.poll()
	}
	if err == nil && tell {
		err = x.command(pattern, position)
	}
	if err != nil && x.link.Conn != nil {
		x.link.Conn.Close()
		x.link.Conn = nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if ask {
		x.polled = now
	}
	if err != nil {
		if x.comm != commNotResponding {
			x.comm, x.downSince = commNotResponding, now
		}
		x.sent = -1 // it may start over, so tell it again
		return
	}
	if x.comm = commResponding; ask {
		x.status = got
	}
	if tell {
		x.sent, x.sentSync, x.sentAt = pattern, position, now
	}
}

func (x *intersection) connect() error {
	if x.link.Conn != nil {
		return nil
	}
	return x.link.Connect()
}

func (x *intersection) poll() (got [len(statusColumns)]int, err error) {
	var oids []string
	for _, k := range statusColumns {
		oids = append(oids, devicesOID+k.source)
	}
	res, err := x.link.Get(oids)
	if err != nil {
		return got, err
	}
	if res.Error != gosnmp.NoError || len(res.Variables) != len(oids) {
		return got, fmt.Errorf("the controller answered %s", res.Error)
	}
	for i, v := range res.Variables {
		got[i] = int(gosnmp.ToBigInt(v.Value).Int64())
	}
	return got, nil
}

func (x *intersection) command(pattern, position int) error {
	res, err := x.link.Set([]gosnmp.SnmpPDU{{Name: systemPatternOID, Type: gosnmp.Integer, Value: pattern}, {Name: systemSyncOID, Type: gosnmp.Integer, Value: position}})
	if err == nil && res.Error != gosnmp.NoError {
		err = fmt.Errorf("the controller answered %s", res.Error)
	}
	return err
}

// Manual sets a section's pattern by hand, as at the master's front panel;
// 0 ends that.
func (m *Master) Manual(n, pattern int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < 1 || n > maxSections || !validPattern(pattern) {
		return errors.New("no such section or pattern")
	}
	m.sections[n].manualOn[0], m.sections[n].manual[0] = pattern > 0, pattern
	return nil
}

func validPattern(p int) bool {
	return p >= 0 && p <= maxPatterns || p == patternFree || p == patternFlash
}
