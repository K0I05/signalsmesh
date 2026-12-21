package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/bacnet"
	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

// TestEdgeNode runs smedge's agent against a simulated Modbus unit and this
// API: readings are buffered while the link is down, survive a restart, are
// forwarded in order with their original times, and a modbus_write command
// from the server sets a register.
func TestEdgeNode(t *testing.T) {
	e := newEnv(t, "api_edge")
	ws := e.workspace("Plant", "plant")
	id, tok := e.device(ws, "boiler", nil, "")
	localID, localTok := e.device(ws, "sensor", nil, "")
	vavID, vavTok := e.device(ws, "vav", nil, "")

	vav := bacnet.NewServer(77)
	zone := bacnet.ObjectID{Type: bacnet.AnalogInput, Instance: 1}
	fan := bacnet.ObjectID{Type: bacnet.BinaryOutput, Instance: 1}
	vav.Set(zone, "Zone temp", 22.5)
	vav.Set(fan, "Fan", false)
	if err := vav.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer vav.Close()

	var plc modbus.Server
	if err := plc.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer plc.Close()
	plc.Update(func(s *modbus.Server) {
		s.Input[0], s.Input[1] = 0x41A4, 0 // 20.5
		s.Holding[100] = 200               // setpoint 20.0 at scale 0.1
	})

	// The edge talks to the server through a link we can cut.
	var online atomic.Bool
	target, _ := url.Parse(e.srv.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			http.Error(w, "link down", http.StatusBadGateway)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer link.Close()

	cfg, err := edge.ParseConfig([]byte(fmt.Sprintf(`
server: %s
dataDir: %s
modbus:
  - name: boiler
    address: %s
    token: %s
    points:
      - {stream: temperature, table: input, address: 0, type: float32}
      - {stream: setpoint, table: holding, address: 100, scale: 0.1, writable: true}
      - {stream: pump, table: coil, address: 3, writable: true}
bacnet:
  - name: vav
    address: %s
    token: %s
    points:
      - {stream: zone_temp, object: ai:1}
      - {stream: fan, object: bo:1, writable: true}
`, link.URL, t.TempDir(), plc.Addr(), tok, vav.Addr(), vavTok)))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	clock := start
	newAgent := func() *edge.Agent {
		a, err := edge.New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.SetClock(func() time.Time { return clock })
		return a
	}
	ctx := context.Background()

	a := newAgent()
	for i := 0; i < 3; i++ {
		clock = start.Add(time.Duration(i) * time.Minute)
		plc.Update(func(s *modbus.Server) { s.Input[0], s.Input[1] = 0x41A4+uint16(i), 0 })
		a.PollAll()
	}
	// A local device posts through the edge's own ingest endpoint.
	h := httptest.NewServer(a.Handler())
	req, _ := http.NewRequest("POST", h.URL+"/api/v1/ingest", strings.NewReader(`[{"ts": "`+start.Format(time.RFC3339)+`", "values": {"rh": 40}}, {"rh": 41}]`))
	req.Header.Set("Authorization", "Device "+localTok)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 202 {
		t.Fatalf("local ingest: %v %v", res.Status, err)
	}
	h.Close()

	a.Forward(ctx) // link down: nothing is lost
	st := a.Status()
	if st.Buffers[0].LastError == "" || st.Buffers[0].BacklogBytes == 0 {
		t.Fatalf("expected a backlog and an error: %+v", st)
	}
	a.Close()

	// Restart the edge, bring the link back, and forward.
	a = newAgent()
	defer a.Close()
	online.Store(true)
	a.Forward(ctx)
	from := start.Add(-time.Minute).Format(time.RFC3339)
	pts := e.root.must(200, "GET", "/api/v1/devices/"+id+"/streams/temperature?from="+from, nil)["points"].([]any)
	if len(pts) != 3 {
		t.Fatalf("want 3 buffered temperatures, got %v", pts)
	}
	first := pts[0].(map[string]any)
	if ts, _ := time.Parse(time.RFC3339Nano, first["ts"].(string)); !ts.Equal(start) {
		t.Errorf("original time lost: %v want %v", first["ts"], start)
	}
	if sp := e.root.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil)["streams"].(map[string]any); fmt.Sprint(sp["setpoint"].(map[string]any)["value"]) != "20" {
		t.Errorf("setpoint scaled wrong: %v", sp["setpoint"])
	}
	if n := len(e.root.must(200, "GET", "/api/v1/devices/"+vavID+"/streams/zone_temp?from="+from, nil)["points"].([]any)); n != 3 {
		t.Errorf("bacnet device: %d zone_temp points, want 3", n)
	}
	if n := len(e.root.must(200, "GET", "/api/v1/devices/"+localID+"/streams/rh?from="+from, nil)["points"].([]any)); n != 2 {
		t.Errorf("local device: %d points", n)
	}
	for _, b := range a.Status().Buffers {
		if b.BacklogBytes != 0 {
			t.Errorf("backlog left: %+v", b)
		}
	}

	// Commands from the server write to the PLC.
	ok := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "modbus_write", "params": map[string]any{"stream": "setpoint", "value": 21.5}})
	coil := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "modbus_write", "params": map[string]any{"stream": "pump", "value": true}})
	bad := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "modbus_write", "params": map[string]any{"stream": "temperature", "value": 1}})
	fanCmd := e.root.must(201, "POST", "/api/v1/devices/"+vavID+"/commands", map[string]any{"name": "write", "params": map[string]any{"stream": "fan", "value": true}})
	a.Commands(ctx)
	if vav.Get(fan) != true {
		t.Errorf("bacnet fan = %v after a write command", vav.Get(fan))
	}
	if c := e.root.must(200, "GET", "/api/v1/devices/"+vavID+"/commands", nil); items(c)[0]["id"] != fanCmd["id"] || items(c)[0]["status"] != "succeeded" {
		t.Errorf("bacnet command: %v", items(c)[0])
	}
	plc.Update(func(s *modbus.Server) {
		if s.Holding[100] != 215 || !s.Coils[3] {
			t.Errorf("writes: holding=%d coil=%v", s.Holding[100], s.Coils[3])
		}
	})
	status := map[string]string{}
	for _, c := range items(e.root.must(200, "GET", "/api/v1/devices/"+id+"/commands", nil)) {
		status[c["id"].(string)] = c["status"].(string)
	}
	if status[ok["id"].(string)] != "succeeded" || status[coil["id"].(string)] != "succeeded" || status[bad["id"].(string)] != "failed" {
		t.Errorf("command results: %v", status)
	}
}
