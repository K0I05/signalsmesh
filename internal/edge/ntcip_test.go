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

	"github.com/K0I05/signalsmesh/internal/dmssim"
	"github.com/K0I05/signalsmesh/internal/elmssim"
	"github.com/K0I05/signalsmesh/internal/esssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/rsusim"
	"github.com/K0I05/signalsmesh/internal/simagent"
	"github.com/K0I05/signalsmesh/internal/trafficsim"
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

func TestCounterBacklog(t *testing.T) {
	s, err := trafficsim.NewStation(trafficsim.Config{Lanes: 2, Seed: 3, FTPUser: "count", FTPPass: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.ServeFTP(t.Context(), l)
	t.Setenv("SM_TEST_FTP", "secret")
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
dataDir: %q
ntcip:
  - {name: counter, kind: counter, address: "%s", token: a, ftpUsername: count, ftpPassword: "${SM_TEST_FTP}", ftpPort: %d}
`, t.TempDir(), conn.LocalAddr(), l.Addr().(*net.TCPAddr).Port)))
	if err != nil {
		t.Fatal(err)
	}
	// Each go takes a new agent, as after a restart.
	poll := func() (int, string) {
		a, err := New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		a.PollAll()
		n := 0
		for {
			lines, mark, err := a.queues["a"].q.Peek(100)
			if err != nil {
				t.Fatal(err)
			}
			if len(lines) == 0 {
				return n, a.polls["counter"].lastErr
			}
			for _, l := range lines {
				if strings.Contains(string(l), ".volume") {
					n++
				}
			}
			a.queues["a"].q.Ack(mark)
		}
	}
	s.Do(trafficsim.Action{Do: "ftp"})
	if n, msg := poll(); n != 0 || msg == "" {
		t.Errorf("without FTP: %d counts, error %q", n, msg)
	}
	s.Do(trafficsim.Action{Do: "ftp", On: true})
	// Two studies, each quarter of an hour, for a day.
	if n, msg := poll(); n < 2*94 || n > 2*97 || msg != "" {
		t.Errorf("the first time: %d counts, error %q", n, msg)
	}
	if n, msg := poll(); n > 2 || msg != "" { // 2 if a quarter of an hour ended meanwhile
		t.Errorf("the second time: %d counts, error %q", n, msg)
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
		"ramp":     `{name: a, address: h, token: t, kind: ramp, slot: 1}`,
		"counter":  `{name: a, address: h, token: t, kind: counter, writable: true}`,
		"ftp":      `{name: a, address: h, token: t, kind: detector, ftpPort: 21}`,
		"ftp port": `{name: a, address: h, token: t, kind: counter, ftpPort: 70000}`,
	} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip: [" + dev + "]")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLightingAndRoadsideSources(t *testing.T) {
	serve := func(d simagent.Device, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go d.Agent().Serve(t.Context(), conn)
		return conn.LocalAddr().String()
	}
	lights, rsu := serve(elmssim.New(elmssim.Config{})), serve(rsusim.New(rsusim.Config{}))
	t.Setenv("SM_TEST_RSU", "simulated-rsu")
	const user = `version: "3", username: rsu, authProtocol: SHA256, authPassword: "${SM_TEST_RSU}", privProtocol: AES256, privPassword: "${SM_TEST_RSU}"`
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: lights, kind: lighting, address: "%[1]s", token: a, writable: true, luminaires: [3]}
  - {name: lights-read, kind: lighting, address: "%[1]s", token: b}
  - {name: rsu, kind: rsu, address: "%[2]s", token: c, writable: true, %[3]s}
  - {name: rsu-read, kind: rsu, address: "%[2]s", token: d, %[3]s}
`, lights, rsu, user)))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	if src[0].Every() != time.Minute || src[2].Every() != 30*time.Second {
		t.Errorf("read every %v and %v", src[0].Every(), src[2].Every())
	}
	for i, x := range []struct {
		stream, attribute, order, value string
	}{{"light3.status", "lighting", "lights", `{"zone": 1, "level": 50}`}, {"light1.status", "lighting", "zone1.level", "50"},
		{"mode", "rsu", "radio1.enabled", "false"}, {"mode", "rsu", "reboot", "true"}} {
		s := src[i]
		defer s.Close()
		if v, errs := s.Read(); len(errs) > 0 || v[x.stream] == nil || i == 0 && v["light1.status"] != nil {
			t.Errorf("%s: %v, %v", s.Name(), v, errs)
		}
		a, err := s.(Describer).Describe()
		b, _ := json.Marshal(a[x.attribute])
		if writable := i%2 == 0; err != nil || !strings.Contains(string(b), fmt.Sprintf(`"writable":%v`, writable)) {
			t.Errorf("%s describes itself as %s, %v", s.Name(), b, err)
		}
		switch err := s.Write(x.order, json.RawMessage(x.value)); {
		case i%2 == 0 && err != nil:
			t.Errorf("%s: %v", s.Name(), err)
		case i%2 == 1 && (err == nil || !strings.Contains(err.Error(), "read-only")):
			t.Errorf("%s, which is not writable: %v", s.Name(), err)
		}
	}
	for _, dev := range []string{"kind: rsu, luminaires: [1]", "kind: lighting, zones: [1]", "kind: lighting, slot: 3", "kind: detector, writable: true", "kind: lighting, luminaires: [0]"} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip: [{name: x, address: h, token: t, " + dev + "}]")); err == nil {
			t.Errorf("accepted %s", dev)
		}
	}
}
