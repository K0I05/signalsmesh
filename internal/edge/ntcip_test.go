package edge

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

func TestNTCIPSources(t *testing.T) {
	var dev ntcip.Server
	dev.WriteCommunity = "operator"
	dev.AddSign(10)
	dev.AddZone(1, 30*time.Second)
	dev.Sample(1, 9, 8.5, 97)
	dev.SetWeather(ntcip.Station{WindSpeed: 3, WindDirection: 180, Temperature: 4.5, Humidity: 70, Pressure: 1012})
	if err := dev.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	t.Setenv("SM_TEST_COMMUNITY", "operator")
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: sign, kind: sign, address: "%[1]s", token: a, writable: true, writeCommunity: "${SM_TEST_COMMUNITY}"}
  - {name: loops, kind: detector, address: "%[1]s", token: b, zones: [1]}
  - {name: station, kind: weather, address: "%[1]s", token: c, version: 2c}
  - {name: locked, kind: sign, address: "%[1]s", token: d}
`, dev.Addr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	if len(src) != 4 {
		t.Fatalf("%d sources", len(src))
	}
	want := []map[string]any{{"message": ""}, {"zone1.volume": 9.0, "zone1.flow": 1080.0, "zone1.speed": 97.0},
		{"wind_speed": 3.0, "temperature": 4.5}, {"control_mode": "central"}}
	for i, s := range src {
		defer s.Close()
		values, errs := s.Read()
		if len(errs) > 0 {
			t.Errorf("%s: %v", s.Name(), errs)
		}
		for k, v := range want[i] {
			if values[k] != v {
				t.Errorf("%s: %s = %v, want %v", s.Name(), k, values[k], v)
			}
		}
	}
	msg := json.RawMessage(`{"text": "QUEUE AHEAD\nSLOW DOWN", "minutes": 20}`)
	if err := src[3].Write("message", msg); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a sign that is not writable: %v", err)
	}
	if err := src[1].Write("zone1.volume", json.RawMessage(`1`)); err == nil {
		t.Error("a detector took a write")
	}
	if err := src[0].Write("message", msg); err != nil {
		t.Fatal(err)
	}
	if multi, _ := dev.Showing(); multi != "QUEUE AHEAD[nl]SLOW DOWN" {
		t.Errorf("showing %q", multi)
	}
	if err := src[0].Write("message", json.RawMessage(`null`)); err != nil {
		t.Fatal(err)
	}
	if multi, _ := dev.Showing(); multi != "" {
		t.Errorf("not blank: %q", multi)
	}
}

func TestNTCIPConfigErrors(t *testing.T) {
	for name, dev := range map[string]string{
		"kind":     `{name: a, address: h, token: t, kind: radar}`,
		"token":    `{name: a, address: h, kind: sign}`,
		"version":  `{name: a, address: h, token: t, kind: sign, version: "4"}`,
		"v3 user":  `{name: a, address: h, token: t, kind: sign, version: "3"}`,
		"env":      `{name: a, address: h, token: t, kind: sign, community: "${SM_TEST_NOT_SET}"}`,
		"writable": `{name: a, address: h, token: t, kind: weather, writable: true}`,
		"zones":    `{name: a, address: h, token: t, kind: sign, zones: [1]}`,
		"zone 0":   `{name: a, address: h, token: t, kind: detector, zones: [0]}`,
		"slot":     `{name: a, address: h, token: t, kind: sign, slot: -1}`,
	} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip: [" + dev + "]")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
