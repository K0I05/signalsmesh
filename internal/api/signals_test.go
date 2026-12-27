package api

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/its-simulators/sim/ascsim"

	"github.com/K0I05/signalsmesh/internal/edge"
)

// signalLog is a log of phase 2 with a cycle of a minute: green for the
// first 20 s, and a vehicle that comes 30 s after it begins.
func signalLog(from time.Time, minutes int) []byte {
	var b strings.Builder
	for i := range minutes {
		t := from.Add(time.Duration(i) * time.Minute)
		for _, e := range [][3]int{{0, 1, 2}, {20, 5, 2}, {20, 8, 2}, {24, 9, 2}, {30, 82, 10}, {31, 81, 10}} {
			fmt.Fprintf(&b, "%s,%d,%d\n", t.Add(time.Duration(e[0])*time.Second).Format("2006-01-02 15:04:05.0"), e[1], e[2])
		}
	}
	return []byte(b.String())
}

func TestSignalPerformance(t *testing.T) {
	e := newEnv(t, "api_signals")
	ws, other := e.workspace("City", "city"), e.workspace("County", "county")
	id, token := e.device(ws, "main-street", nil, "")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer")
	device := e.as("Device " + token)

	hour := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	log := signalLog(hour, 60)
	code, _, body := device.send("POST", "/api/v1/device/signal-events", "text/csv", log)
	if code != 202 || !strings.Contains(string(body), `"added":360`) {
		t.Fatalf("log: %d %s", code, body)
	}
	if code, _, body = device.send("POST", "/api/v1/device/signal-events", "text/csv", log); code != 202 || !strings.Contains(string(body), `"added":0`) {
		t.Errorf("sent again: %d %s", code, body)
	}
	for name, bad := range map[string]string{"nonsense": "hello", "future": "2099-01-01 00:00:00,1,2"} {
		if code, _, _ := device.send("POST", "/api/v1/device/signal-events", "text/csv", []byte(bad)); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	upload := "/api/v1/devices/" + id + "/signal-events?timezone=America/Halifax"
	halifax, _ := time.LoadLocation("America/Halifax")
	if code, _, body = editor.send("POST", upload, "text/csv", signalLog(hour.In(halifax), 60)); code != 202 || !strings.Contains(string(body), `"added":0`) {
		t.Errorf("the same in local time: %d %s", code, body)
	}
	if code, _, _ = viewer.send("POST", upload, "text/csv", log); code != 403 {
		t.Errorf("a viewer uploads: %d", code)
	}

	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"signal_detectors": map[string]any{
		"detectors": []map[string]any{{"detector": 10, "phase": 2, "use": "arrivals", "seconds": 5}}}})
	period := fmt.Sprintf("?from=%s&to=%s&phase=2", hour.Format(time.RFC3339), hour.Add(time.Hour).Format(time.RFC3339))
	path := "/api/v1/devices/" + id + "/signal-performance"
	r := viewer.must(200, "GET", path+period, nil)
	phase := r["phases"].([]any)[0].(map[string]any)
	if phase["greens"] != 60.0 || phase["maxOuts"] != 60.0 || phase["cycles"] != 59.0 || phase["onRed"] != 59.0 || phase["delaySeconds"] != 59.0*25 || len(r["cycles"].([]any)) != 59 {
		t.Errorf("report %v", phase)
	}
	viewer.must(400, "GET", path+"?from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z", nil)
	neighbour.must(404, "GET", path+period, nil)

	// The engine turns the hour into streams that dashboards and alarms use.
	if err := e.eng.RunSignals(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.eng.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if err := e.eng.RunSignals(t.Context()); err != nil {
		t.Fatal(err)
	}
	latest := stringify(viewer.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil))
	for _, want := range []string{`"phase2.at_limit"`, `"phase2.arrivals_on_green"`, `"phase2.arrivals"`, hour.Format(time.RFC3339)} {
		if !strings.Contains(latest, want) {
			t.Errorf("%s is not among the latest values: %s", want, latest)
		}
	}
	list := items(viewer.must(200, "GET", "/api/v1/signals", nil))
	if len(list) != 1 || list[0]["recorded"].(float64) < 3500 || list[0]["phases"].([]any)[0].(map[string]any)["vehicles"] != 59.0 {
		t.Errorf("signals %v", list)
	}

	// A share for a stream doesn't open the log; one for all streams does,
	// from the time it covers.
	share := func(streams []string, from time.Time) {
		g := map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}, "dataFrom": from.Format(time.RFC3339)}
		if streams != nil {
			g["streams"] = streams
		}
		e.root.must(201, "POST", "/api/v1/grants", g)
	}
	share([]string{"plan"}, hour.Add(-time.Hour))
	neighbour.must(403, "GET", path+period, nil)
	if list := items(neighbour.must(200, "GET", "/api/v1/signals", nil)); len(list) != 0 {
		t.Errorf("a share of one stream lists %v", list)
	}
	share(nil, hour.Add(30*time.Minute))
	r = neighbour.must(200, "GET", path+period, nil)
	if n := r["phases"].([]any)[0].(map[string]any)["greens"]; n != 30.0 {
		t.Errorf("a share from half past shows %v greens", n)
	}
	if list := items(neighbour.must(200, "GET", "/api/v1/signals", nil)); len(list) != 1 || len(list[0]["phases"].([]any)) != 0 {
		t.Errorf("a share from half past lists %v", list)
	}

	// Events count toward the quota.
	e.root.must(200, "PUT", "/api/v1/workspaces/"+ws+"/quota", map[string]any{"maxPointsPerDay": 400})
	if code, _, body := device.send("POST", "/api/v1/device/signal-events", "text/csv", signalLog(hour.Add(-3*time.Hour), 60)); code != 429 {
		t.Errorf("over the quota: %d %s", code, body)
	}
}

// TestSignalLogFromEdge has the edge node read a simulated controller and
// send its log here.
func TestSignalLogFromEdge(t *testing.T) {
	e := newEnv(t, "api_signal_edge")
	ws := e.workspace("City", "city")
	id, token := e.device(ws, "main-street", nil, "")
	began := time.Now()
	ahead := func() time.Time { return began.Add(5 * time.Minute).Add(time.Since(began) * 30) } // in a hurry
	sim, err := ascsim.New(ascsim.Config{Seed: 5, Traffic: 300, Now: ahead})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go sim.Serve(t.Context(), conn)
	cfg, err := edge.ParseConfig([]byte(fmt.Sprintf(`
server: %s
dataDir: %s
forwardEvery: 500ms
ntcip:
  - {name: main-street, kind: signal, address: "%s", token: %s, events: true, eventsEvery: 100ms}
`, e.srv.URL, t.TempDir(), conn.LocalAddr(), token)))
	if err != nil {
		t.Fatal(err)
	}
	a, err := edge.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	go a.Run(t.Context())
	viewer := e.member(ws, "viewer")
	var r map[string]any
	for range 40 {
		time.Sleep(500 * time.Millisecond)
		if r = viewer.must(200, "GET", "/api/v1/devices/"+id+"/signal-performance", nil); len(r["greens"].([]any)) > 3 {
			break
		}
	}
	if len(r["greens"].([]any)) <= 3 {
		t.Fatalf("the log did not come: %v", r)
	}
	for _, s := range a.Status().Buffers {
		if s.Dropped > 0 || s.LastError != "" {
			t.Errorf("%s: %d dropped, %s", s.Name, s.Dropped, s.LastError)
		}
	}
	for _, bad := range []string{"kind: sign, events: true", "kind: signal, events: true, eventsEvery: 5s"} {
		if _, err := edge.ParseConfig([]byte("server: http://localhost\nntcip:\n  - {name: x, address: h, token: t, " + bad + "}")); err == nil {
			t.Errorf("config passes: %s", bad)
		}
	}
}
