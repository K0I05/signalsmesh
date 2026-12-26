package ascsim

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// What the simulator leaves out, all of it optional.
var absent = []string{
	"ascBlock", "scpBlock", "prsServiceRequest", // block objects, and the talk between two halves that are one here
	"controllerBeginDST", "controllerEndDST", // rules for daylight saving of one's own
	"daylightSaving",
}

func TestObjectsAreTheStandards(t *testing.T) {
	for version, list := range map[int][]mibObject{1: mib1, 2: mib2} {
		list = append(slices.Clone(list), mib1211...)
		if version == 2 {
			list = append(list, mibObject{"priorityRequestTimeOfRequest", "4.2.11.1.1.1.14", read},
				mibObject{"prgPriorityRequestAbsolute", "4.2.11.2.8.0", send}, mibObject{"prgPriorityUpdateAbsolute", "4.2.11.2.9.0", send})
		}
		known := map[string]mibObject{}
		for _, m := range list {
			known[m.name] = m
		}
		found := map[string]bool{}
		for _, o := range treeFor(version, true).All() {
			name, index, _ := strings.Cut(o.Name, ".")
			m, ok := known[name]
			if !ok {
				t.Errorf("version %d has no %s", version, o.Name)
				continue
			}
			found[name] = true
			want := ".1.3.6.1.4.1.1206." + m.oid
			if !strings.HasSuffix(m.oid, ".0") {
				want += "." + index
			} else if index != "0" {
				t.Errorf("%s stands alone", o.Name)
			}
			if got := snmpsim.FormatOID(o.OID); got != want {
				t.Errorf("version %d: %s is at %s, want %s", version, o.Name, got, want)
			}
			access := read
			if o.Check != nil {
				access = write
			}
			if o.Get == nil {
				access = send
			}
			if name == "prgPriorityStatusBuffer" {
				m.access = read // the MIB calls it not accessible, and the text says to read it
			}
			if access != m.access {
				t.Errorf("version %d: access to %s is %d, want %d", version, o.Name, access, m.access)
			}
		}
		for _, m := range list {
			if !found[m.name] && !slices.ContainsFunc(absent, func(p string) bool { return strings.HasPrefix(m.name, p) }) {
				t.Errorf("version %d: %s is missing", version, m.name)
			}
		}
	}
}

// connect serves a controller and returns a client for it.
func connect(t *testing.T, cfg Config) (*Controller, *gosnmp.GoSNMP) {
	t.Helper()
	cfg.Seed = 3
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go c.Serve(t.Context(), conn)
	return c, client(t, conn.LocalAddr(), "public")
}

func client(t *testing.T, a net.Addr, community string) *gosnmp.GoSNMP {
	t.Helper()
	g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(a.(*net.UDPAddr).Port), Community: community, Version: gosnmp.Version1, Timeout: 2 * time.Second, MaxOids: 60}
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Conn.Close() })
	return g
}

func oidOf(c *Controller, name string) string {
	for _, o := range c.agent.Tree.All() {
		if o.Name == name {
			return snmpsim.FormatOID(o.OID)
		}
	}
	panic("no object " + name)
}

type session struct {
	t *testing.T
	c *Controller
	g *gosnmp.GoSNMP
}

func (s session) set(name string, value any) gosnmp.SNMPError {
	s.t.Helper()
	pdu := gosnmp.SnmpPDU{Name: oidOf(s.c, name), Type: gosnmp.Integer, Value: value}
	if _, ok := value.([]byte); ok {
		pdu.Type = gosnmp.OctetString
	}
	r, err := s.g.Set([]gosnmp.SnmpPDU{pdu})
	if err != nil {
		s.t.Fatal(err)
	}
	return r.Error
}

func (s session) must(name string, value any) {
	s.t.Helper()
	if code := s.set(name, value); code != gosnmp.NoError {
		s.t.Fatalf("setting %s to %v: %s", name, value, code)
	}
}

func (s session) get(name string) string {
	s.t.Helper()
	r, err := s.g.Get([]string{oidOf(s.c, name)})
	if err != nil || r.Error != gosnmp.NoError {
		s.t.Fatalf("reading %s: %v %v", name, err, r)
	}
	if b, ok := r.Variables[0].Value.([]byte); ok {
		return string(b)
	}
	return fmt.Sprint(r.Variables[0].Value)
}

func TestWalk(t *testing.T) {
	for version := 1; version <= 2; version++ {
		c, g := connect(t, Config{Version: version})
		n, last := 0, ""
		if err := g.Walk(".1.3.6.1.4.1.1206", func(p gosnmp.SnmpPDU) error { n++; last = p.Name; return nil }); err != nil {
			t.Fatal(err)
		}
		want := 0
		for _, o := range c.agent.Tree.All() {
			if o.Get != nil {
				want++
			}
		}
		if n != want {
			t.Errorf("version %d: a walk found %d of %d objects, up to %s", version, n, want, last)
		}
	}
}

func TestTransactions(t *testing.T) {
	c, g := connect(t, Config{WriteCommunity: "one"})
	g.Community = "one"
	s := session{t, c, g}
	want := func(name, v string) {
		t.Helper()
		if got := s.get(name); got != v {
			t.Errorf("%s is %q, want %q", name, got, v)
		}
	}
	// Ordinary parameters may change at once, those of the structure not.
	s.must("phaseMinimumGreen.2", 12)
	want("phaseMinimumGreen.2", "12")
	if code := s.set("phaseConcurrency.2", []byte{5}); code != gosnmp.GenErr {
		t.Errorf("changed the concurrency without a transaction: %s", code)
	}
	if code := s.set("dbCreateTransaction.0", 3); code != gosnmp.BadValue {
		t.Errorf("verified nothing: %s", code)
	}
	s.must("dbCreateTransaction.0", 2)
	s.must("phaseConcurrency.2", []byte{5})
	s.must("phaseMinimumGreen.2", 9)
	want("phaseMinimumGreen.2", "12") // buffered
	s.must("dbCreateTransaction.0", 3)
	want("dbCreateTransaction.0", "6")
	want("dbVerifyStatus.0", "2")
	want("dbVerifyError.0", "PHASE 06 MUTUAL FAULT")
	if code := s.set("phaseMinimumGreen.2", 9); code != gosnmp.GenErr {
		t.Errorf("changed a parameter after the check: %s", code)
	}
	s.must("systemPatternControl.0", 2) // control goes on
	// Mend it.
	s.must("dbCreateTransaction.0", 2)
	s.must("phaseConcurrency.2", []byte{5, 6})
	s.must("dbCreateTransaction.0", 3)
	want("dbVerifyError.0", "NO VERIFICATION ERROR")
	want("dbVerifyStatus.0", "3")
	s.must("dbCreateTransaction.0", 1)
	want("phaseMinimumGreen.2", "9")
	want("phaseConcurrency.2", "\x05\x06")
	want("dbCreateTransaction.0", "1")
	// What fails the check is thrown away.
	s.must("dbCreateTransaction.0", 2)
	s.must("sequenceData.1.1", []byte{1, 3, 2, 4})
	s.must("dbCreateTransaction.0", 3)
	want("dbVerifyError.0", "SEQ 01 CG SEQ FAULT")
	s.must("dbCreateTransaction.0", 1)
	want("sequenceData.1.1", "\x01\x02\x03\x04")
}

func TestDefaultsPassTheCheck(t *testing.T) {
	if e := defaults(0).check(2); e != "" {
		t.Error(e)
	}
}

func TestReservedBitsAndRanges(t *testing.T) {
	c, g := connect(t, Config{})
	s := session{t, c, g}
	for name, v := range map[string]any{"unitControl.0": 1, "preemptControl.1": 16, "channelFlash.1": 1, "timebaseAscAuxillaryFunction.1": 32,
		"phaseControlGroupHold.1": 256, "vehicleDetectorCallPhase.1": 17, "dbCreateTransaction.0": 6, "unitAutoPedestrianClear.0": 0} {
		if code := s.set(name, v); code != gosnmp.BadValue {
			t.Errorf("%s took %v: %s", name, v, code)
		}
	}
	s.must("vehicleDetectorOptions.1", detYellowLock|detRedLock)
	if got := s.get("vehicleDetectorOptions.1"); got != fmt.Sprint(detYellowLock) {
		t.Errorf("both locks on give %s", got)
	}
}

func TestBackupMode(t *testing.T) {
	b := newBench(t, Config{}, rushAt)
	b.run(time.Minute, nil)
	set := func(name string, v int) {
		o := b.agent.Tree.Find(snmpsim.ParseOID(oidOf(b.Controller, name)))
		if _, code := b.commit([]change{{Object: o, Value: v}}, "public"); code != gosnmp.NoError {
			t.Fatal(code)
		}
	}
	set("unitBackupTime.0", 60)
	set("systemPatternControl.0", 3)
	b.run(50*time.Second, nil)
	if b.plan.source != bySystem || b.plan.wanted != 3 {
		t.Fatalf("the system asked for 3, and gets %d by %d", b.plan.wanted, b.plan.source)
	}
	set("systemPatternControl.0", 3)
	b.run(50*time.Second, nil)
	if b.plan.source != bySystem {
		t.Fatal("a write didn't renew the command")
	}
	b.run(3*time.Minute, nil)
	if b.plan.source != byBackup || b.control.pattern != 0 || b.plan.running != 1 {
		t.Errorf("without word from the system: source %d, command %d, runs %d", b.plan.source, b.control.pattern, b.plan.running)
	}
}

func TestPriority(t *testing.T) {
	b := newBench(t, Config{}, rushAt)
	b.db.single[timeToLive] = 600
	b.run(5*time.Minute, nil)
	served, bent := 0, 0
	for i := range 20 {
		q := request{id: i + 1, vehicle: "BUS-0000000000001", class: 5, level: 5, strategy: 4, arrive: 25, depart: 30, received: b.ticks}
		if code := b.message(msgRequest, q); code != gosnmp.NoError {
			t.Fatal(code)
		}
		altered := false
		b.run(2*time.Minute+time.Duration(i)*7*time.Second, func() {
			for _, r := range b.prio.requests {
				if r.id == q.id {
					altered = altered || r.altered
				}
			}
		})
		switch old := b.prio.find(q); {
		case old == nil:
			t.Fatalf("request %d is gone", i)
		case old.status == reqCompleted:
			served++
		default:
			t.Logf("request %d ended as %d", i, old.status)
		}
		if altered {
			bent++
		}
		if old := b.prio.find(q); !old.open() {
			b.message(msgClear, q)
		}
	}
	if served < 18 || bent < 5 {
		t.Errorf("%d of 20 served, the timing changed for %d", served, bent)
	}
	if b.plan.running != 1 || b.plan.transitioning {
		t.Error("priority upset the coordination")
	}
}

func TestPreemptions(t *testing.T) {
	b := newBench(t, Config{}, rushAt)
	b.run(7*time.Minute, nil)
	b.inputs.preempt[4] = true
	b.run(40*time.Second, nil)
	if !b.green(1) || !b.green(6) || b.pre.state(b.Controller, 4) != preDwell {
		t.Fatalf("preempt 4 has %+v", b.rings[:2])
	}
	b.inputs.preempt[1] = true // a train goes first
	saw := map[int]bool{}
	b.run(80*time.Second, func() { saw[b.pre.state(b.Controller, 1)] = true })
	if !saw[preTrack] || !b.green(2) || !b.green(6) || b.pre.state(b.Controller, 4) != preWaiting {
		t.Fatalf("preempt 1 went through %v and has %+v", saw, b.rings[:2])
	}
	b.inputs.preempt = [maxPreempts + 1]bool{}
	b.run(3*time.Minute, nil)
	if b.pre.current != 0 || b.plan.running != 1 {
		t.Errorf("afterwards: preempt %d, pattern %d", b.pre.current, b.plan.running)
	}
}
