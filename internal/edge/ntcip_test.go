package edge

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ascsim"
	"github.com/K0I05/signalsmesh/internal/dmssim"
	"github.com/K0I05/signalsmesh/internal/esssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/ssmsim"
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

func TestSignFiles(t *testing.T) {
	s, err := dmssim.New(dmssim.Config{Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: sign, kind: sign, address: "%[1]s", token: a, writable: true}
  - {name: locked, kind: sign, address: "%[1]s", token: d}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	// A GIF of one white pixel.
	dot := json.RawMessage(`{"number": 4, "name": "dot", "image": "R0lGODdhAQABAIAAAP///////ywAAAAAAQABAAACAkQBADs="}`)
	if err := src[1].Write("graphic", dot); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a sign that is not writable: %v", err)
	}
	if v, _ := src[0].Read(); v["graphics"] != "" {
		t.Errorf("the sign starts with %v", v["graphics"])
	}
	if err := src[0].Write("graphic", dot); err != nil {
		t.Fatal(err)
	}
	if v, _ := src[0].Read(); v["graphics"] != "4 dot (1 x 1)" {
		t.Errorf("the sign has %v", v["graphics"])
	}
	if err := src[0].Write("font", json.RawMessage(`{"number": 4, "bdf": "no"}`)); err == nil || !strings.Contains(err.Error(), "BDF") {
		t.Errorf("a font that is none: %v", err)
	}
	if _, err := OpenSign(cfg, "other"); err == nil {
		t.Error("opened a sign that is not there")
	}
}

// What a sign can show goes to the server once, and again after a change
// or when the server did not take it.
func TestSignAttributes(t *testing.T) {
	s, err := dmssim.New(dmssim.Config{Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	var got []string
	down := true
	command := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/device/attributes" && down:
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.URL.Path == "/api/v1/device/attributes":
			var m map[string]json.RawMessage
			json.NewDecoder(r.Body).Decode(&m)
			for k, v := range m {
				if got = append(got, k); k == "sign" && !strings.Contains(string(v), `"writable":true`) {
					t.Errorf("sign is %s", v)
				}
			}
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/device/commands":
			fmt.Fprintf(w, `{"items": [%s]}`, command)
		}
	}))
	defer srv.Close()
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: %s
dataDir: %s
ntcip:
  - {name: sign, kind: sign, address: "%s", token: a, writable: true}
`, srv.URL, t.TempDir(), conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	expect := func(want string) {
		t.Helper()
		a.ForwardAttributes(t.Context())
		if s := strings.Join(got, " "); s != want {
			t.Errorf("sent %q, want %q", s, want)
		}
		got = nil
	}
	a.PollAll()
	expect("")
	down = false
	expect("sign.font.1 sign.font.2 sign.font.3 sign")
	a.PollAll()
	expect("")
	// A write is followed by a reading at once.
	command = `{"id": "x", "name": "write", "params": {"stream": "graphic", "value": {"number": 4, "image": "R0lGODdhAQABAIAAAP///////ywAAAAAAQABAAACAkQBADs="}}}`
	a.Commands(t.Context())
	expect("sign.graphic.4 sign")
}

func TestWeatherStation(t *testing.T) {
	s, err := esssim.New(esssim.Config{Version: 3})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: station, kind: weather, address: "%[1]s", token: a, writable: true}
  - {name: locked, kind: weather, address: "%[1]s", token: d}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	attrs, err := src[0].(Describer).Describe()
	if b, _ := json.Marshal(attrs["station"]); err != nil || !strings.Contains(string(b), `"sprayer":true,"writable":true`) || attrs["latitude"] == nil {
		t.Errorf("described as %s, %v", b, err)
	}
	if err := src[1].Write("spray", json.RawMessage(`true`)); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a station that is not writable: %v", err)
	}
	for _, w := range [][2]string{{"spray", `false`}, {"sprayer_mode", `3`}, {"sprayer_mode", `"full"`}, {"temperature", `3`}} {
		if err := src[0].Write(w[0], json.RawMessage(w[1])); err == nil {
			t.Errorf("wrote %v", w)
		}
	}
	if err := src[0].Write("spray", json.RawMessage(`true`)); err != nil || !s.State().Spraying {
		t.Errorf("not spraying: %v", err)
	}
	if err := src[0].Write("sprayer_mode", json.RawMessage(`"automatic"`)); err != nil || s.State().Mode != "automatic" {
		t.Errorf("mode %s: %v", s.State().Mode, err)
	}
}

func TestNTCIPConfigErrors(t *testing.T) {
	for name, dev := range map[string]string{
		"kind":     `{name: a, address: h, token: t, kind: radar}`,
		"token":    `{name: a, address: h, kind: sign}`,
		"version":  `{name: a, address: h, token: t, kind: sign, version: "4"}`,
		"v3 user":  `{name: a, address: h, token: t, kind: sign, version: "3"}`,
		"env":      `{name: a, address: h, token: t, kind: sign, community: "${SM_TEST_NOT_SET}"}`,
		"writable": `{name: a, address: h, token: t, kind: detector, writable: true}`,
		"slot of":  `{name: a, address: h, token: t, kind: weather, slot: 2}`,
		"zones":    `{name: a, address: h, token: t, kind: sign, zones: [1]}`,
		"zone 0":   `{name: a, address: h, token: t, kind: detector, zones: [0]}`,
		"slot":     `{name: a, address: h, token: t, kind: sign, slot: -1}`,
	} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip: [" + dev + "]")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSignalSource(t *testing.T) {
	s, err := ascsim.New(ascsim.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: locked, kind: signal, address: "%[1]s", token: a}
  - {name: signal, kind: signal, address: "%[1]s", token: b, writable: true}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	if src[1].Every() != time.Second {
		t.Errorf("read every %s", src[1].Every())
	}
	if v, errs := src[1].Read(); len(errs) > 0 || v["phases_green"] == nil || v["plan"] == nil {
		t.Errorf("read %v %v", v, errs)
	}
	about, err := src[1].(Describer).Describe()
	if b, _ := json.Marshal(about["signal"]); err != nil || !strings.Contains(string(b), `"rings":[[1,2,3,4],[5,6,7,8]]`) || !strings.Contains(string(b), `"writable":true`) {
		t.Errorf("described as %s %v", b, err)
	}
	for _, w := range []struct {
		source        int
		stream, value string
		words         string
	}{{0, "pattern", `2`, "read-only"}, {0, "priority", `{"strategy": 1, "arrive": 20}`, "read-only"}, {1, "phases_green", `"2"`, "not writable"},
		{1, "pattern", `"flash"`, "allowFlash"}, {1, "pattern", `"now"`, "a pattern is"}} {
		if err := src[w.source].Write(w.stream, json.RawMessage(w.value)); err == nil || !strings.Contains(err.Error(), w.words) {
			t.Errorf("%s %s: %v", w.stream, w.value, err)
		}
	}
	if s.State().Control == "systemControl" {
		t.Errorf("a refused write counts: %+v", s.State())
	}
	if err := src[1].Write("pattern", json.RawMessage(`{"pattern": 2, "minutes": 5}`)); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		if time.Sleep(100 * time.Millisecond); s.State().Control == "systemControl" {
			break
		}
	}
	if st := s.State(); st.Wanted != 2 || st.Control != "systemControl" {
		t.Errorf("runs %d by %s", st.Wanted, st.Control)
	}
	for _, bad := range []string{`{name: x, kind: signal, address: h, token: t, slot: 3}`, `{name: x, kind: signal, address: h, token: t, allowFlash: true}`,
		`{name: x, kind: detector, address: h, token: t, writable: true}`} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip:\n  - " + bad)); err == nil {
			t.Errorf("config passes: %s", bad)
		}
	}
}

func TestMasterSource(t *testing.T) {
	m, err := ssmsim.New(ssmsim.Config{Controllers: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go m.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: locked, kind: signal-master, address: "%[1]s", token: a}
  - {name: master, kind: signal-master, address: "%[1]s", token: b, writable: true}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	if v, errs := src[1].Read(); len(errs) > 0 || v["section1.mode"] == nil {
		t.Errorf("read %v %v", v, errs)
	}
	about, err := src[1].(Describer).Describe()
	if b, _ := json.Marshal(about["signalMaster"]); err != nil || !strings.Contains(string(b), `"name":"Main Street"`) || !strings.Contains(string(b), `"writable":true`) {
		t.Errorf("described as %s %v", b, err)
	}
	for _, w := range []struct {
		source        int
		stream, value string
		words         string
	}{{0, "pattern", `{"section": 1, "pattern": 2}`, "read-only"}, {1, "priority", `{"strategy": 1, "arrive": 20}`, "not writable"},
		{1, "pattern", `{"section": 1, "pattern": "flash"}`, "allowFlash"}, {1, "pattern", `2`, "field master"}} {
		if err := src[w.source].Write(w.stream, json.RawMessage(w.value)); err == nil || !strings.Contains(err.Error(), w.words) {
			t.Errorf("%s %s: %v", w.stream, w.value, err)
		}
	}
	if s := m.State(); s.Backup != -1 {
		t.Errorf("a refused write reached the master: %+v", s)
	}
	if err := src[1].Write("pattern", json.RawMessage(`{"section": 1, "pattern": 2, "minutes": 5}`)); err != nil || m.State().Backup < 0 {
		t.Errorf("write: %v, %+v", err, m.State())
	}
}
