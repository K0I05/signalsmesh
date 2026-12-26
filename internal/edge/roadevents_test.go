package edge

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/dmssim"
)

// step lets a second go by and reads the detector's outputs: 1 for a
// stopped vehicle, 2 for a wrong-way driver.
func (c *corridor) step(seconds int, stopped, wrong bool) {
	for range seconds {
		c.gone.Add(int64(time.Second))
		c.dev.SetOutput(1, 1, stopped)
		c.dev.SetOutput(2, 2, wrong)
		c.agent.PollOutputs(c.agent.polls["loops"])
		c.tend()
	}
}

func (c *corridor) expectRule(name, state, message string) {
	c.t.Helper()
	for _, r := range c.agent.Status().Rules {
		if r.Name == name && r.State != state {
			c.t.Errorf("%s: state %q, want %q", name, r.State, state)
		}
	}
	if got, _ := c.dev.Showing(); got != message {
		c.t.Errorf("sign shows %q, want %q", got, message)
	}
}

const stoppedRule = `
stoppedVehicles:
  - {name: shoulder, token: d, detectors: [{name: loops, outputs: [1]}], signs: [{name: sign, text: VEHICLE}]}
`
const wrongWayRule = `
wrongWay:
  - {name: ramp, token: e, holdFor: 5m, detectors: [{name: loops, outputs: [2]}], signs: [{name: sign, text: WRONG WAY}]}
`

func TestStoppedVehicle(t *testing.T) {
	c := newCorridor(t, stoppedRule)
	c.step(40, false, false)
	c.expectRule("shoulder", "clear", "")
	for range 5 { // vehicles that only pass
		c.step(4, true, false)
		c.step(1, false, false)
	}
	c.expectRule("shoulder", "clear", "")
	c.step(12, true, false)
	c.expectRule("shoulder", "active", "VEHICLE")
	c.step(15*60, true, false) // longer than one warning lasts
	c.expectRule("shoulder", "active", "VEHICLE")
	// The detector gives up on a vehicle that stands for long.
	c.dev.SetZoneStatus(1, 5)
	c.step(60, false, false)
	c.expectRule("shoulder", "active", "VEHICLE")
	c.dev.SetZoneStatus(1, 2)
	c.step(20, false, false)
	c.expectRule("shoulder", "active", "VEHICLE")
	c.step(15, false, false)
	c.expectRule("shoulder", "clear", "")
}

func TestStoppedVehicleFaults(t *testing.T) {
	c := newCorridor(t, stoppedRule)
	// A broken detector may switch its outputs on.
	c.dev.SetZoneStatus(1, 10)
	c.step(60, true, false)
	c.expectRule("shoulder", "unknown", "")
	c.dev.SetZoneStatus(1, 2)
	c.step(12, true, false)
	c.expectRule("shoulder", "active", "VEHICLE")
	// Breaking down does not clear a warning; it ends by itself.
	c.dev.SetZoneStatus(1, 10)
	c.step(120, false, false)
	c.expectRule("shoulder", "unknown", "VEHICLE")
	c.step(9*60, false, false)
	c.expectRule("shoulder", "unknown", "")
}

func TestWrongWay(t *testing.T) {
	c := newCorridor(t, wrongWayRule)
	c.dev.SetZoneStatus(2, 4) // no activity, as it should be
	c.step(5, false, false)
	c.expectRule("ramp", "clear", "")
	c.step(1, false, true) // one sighting is enough
	c.expectRule("ramp", "active", "WRONG WAY")
	c.step(200, false, false)
	c.expectRule("ramp", "active", "WRONG WAY")
	// A restart does not end the warning.
	c.agent.Close()
	c.start()
	c.step(60, false, false)
	c.expectRule("ramp", "active", "WRONG WAY")
	c.step(60, false, false)
	c.expectRule("ramp", "clear", "")

	// A person who knows better takes it down for good, and the next driver
	// counts again.
	c.step(1, false, true)
	c.step(1, false, false)
	c.expectRule("ramp", "active", "WRONG WAY")
	if err := c.agent.rules[0].execute(command{Name: "write", Params: json.RawMessage(`{"stream": "paused", "value": 1}`)}); err != nil {
		t.Fatal(err)
	}
	c.step(90, false, false)
	c.expectRule("ramp", "clear", "")
	c.step(1, false, true)
	c.expectRule("ramp", "active", "WRONG WAY")

	// An output that stays on is stuck, not a driver.
	c.step(10*60, false, true)
	c.expectRule("ramp", "unknown", "")
}

func TestWrongWayFault(t *testing.T) {
	c := newCorridor(t, wrongWayRule)
	c.dev.SetZoneStatus(2, 10)
	c.step(5, false, true)
	c.expectRule("ramp", "unknown", "")
}

func TestRulesShareASign(t *testing.T) {
	c := newCorridor(t, stoppedRule+strings.Replace(wrongWayRule, "holdFor: 5m", "holdFor: 5m, priority: 200", 1))
	queue := func() { c.step(20, true, false); c.gone.Add(-int64(20 * time.Second)); c.pass(100, 10) }
	c.pass(100, 10)
	c.pass(100, 10)
	c.expectRule("km-41", "stopped", "STOPPED")
	queue()
	c.expectRule("shoulder", "active", "VEHICLE")
	c.step(1, true, true)
	c.expectRule("ramp", "active", "WRONG WAY")
	for i, want := range []int{1, 0, 0} { // most urgent first
		if got := c.agent.Status().Rules[i]; got.SignsShowing != want || got.SignError != "" {
			t.Errorf("rule %d: %+v", i, got)
		}
	}
	// Once the driver is gone, the next most urgent takes over, although its
	// priority is lower.
	for range 16 {
		queue()
	}
	c.expectRule("ramp", "clear", "VEHICLE")
	for range 3 {
		c.step(20, false, false)
		c.gone.Add(-int64(20 * time.Second))
		c.pass(100, 10)
	}
	c.expectRule("shoulder", "clear", "STOPPED")
	for range 3 {
		c.pass(100, 100)
	}
	c.expectRule("km-41", "clear", "")
}

// A warning whose detector went silent gives way only to more urgent ones.
func TestSilentRuleKeepsItsWarning(t *testing.T) {
	c := newCorridor(t, stoppedRule)
	c.step(12, true, false)
	c.expectRule("shoulder", "active", "VEHICLE")
	for range 6 { // zone samples go on, outputs don't
		c.pass(100, 10)
		c.dev.Remove("1.3.6.1.4.1.1206.4.2.4.2")
	}
	c.expectRule("shoulder", "unknown", "VEHICLE")
	for range 30 {
		c.pass(100, 10)
	}
	c.expectRule("km-41", "stopped", "STOPPED")
}

func TestRoadEventConfigErrors(t *testing.T) {
	for name, rules := range map[string]string{
		"valid":          `{stoppedVehicles: [{name: a, token: a, detectors: [{name: d, outputs: [1]}], signs: [{name: s}]}], wrongWay: [{name: b, token: b, detectors: [{name: d, outputs: [2]}], signs: [{name: s}]}]}`,
		"unread output":  `{wrongWay: [{name: b, token: b, detectors: [{name: d, outputs: [3]}], signs: [{name: s}]}]}`,
		"no outputs":     `{wrongWay: [{name: b, token: b, detectors: [{name: d}], signs: [{name: s}]}]}`,
		"no detectors":   `{wrongWay: [{name: b, token: b, signs: [{name: s}]}]}`,
		"no signs":       `{wrongWay: [{name: b, token: b, detectors: [{name: d, outputs: [2]}]}]}`,
		"hold":           `{wrongWay: [{name: b, token: b, holdFor: 3h, detectors: [{name: d, outputs: [2]}], signs: [{name: s}]}]}`,
		"stale":          `{stoppedVehicles: [{name: a, token: a, staleAfter: 2s, detectors: [{name: d, outputs: [1]}], signs: [{name: s}]}]}`,
		"same sign":      `{wrongWay: [{name: a, token: a, detectors: [{name: d, outputs: [1]}], signs: [{name: s}]}, {name: b, token: b, detectors: [{name: d, outputs: [2]}], signs: [{name: s}]}]}`,
		"same name":      `{stoppedVehicles: [{name: a, token: a, detectors: [{name: d, outputs: [1]}], signs: [{name: s}]}], wrongWay: [{name: a, token: b, detectors: [{name: d, outputs: [2]}], signs: [{name: s}]}]}`,
		"unknown fields": `{wrongWay: [{name: b, token: b, zones: [1], detectors: [{name: d, outputs: [2]}], signs: [{name: s}]}]}`,
	} {
		cfg := `{server: "http://localhost", ntcip: [{name: s, kind: sign, address: h, token: t1, writable: true},
			{name: d, kind: detector, address: h, token: t3, outputs: [1, 2]}], ` + strings.TrimPrefix(rules, "{")
		if _, err := ParseConfig([]byte(cfg)); (err == nil) != (name == "valid") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A wrong-way driver can't wait for a person's message to end; a stopped
// vehicle can.
func TestWrongWayReplacesPeoplesMessages(t *testing.T) {
	c := newCorridor(t, stoppedRule+wrongWayRule)
	send := func(v string) error { return c.agent.polls["sign"].src.Write("message", json.RawMessage(v)) }
	if err := send(`"ROAD WORK"`); err != nil {
		t.Fatal(err)
	}
	c.step(12, true, false)
	c.expectRule("shoulder", "active", "ROAD WORK")
	c.step(1, false, true)
	c.expectRule("ramp", "active", "WRONG WAY")
	if err := send(`"ROAD WORK"`); err == nil || !strings.Contains(err.Error(), "higher priority") {
		t.Errorf("a message during a wrong-way warning: %v", err)
	}
	c.step(5*60+40, false, false)
	c.expectRule("ramp", "clear", "")
	if err := send(`"ROAD WORK"`); err != nil {
		t.Errorf("a message after it: %v", err)
	}
}

// The rules against a sign that follows the standard strictly and shares no
// code with ours.
func TestRulesOnStrictSign(t *testing.T) {
	for _, version := range []int{1, 2} {
		c := newCorridor(t, stoppedRule+wrongWayRule)
		s, err := dmssim.New(dmssim.Config{Version: version})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go s.Serve(t.Context(), conn)
		c.agent.Close()
		c.cfg.NTCIP[0].Address = conn.LocalAddr().String()
		c.start()
		expect := func(when, multi string) {
			t.Helper()
			if got := s.State().Multi; got != multi {
				t.Errorf("version %d, %s: the sign shows %q, want %q", version, when, got, multi)
			}
		}
		send := func(v string) error { return c.agent.polls["sign"].src.Write("message", json.RawMessage(v)) }
		c.step(12, true, false)
		expect("stopped vehicle", "VEHICLE")
		if err := send(`"ROAD WORK"`); err != nil {
			t.Fatal(err)
		}
		c.step(30, true, false)
		expect("a person's message", "ROAD WORK")
		c.step(1, true, true)
		expect("wrong-way driver", "WRONG WAY")
		c.step(5*60+5, true, false)
		expect("the driver is gone", "VEHICLE")
		c.step(40, false, false)
		expect("the vehicle is gone", "")
		if err := send(`"ROAD WORK"`); err != nil {
			t.Errorf("version %d, a message afterwards: %v", version, err)
		}
	}
}

// Where a detector can't tell that it is broken, an output that goes on with
// a fault is no evidence of a driver.
func TestWrongWayFailsafeOn(t *testing.T) {
	c := newCorridor(t, wrongWayRule)
	c.dev.Remove("1.3.6.1.4.1.1206.4.2.4.1.5.1.14") // zone states, which version 1 lacks
	c.dev.SetOutputMode(2, true, false)
	c.step(5, false, true)
	c.expectRule("ramp", "unknown", "")
	c.dev.SetOutputMode(2, false, false)
	c.step(1, false, false)
	c.step(1, false, true)
	c.expectRule("ramp", "active", "WRONG WAY")
}
