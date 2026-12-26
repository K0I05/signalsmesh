package ssmsim

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/ascsim"
	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// street is a master with controllers, and the time that they live in.
type street struct {
	t           *testing.T
	master      *Master
	controllers []*ascsim.Controller
	clock       atomic.Int64
}

func newStreet(t *testing.T, count int) *street {
	s := &street{t: t}
	s.clock.Store(time.Date(2026, 6, 1, 10, 0, 0, 0, time.Local).UnixNano())
	now := func() time.Time { return time.Unix(0, s.clock.Load()) }
	var addresses []string
	for range count {
		c, err := ascsim.New(ascsim.Config{Now: now, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go c.Serve(t.Context(), conn)
		s.controllers, addresses = append(s.controllers, c), append(addresses, conn.LocalAddr().String())
	}
	m, err := New(Config{Controllers: addresses, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range m.intersections[1:] {
		if x.link != nil {
			x.link.Timeout, x.link.Retries = 100*time.Millisecond, 0
		}
	}
	s.master = m
	return s
}

func (s *street) run(d time.Duration) {
	for range int(d / time.Second) {
		s.clock.Add(int64(time.Second))
		s.master.round()
	}
}

func (s *street) set(values map[string]int) gosnmp.SNMPError {
	s.master.mu.Lock()
	defer s.master.mu.Unlock()
	var changes []snmpsim.Change[*Master]
	for _, o := range s.master.agent.Tree.All() {
		if v, ok := values[o.Name]; ok {
			if code := o.Check(s.master, v); code != gosnmp.NoError {
				return code
			}
			changes = append(changes, snmpsim.Change[*Master]{Object: o, Value: v})
		}
	}
	if len(changes) != len(values) {
		s.t.Fatalf("no such objects among %v", values)
	}
	_, code := s.master.commit(changes, "")
	return code
}

// expect checks what the master and the first controller of a section run.
func (s *street) expect(when string, section, pattern int, mode string, controller, runs int, by string) {
	s.t.Helper()
	if k := s.master.State().Sections[section-1]; k.Pattern != pattern || k.Mode != mode {
		s.t.Errorf("%s: section %d has pattern %d by %s, want %d by %s", when, section, k.Pattern, k.Mode, pattern, mode)
	}
	if c := s.controllers[controller].State(); c.Wanted != runs || c.Control != by {
		s.t.Errorf("%s: controller %d goes by pattern %d from %s, want %d from %s", when, controller, c.Wanted, c.Control, runs, by)
	}
}

func TestHierarchy(t *testing.T) {
	s := newStreet(t, 4)
	if k := s.master.State().Sections[0]; k.Mode != "failed" || k.Pattern != 0 {
		t.Errorf("before any controller answered: %+v", k)
	}
	s.run(20 * time.Second)
	s.expect("by the schedule", 1, 1, "timebase", 0, 1, "systemControl")
	s.expect("without a schedule", 2, 0, "failed", 2, 2, "timebase") // the controllers have a schedule of their own

	if code := s.set(map[string]int{"centralOperationEnable.2": 2, "centralOperation.2": 3}); code != gosnmp.NoError {
		t.Fatal(code)
	}
	// Longer than the controllers' backup time: the master renews it.
	s.run(10 * time.Minute)
	s.expect("by the central system", 2, 3, "central", 2, 3, "systemControl")
	s.master.Manual(2, 5)
	s.run(5 * time.Second)
	s.expect("by hand", 2, 5, "manual", 3, 5, "systemControl")
	s.master.Manual(2, 0)
	s.run(5 * time.Second)
	s.expect("by the central system again", 2, 3, "central", 2, 3, "systemControl")
	s.run(5 * time.Minute)
	s.expect("after the backup time", 2, 0, "failed", 2, 2, "systemStandby")
	if on := s.master.sections[2].centralOn[0]; on {
		t.Error("centralOperationEnable outlives the backup time")
	}
	for _, bad := range []map[string]int{{"centralOperation.1": 17}, {"centralOperationEnable.1": 3}, {"systemReSyncControl.0": 1440}, {"cycleLength.1.1": 20}} {
		if code := s.set(bad); code != gosnmp.BadValue {
			t.Errorf("%v: %s", bad, code)
		}
	}
}

func TestLostControllers(t *testing.T) {
	s := newStreet(t, 2)
	s.run(10 * time.Second)
	s.controllers[0].Do(ascsim.Action{Do: "communications"})
	s.run(20 * time.Second)
	if x := s.master.State(); x.Intersections[0].Communication != "notResponding" || x.Intersections[1].Communication != "responding" || x.Sections[0].Mode != "failed" || x.Sections[0].Failed != 0 {
		t.Errorf("with one silent: %+v", x)
	}
	s.run(5 * time.Minute)
	if k := s.master.State().Sections[0]; k.Failed != 1 {
		t.Errorf("silent for five minutes: %+v", k)
	}
	s.controllers[0].Do(ascsim.Action{Do: "communications", On: true})
	s.run(15 * time.Second)
	s.expect("back again", 1, 1, "timebase", 0, 1, "systemControl")
}

func TestSync(t *testing.T) {
	s := newStreet(t, 2)
	s.set(map[string]int{"ssmSystemSyncControlEnable.1": 2, "systemReSyncControl.0": 1})
	s.run(10 * time.Second)
	// 10:00:10 is 35950 s after 00:01, so 50 s into a cycle of 100 s.
	if p := s.master.position(1); p != 50 {
		t.Errorf("position %d", p)
	}
	s.run(5 * time.Minute)
	// The controller has an offset of 20 s from the master's cycle.
	want := s.master.position(1) - 20
	if c := s.controllers[0].State(); c.Transition || (int(c.Position)-want+101)%100 > 2 {
		t.Errorf("controller at %.1f, want about %d; in transition: %t", c.Position, want, c.Transition)
	}
}
