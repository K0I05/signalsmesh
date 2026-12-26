package ntcip

import (
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ascsim"
)

// intersection is a simulated controller, a client for it, and the time
// that both live in.
type intersection struct {
	t       *testing.T
	sim     *ascsim.Controller
	client  *Client
	address string
	clock   atomic.Int64
}

func newIntersection(t *testing.T, cfg ascsim.Config, at time.Time) *intersection {
	x := &intersection{t: t}
	x.clock.Store(at.UnixNano())
	now := func() time.Time { return time.Unix(0, x.clock.Load()) }
	cfg.Now, cfg.Seed = now, 5
	sim, err := ascsim.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go sim.Serve(t.Context(), conn)
	x.sim, x.address = sim, conn.LocalAddr().String()
	x.client = NewClient(Options{Address: x.address})
	x.client.now = now
	t.Cleanup(x.client.Close)
	return x
}

func (x *intersection) read() map[string]any {
	x.t.Helper()
	v, errs := x.client.ReadSignal()
	if len(errs) > 0 {
		x.t.Fatal(errs)
	}
	return v
}

// run reads every second for a while, and returns the latest values.
func (x *intersection) run(d time.Duration, each func(v map[string]any)) map[string]any {
	x.t.Helper()
	all := map[string]any{}
	for range int(d / time.Second) {
		x.clock.Add(int64(time.Second))
		v := x.read()
		for k, y := range v {
			all[k] = y
		}
		if each != nil {
			each(v)
		}
	}
	return all
}

var morning = time.Date(2026, 6, 1, 8, 0, 0, 0, time.Local)

func TestReadSignal(t *testing.T) {
	for version := 1; version <= 2; version++ {
		x := newIntersection(t, ascsim.Config{Version: version}, morning)
		greens := map[string]int{}
		volume, values := 0.0, 0
		all := x.run(10*time.Minute, func(v map[string]any) {
			values += len(v)
			if s, ok := v["phases_green"]; ok {
				greens[s.(string)]++
			}
			if n, ok := v["detector2.volume"]; ok {
				volume += n.(float64)
			}
		})
		for k, want := range map[string]any{"pattern": 1.0, "plan": "pattern 1", "control": "timebase", "free_reason": "", "flash": "none",
			"preempt": "", "preempt_state": "inactive", "alarms": "", "failed_detectors": "", "clock_error": 0.0, "command": "", "priority_requests": 0.0} {
			if all[k] != want {
				t.Errorf("version %d: %s is %v, want %v", version, k, all[k], want)
			}
		}
		if greens["2, 6"] < 4 || greens["4, 8"] < 4 {
			t.Errorf("version %d: greens %v", version, greens)
		}
		// Phase 2 has 42 of 100 seconds, less its change, and may start early.
		if g, _ := all["phase2.green"].(float64); g < 30 || g > 70 {
			t.Errorf("version %d: the last green of phase 2 took %v", version, all["phase2.green"])
		}
		if _, ok := all["phase2.ended_by"]; ok != (version == 2) {
			t.Errorf("version %d: phase 2 ended by %v", version, all["phase2.ended_by"])
		}
		if volume < 30 || all["detector2.occupancy"] == nil {
			t.Errorf("version %d: counted %v vehicles, occupancy %v", version, volume, all["detector2.occupancy"])
		}
		if n := values / 600; n > 6 {
			t.Errorf("version %d: reports %d values a second", version, n)
		}
		info := x.client.SignalAttributes()
		if info == nil || len(info.Phases) != 8 || len(info.Rings) != 2 || info.BackupTime != 300 || len(info.Patterns) != 5 || len(info.Strategies) != 8 {
			t.Fatalf("version %d: %+v", version, info)
		}
		if p := info.Patterns[0]; p.Cycle != 100 || p.Offset != 20 || len(p.Splits) != 8 || p.Splits[1] != 42 || list(p.Coordinated) != "2, 6" {
			t.Errorf("version %d: pattern 1 is %+v", version, p)
		}
		if x.client.SignalAttributes() != nil {
			t.Error("described twice")
		}
	}
}

func TestSignalTroubles(t *testing.T) {
	x := newIntersection(t, ascsim.Config{}, morning)
	x.run(2*time.Minute, nil)
	do := func(a ascsim.Action) {
		t.Helper()
		if err := x.sim.Do(a); err != nil {
			t.Fatal(err)
		}
	}
	do(ascsim.Action{Do: "preempt", Value: 1, On: true})
	do(ascsim.Action{Do: "detector", Value: 3, Text: "open loop"})
	do(ascsim.Action{Do: "lowBattery", On: true})
	all := x.run(90*time.Second, nil)
	if all["preempt"] != "1" || all["preempt_state"] != "dwell" || all["failed_detectors"] != "3" || all["alarms"] != "low battery, detector fault" && all["alarms"] != "running free against the plan, low battery, detector fault" {
		t.Errorf("got preempt %q %q, detectors %q, alarms %q", all["preempt"], all["preempt_state"], all["failed_detectors"], all["alarms"])
	}
	do(ascsim.Action{Do: "mmuFlash", On: true})
	if all = x.run(2*time.Second, nil); all["flash"] != "mmu" || all["phases_green"] != "" {
		t.Errorf("in flash: %v", all)
	}
}

func TestHoldPattern(t *testing.T) {
	x := newIntersection(t, ascsim.Config{}, morning)
	hold := func(s string) error {
		p, err := ParsePattern(json.RawMessage(s))
		if err != nil {
			t.Fatal(err)
		}
		return x.client.HoldPattern(p, time.Second)
	}
	x.run(3*time.Minute, nil)
	if err := hold(`{"pattern": 5, "minutes": 20}`); err != nil {
		t.Fatal(err)
	}
	// Longer than the backup time of 5 minutes: it has to be renewed.
	all := x.run(15*time.Minute, nil)
	if all["plan"] != "pattern 5" || all["control"] != "system" || all["command"] != "pattern 5" || all["command_minutes_left"] != 5.0 {
		t.Errorf("holding: %v by %v, command %v for %v", all["plan"], all["control"], all["command"], all["command_minutes_left"])
	}
	all = x.run(7*time.Minute, nil) // 5 of the command, and 2 on its own
	if all["plan"] != "pattern 1" || all["command"] != "" || all["control"] != "standby" {
		t.Errorf("afterwards: %v by %v, command %v", all["plan"], all["control"], all["command"])
	}
	// Given back early.
	if err := hold(`"free"`); err != nil {
		t.Fatal(err)
	}
	if all = x.run(5*time.Second, nil); all["plan"] != "free" || all["free_reason"] != "commanded" {
		t.Errorf("free: %v", all)
	}
	if err := hold(`null`); err != nil {
		t.Fatal(err)
	}
	if all = x.run(5*time.Second, nil); all["plan"] != "pattern 1" {
		t.Errorf("given back: %v", all)
	}
	// When nobody renews it, the controller helps itself.
	if err := hold(`3`); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		x.clock.Add(int64(time.Minute))
		x.sim.State()
	}
	if s := x.sim.State(); s.Control != "backupMode" || s.Pattern != 1 {
		t.Errorf("without this program: pattern %d by %s", s.Pattern, s.Control)
	}
	if all = x.run(5*time.Second, nil); all["command_minutes_left"] != 0.0 {
		t.Errorf("a command that ran out goes on: %v", all)
	}
}

func TestHoldPatternRefusals(t *testing.T) {
	x := newIntersection(t, ascsim.Config{}, morning)
	x.run(time.Minute, nil)
	expect := func(p PatternCommand, every time.Duration, words string) {
		t.Helper()
		if err := x.client.HoldPattern(p, every); err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("%+v: %v, want something on %q", p, err, words)
		}
	}
	set := func(oid string, v int) {
		t.Helper()
		if err := x.client.set(oid, v); err != nil {
			t.Fatal(err)
		}
	}
	expect(PatternCommand{9, 10}, time.Second, "not programmed")
	expect(PatternCommand{17, 10}, time.Second, "up to 16")
	expect(PatternCommand{3, 10}, 5*time.Minute, "too short")
	set(operationalMode, 2)
	expect(PatternCommand{3, 10}, time.Second, "by hand")
	set(operationalMode, 0)
	set(systemPatternControl, 4)
	expect(PatternCommand{3, 10}, time.Second, "another system")
	expect(PatternCommand{0, 10}, time.Second, "another system")
	set(systemPatternControl, 0)
	set(unitBackupTime, 0)
	expect(PatternCommand{3, 10}, time.Second, "no backup time")
	if s := x.sim.State(); s.Wanted != 1 {
		t.Errorf("a refused command counts: %d", s.Wanted)
	}
}

func TestParsePattern(t *testing.T) {
	for s, want := range map[string]PatternCommand{`3`: {3, 60}, `null`: {0, 60}, `"free"`: {254, 60}, `{"pattern": "flash", "minutes": 5}`: {255, 5}, `{"pattern": null}`: {0, 60}} {
		if p, err := ParsePattern(json.RawMessage(s)); err != nil || p != want {
			t.Errorf("%s: %+v %v", s, p, err)
		}
	}
	for _, s := range []string{`0`, `254`, `1.5`, `"fast"`, `{}`, `[1]`, `{"pattern": 1, "minutes": 0}`, `{"pattern": 1, "minutes": 2000}`, `true`, ``} {
		if p, err := ParsePattern(json.RawMessage(s)); err == nil {
			t.Errorf("%s passes as %+v", s, p)
		}
	}
}

func TestRequestPriority(t *testing.T) {
	x := newIntersection(t, ascsim.Config{}, morning)
	x.run(2*time.Minute, nil)
	q, err := ParsePriority(json.RawMessage(`{"strategy": 4, "arrive": 30, "vehicle": "BUS-12"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.client.RequestPriority(q); err != nil {
		t.Fatal(err)
	}
	if all := x.run(5*time.Second, nil); all["priority_requests"] != 1.0 {
		t.Errorf("requests: %v", all["priority_requests"])
	}
	if all := x.run(100*time.Second, nil); all["priority_requests"] != 0.0 {
		t.Errorf("requests afterwards: %v", all["priority_requests"])
	}
	if err := x.client.RequestPriority(q); err == nil || !strings.Contains(err.Error(), "too soon") {
		t.Errorf("right after another: %v", err)
	}
	plain := newIntersection(t, ascsim.Config{NoPriority: true}, morning)
	if err := plain.client.RequestPriority(q); err == nil || !strings.Contains(err.Error(), "1211") {
		t.Errorf("without priority: %v", err)
	}
	if v := plain.read(); v["priority_requests"] != nil {
		t.Errorf("without priority: %v", v)
	}
}
