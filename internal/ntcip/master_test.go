package ntcip

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/its-simulators/sim/ascsim"
	"github.com/K0I05/its-simulators/sim/ssmsim"
)

// newMaster is a simulated field master with two controllers, one for each
// of its sections, and a client for the master.
func newMaster(t *testing.T) (*ssmsim.Master, *ascsim.Controller, *Client) {
	var addresses []string
	var first *ascsim.Controller
	for i := range 2 {
		c, err := ascsim.New(ascsim.Config{Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go c.Serve(t.Context(), conn)
		if addresses = append(addresses, conn.LocalAddr().String()); i == 0 {
			first = c
		}
	}
	m, err := ssmsim.New(ssmsim.Config{Controllers: addresses})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go m.Serve(t.Context(), conn)
	c := NewClient(Options{Address: conn.LocalAddr().String()})
	t.Cleanup(c.Close)
	for range 50 {
		if i := m.State().Intersections; i[0].Communication == "responding" && i[1].Communication == "responding" {
			return m, first, c
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the master doesn't reach its controllers")
	return nil, nil, nil
}

func TestReadMaster(t *testing.T) {
	m, _, c := newMaster(t)
	v, errs := c.ReadMaster()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for k, want := range map[string]any{"section1.mode": "schedule", "section2.mode": "none", "section2.plan": "standby", "section1.failed_intersections": 0.0,
		"section1.command": "", "intersection1.communication": "ok", "intersection2.communication": "ok"} {
		if v[k] != want {
			t.Errorf("%s is %v, want %v", k, v[k], want)
		}
	}
	if v["section1.pattern"] != float64(m.State().Sections[0].Pattern) || v["intersection1.control"] == nil || v["section3.mode"] != nil || v["intersection3.communication"] != nil {
		t.Errorf("read %v", v)
	}
	info := c.MasterAttributes()
	if info == nil || len(info.Sections) != 2 || info.Sections[0].Name != "Main Street" || info.Sections[0].Cycles[2] != 110 || len(info.Intersections) != 2 ||
		info.Intersections[1].Section != 2 || info.Patterns != 16 || info.BackupTime != 900 {
		t.Errorf("described as %+v", info)
	}
	if c.MasterAttributes() != nil {
		t.Error("described twice")
	}
	if v, _ = c.ReadMaster(); len(v) > 6 {
		t.Errorf("reports again what did not change: %v", v)
	}
}

func TestHoldSection(t *testing.T) {
	m, _, c := newMaster(t)
	do := func(s string) error {
		t.Helper()
		n, p, err := ParseSection(json.RawMessage(s))
		if err != nil {
			t.Fatal(err)
		}
		return c.HoldSection(n, p, time.Second)
	}
	read := func() map[string]any {
		t.Helper()
		v, errs := c.ReadMaster()
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		return v
	}
	read()
	if err := do(`{"section": 2, "pattern": 3, "minutes": 30}`); err != nil {
		t.Fatal(err)
	}
	if v := read(); v["section2.plan"] != "pattern 3" || v["section2.mode"] != "central" || v["section2.command_minutes_left"] != 30.0 {
		t.Errorf("holding: %v", v)
	}
	// Renewed after a third of the backup time, and ended after half an hour.
	for _, minutes := range []int{6, 31} {
		c.now = func() time.Time { return time.Now().Add(time.Duration(minutes) * time.Minute) }
		before := m.State().Backup
		time.Sleep(1100 * time.Millisecond)
		read()
		if s := m.State(); minutes == 6 && (s.Backup < before || s.Sections[1].Pattern != 3) {
			t.Errorf("not renewed: %d s left after %d, %+v", s.Backup, before, s.Sections[1])
		} else if minutes == 31 && s.Sections[1].Mode != "failed" {
			t.Errorf("not ended: %+v", s.Sections[1])
		}
	}
	c.now = time.Now
	// Given back early, the section goes by the master's schedule again.
	if err := do(`{"section": 1, "pattern": "free"}`); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Sections[0]; s.Pattern != 254 || s.Mode != "central" {
		t.Errorf("free: %+v", s)
	}
	if err := do(`{"section": 1, "pattern": null}`); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Sections[0]; s.Mode != "timebase" {
		t.Errorf("given back: %+v", s)
	}

	for s, words := range map[string]string{`{"section": 9, "pattern": 1}`: "sections 1 to 4", `{"section": 1, "pattern": 17}`: "up to 16"} {
		if err := do(s); err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("%s: %v", s, err)
		}
	}
	m.Manual(1, 2)
	if err := do(`{"section": 1, "pattern": 1}`); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("set by hand: %v", err)
	}
	m.Manual(1, 0)
	if err := c.command(1, 5); err != nil { // as another system would
		t.Fatal(err)
	}
	for _, s := range []string{`{"section": 1, "pattern": 1}`, `{"section": 1, "pattern": null}`} {
		if err := do(s); err == nil || !strings.Contains(err.Error(), "another system") {
			t.Errorf("%s: %v", s, err)
		}
	}
	if err := c.releaseSection(1); err != nil {
		t.Fatal(err)
	}
	if err := c.set(masterBackupTime, 0); err != nil {
		t.Fatal(err)
	}
	if err := do(`{"section": 1, "pattern": 1}`); err == nil || !strings.Contains(err.Error(), "no backup time") {
		t.Errorf("without a backup time: %v", err)
	}
	if _, _, err := ParseSection(json.RawMessage(`3`)); err == nil {
		t.Error("a command without a section passes")
	}
}
