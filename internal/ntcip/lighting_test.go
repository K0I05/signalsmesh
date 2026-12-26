package ntcip_test

import (
	"encoding/json"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/elmssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/simagent"
)

// lights is a simulated controller that shares no code with this package,
// at noon by default, and its clock.
func lights(t *testing.T, cfg elmssim.Config) (*elmssim.Controller, *ntcip.Client, func(time.Duration)) {
	t.Helper()
	var ahead atomic.Int64
	noon := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	cfg.Clock = func() time.Time { return noon.Add(time.Duration(ahead.Load())) }
	s, err := elmssim.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Agent().Serve(t.Context(), conn)
	c := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: time.Second})
	t.Cleanup(c.Close)
	return s, c, func(d time.Duration) { ahead.Add(int64(d)) }
}

func act(t *testing.T, s simagent.Device, a simagent.Action) {
	t.Helper()
	s.Agent().Mu.Lock()
	defer s.Agent().Mu.Unlock()
	if err := s.Act(a); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if v == nil {
			if x, ok := got[k]; ok {
				t.Errorf("%s = %v, want nothing", k, x)
			}
		} else if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func readLights(t *testing.T, c *ntcip.Client, only ...int) map[string]any {
	t.Helper()
	v, errs := c.ReadLights(only)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return v
}

var lightVersions = []string{"2", "3", "draft"}

func order(t *testing.T, c *ntcip.Client, stream, value string) {
	t.Helper()
	o, err := ntcip.ParseLights(stream, json.RawMessage(value))
	if err == nil {
		err = c.SetLights(o)
	}
	if err != nil {
		t.Fatalf("%s %s: %v", stream, value, err)
	}
}

func TestLights(t *testing.T) {
	for _, version := range lightVersions {
		t.Run(version, func(t *testing.T) {
			s, c, wait := lights(t, elmssim.Config{Version: version})
			v := readLights(t, c)
			expect(t, v, map[string]any{"luminaires": 24.0, "luminaires_on": 0.0, "luminaire_faults": 0.0, "error": false, "faults": "",
				"light1.on": false, "light1.level": 0.0, "light1.status": "ok", "light1.voltage": 240.0, "light1.current": 0.0,
				"circuit1.on": true, "circuit1.voltage_an": 240.0, "circuit1.voltage_ab": nil, "circuit1.leakage": 2.0, "service1.on": true,
				"zone1.switch_mode": "schedule"})
			if version != "draft" {
				expect(t, v, map[string]any{"photocell": "day", "circuit1.energy": 1900.0})
			}
			if version == "3" && v["light_level"].(float64) < 1000 {
				t.Errorf("light_level is %v at noon", v["light_level"])
			}

			order(t, c, "lights", `{"zone": 1, "switch": "on", "level": 80, "minutes": 10}`)
			wait(time.Minute)
			v = readLights(t, c)
			expect(t, v, map[string]any{"luminaires_on": 16.0, "light1.on": true, "light1.level": 80.0, "light20.on": false, "zone1.switch_mode": "timed_on", "zone1.level": 80.0})
			if a, kw := v["light1.current"].(float64), v["circuit1.power"].(float64); a < 0.4 || a > 0.45 || kw < 0.4 || kw > 0.7 {
				t.Errorf("light1.current = %v, circuit1.power = %v", a, kw)
			}
			wait(10 * time.Minute)
			expect(t, readLights(t, c), map[string]any{"luminaires_on": 0.0, "zone1.switch_mode": "schedule"})

			order(t, c, "light20.on", "true")
			order(t, c, "light20.level", "30")
			wait(time.Minute)
			expect(t, readLights(t, c), map[string]any{"luminaires_on": 1.0, "light20.level": 30.0})
			order(t, c, "light20.on", "0")
			wait(time.Minute)
			expect(t, readLights(t, c), map[string]any{"luminaires_on": 0.0})

			// The evening of the schedule: on at 17:30, less from 23:00.
			wait(6*time.Hour - 13*time.Minute)
			expect(t, readLights(t, c), map[string]any{"light1.level": 100.0})
			wait(5*time.Hour + 30*time.Minute)
			expect(t, readLights(t, c), map[string]any{"light1.level": 60.0})

			for i, fault := range []string{"lamp", "ballast", "starter", "tilt", "link"} {
				act(t, s, simagent.Action{Do: "fault", Index: i + 1, Text: fault})
			}
			act(t, s, simagent.Action{Do: "trip", Index: 3, On: true})
			act(t, s, simagent.Action{Do: "leakage", Index: 2, Value: 45})
			wait(time.Minute)
			v = readLights(t, c)
			expect(t, v, map[string]any{"error": true, "light1.status": "lamp_failed", "light2.status": "lamp_failed, ballast_failed", "light3.status": "lamp_failed, starter_failed", "light5.status": "no_communication", "light5.level": nil, "light5.voltage": nil, "light4.status": "pole_tilted", "light4.level": 60.0,
				"light6.status": "dark", "circuit3.status": "breaker_tripped", "circuit3.voltage_an": 240.0, "circuit2.status": "ground_fault", "circuit2.leakage": 45.0})
			if f := v["faults"].(string); !strings.Contains(f, "Circuit 3: breaker_tripped\n") || !strings.Contains(f, "Light 5: no_communication") {
				t.Errorf("faults:\n%s", f)
			}
		})
	}
}

func TestSomeLights(t *testing.T) {
	_, c, _ := lights(t, elmssim.Config{})
	v := readLights(t, c, 2, 3)
	expect(t, v, map[string]any{"luminaires": 24.0, "light1.on": nil, "light2.on": false})
	if _, errs := c.ReadLights([]int{2, 99}); len(errs) != 1 || !strings.Contains(errs[0].Error(), "no light 99") {
		t.Errorf("errors: %v", errs)
	}
}

func TestLightingAttributes(t *testing.T) {
	for _, version := range lightVersions {
		_, c, _ := lights(t, elmssim.Config{Version: version})
		if a, err := c.LightingAttributes(); a != nil || err != nil {
			t.Errorf("before the first reading: %v, %v", a, err)
		}
		readLights(t, c)
		a, err := c.LightingAttributes()
		if err != nil {
			t.Fatal(err)
		}
		info := a["lighting"].(ntcip.LightingInfo)
		want := ntcip.LightInfo{Number: 20, Name: "Light 20", Location: "480 Main St", Pole: "P-120", Zones: []int{2}}
		if version == "draft" {
			want.Name, want.Zones = "", nil
		}
		if e := info.Lights[19]; e.Number != 20 || e.Name != want.Name || e.Location != want.Location || e.Pole != want.Pole || !slices.Equal(e.Zones, want.Zones) {
			t.Errorf("%s: light 20 is %+v", version, e)
		}
		if info.Draft != (version == "draft") || len(info.Circuits) != 3 || info.Circuits[0].Pole != "CAB-1" || info.Zones[1].Name != "Crossings" {
			t.Errorf("%s: %+v", version, info)
		}
		if a, err := c.LightingAttributes(); a != nil || err != nil {
			t.Errorf("a second time: %v, %v", a, err)
		}
	}
	_, c, _ := lights(t, elmssim.Config{Luminaires: 400, Circuits: 10})
	readLights(t, c)
	a, err := c.LightingAttributes()
	if b, _ := json.Marshal(a["lighting"]); err != nil || len(b) > 16<<10 {
		t.Errorf("400 lights take %d bytes, %v", len(b), err)
	}
}

func TestLightOrders(t *testing.T) {
	for _, x := range []struct{ stream, value, problem string }{
		{"lights", `{"switch": "on"}`, "name one"},
		{"lights", `{"zone": 1, "light": 2, "switch": "on"}`, "name one"},
		{"lights", `{"zone": 1}`, "say what to do"},
		{"lights", `{"zone": 1, "switch": "dim"}`, "switch must be"},
		{"lights", `{"zone": 1, "level": 101}`, "0 to 100"},
		{"lights", `{"zone": 1, "switch": "on", "minutes": 2000}`, "minutes"},
		{"lights", `{"zone": 1, "switch": "schedule", "hold": true}`, "go with"},
		{"lights", `7`, "something like"},
		{"light1.level", `"high"`, "whole number"},
		{"light1.on", `7`, "true or false"},
		{"light1.status", `"ok"`, "not writable"},
	} {
		if _, err := ntcip.ParseLights(x.stream, json.RawMessage(x.value)); err == nil || !strings.Contains(err.Error(), x.problem) {
			t.Errorf("%s %s: %v", x.stream, x.value, err)
		}
	}
	_, c, _ := lights(t, elmssim.Config{WriteCommunity: "secret"})
	if err := c.SetLights(ntcip.Lights{Zone: 9, Switch: "on"}); err == nil || !strings.Contains(err.Error(), "no zone 9") {
		t.Errorf("a zone that isn't there: %v", err)
	}
	if err := c.SetLights(ntcip.Lights{Zone: 1, Switch: "on"}); err == nil {
		t.Error("switched with the wrong community")
	}
}
