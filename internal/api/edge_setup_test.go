package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }

// eventually waits for something the edge node does on its own.
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("waited in vain: %s", what)
}

func TestEdgeSetupRules(t *testing.T) {
	e := newEnvWith(t, "api_edge_rules", Options{Sealer: testSealer(t)})
	ws, other := e.workspace("Plant", "plant"), e.workspace("Harbour Foods", "harbour")
	made := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "Pump house"})
	node, token := made["node"].(map[string]any)["id"].(string), made["token"].(string)
	base := "/api/v1/edge-nodes/" + node
	spec := map[string]any{"url": "http://10.0.0.9/a.jpg", "username": "viewer", "password": "sesame"}
	add := func(code int, more map[string]any) map[string]any {
		t.Helper()
		body := map[string]any{"section": "cameras", "spec": spec}
		for k, v := range more {
			body[k] = v
		}
		return e.root.must(code, "POST", base+"/devices", body)
	}
	sync := func(tok string, code int) map[string]any {
		t.Helper()
		return e.as("Device "+tok).must(code, "POST", "/api/v1/device/edge", map[string]any{"revision": ""})
	}

	// Who may.
	for _, role := range []string{"viewer", "editor"} {
		m := e.member(ws, role)
		m.must(403, "GET", "/api/v1/workspaces/"+ws+"/edge-nodes", nil)
		m.must(403, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "x"})
		m.must(403, "GET", base, nil)
		m.must(403, "POST", base+"/devices", map[string]any{"section": "cameras", "spec": spec, "name": "x"})
		m.must(403, "POST", base+"/jobs", map[string]any{"kind": "find-onvif"})
	}
	stranger := e.member(other, "admin")
	stranger.must(404, "GET", base, nil)
	stranger.must(404, "POST", base+"/jobs", map[string]any{"kind": "find-onvif"})

	// Passwords are kept from everybody but the edge node.
	cam := add(201, map[string]any{"name": "Gate"})
	id := cam["id"].(string)
	if s := jsonText(cam) + jsonText(e.root.must(200, "GET", base, nil)) + jsonText(e.root.must(200, "GET", "/api/v1/devices/"+id+"/edge", nil)); strings.Contains(s, "sesame") || !strings.Contains(s, secretMask) {
		t.Fatalf("the password shows: %s", s)
	}
	x, err := e.db.GetEdgeDevice(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if stored := string(x.Spec) + x.Sealed; strings.Contains(stored, "sesame") {
		t.Fatalf("the password is stored as it is: %s", stored)
	}
	if got := jsonText(sync(token, 200)["setup"]); !strings.Contains(got, "sesame") {
		t.Fatalf("the edge node gets %s", got)
	}

	// The mask keeps it, but only for the same address.
	put := func(code int, spec map[string]any) map[string]any {
		t.Helper()
		return e.root.must(code, "PUT", base+"/devices/"+id, map[string]any{"section": "cameras", "spec": spec})
	}
	put(200, map[string]any{"url": "http://10.0.0.9/b.jpg", "username": "viewer", "password": secretMask})
	if got := jsonText(sync(token, 200)["setup"]); !strings.Contains(got, "sesame") || !strings.Contains(got, "b.jpg") {
		t.Fatalf("after a change: %s", got)
	}
	put(400, map[string]any{"url": "http://evil.example/b.jpg", "username": "viewer", "password": secretMask})
	e.root.must(400, "POST", base+"/jobs", map[string]any{"kind": "test", "section": "cameras", "deviceId": id,
		"spec": map[string]any{"url": "http://evil.example/b.jpg", "password": secretMask}})
	add(400, map[string]any{"name": "Copy", "spec": map[string]any{"url": "http://10.0.0.9/a.jpg", "password": secretMask}})
	put(400, map[string]any{"url": "http://10.0.0.9/b.jpg", "token": "smd_x"})

	// Pausing leaves the settings alone.
	e.root.must(200, "PUT", base+"/devices/"+id, map[string]any{"enabled": false})
	if got := jsonText(sync(token, 200)["setup"]); strings.Contains(got, id) {
		t.Fatalf("paused: %s", got)
	}
	e.root.must(200, "PUT", base+"/devices/"+id, map[string]any{"enabled": true})
	if got := jsonText(sync(token, 200)["setup"]); !strings.Contains(got, "sesame") {
		t.Fatalf("resumed: %s", got)
	}

	// Which devices.
	add(409, map[string]any{"name": "Gate"})
	add(400, map[string]any{"name": ""})
	add(400, map[string]any{"name": "Far", "workspaceId": other})
	add(409, map[string]any{"deviceId": id})
	add(409, map[string]any{"deviceId": node})
	foreign, _ := e.device(other, "foreign", nil, "")
	add(400, map[string]any{"deviceId": foreign})
	mine, _ := e.device(ws, "mine", nil, "")
	add(201, map[string]any{"deviceId": mine, "enabled": false})
	if got := jsonText(sync(token, 200)["setup"]); strings.Contains(got, mine) {
		t.Fatalf("a paused device is sent: %s", got)
	}

	// Sign-in for others: only what this edge node reads.
	ingest := func(tok string, code int) {
		t.Helper()
		e.as("Device "+tok).must(code, "POST", "/api/v1/ingest", map[string]any{"a": 1})
	}
	ingest(token+"~"+id, 202)
	ingest(token+"~"+foreign, 401)
	ingest(token+"~", 401)
	ingest(token+"~nonsense", 401)
	ingest("smd_wrong~"+id, 401)
	_, plain := e.device(ws, "plain", nil, "")
	sync(plain, 404)
	ingest(plain+"~"+id, 401)

	// Results are of the edge node that was asked.
	job := e.root.must(201, "POST", base+"/jobs", map[string]any{"kind": "test", "section": "cameras", "deviceId": id,
		"spec": map[string]any{"url": "http://10.0.0.9/c.jpg", "password": secretMask}})["id"].(string)
	if got := jsonText(sync(token, 200)["jobs"]); !strings.Contains(got, "sesame") {
		t.Fatalf("the job: %s", got)
	}
	e.as("Device "+plain).must(204, "POST", "/api/v1/device/edge/jobs/"+job, map[string]any{"error": "faked"})
	if got := jsonText(e.root.must(200, "GET", base+"/jobs/"+job, nil)); strings.Contains(got, "faked") || strings.Contains(got, "sesame") {
		t.Fatalf("the job shows %s", got)
	}
	e.as("Device "+token).must(204, "POST", "/api/v1/device/edge/jobs/"+job, map[string]any{"lines": []string{"a\x00b"}})
	if got := jsonText(e.root.must(200, "GET", base+"/jobs/"+job, nil)); !strings.Contains(got, `"ab"`) {
		t.Fatalf("the job shows %s", got)
	}

	// An edge node can't leave its devices behind; a device can leave.
	e.root.must(409, "POST", "/api/v1/devices/"+node+"/move", map[string]any{"workspaceId": other})
	e.root.must(204, "DELETE", base+"/devices/"+mine, nil)
	e.root.must(200, "GET", "/api/v1/devices/"+mine, nil)
	e.root.must(404, "DELETE", base+"/devices/"+mine, nil)
}

// TestEdgeSetupRuns has a real edge node read, write and test what is set up
// in the app.
func TestEdgeSetupRuns(t *testing.T) {
	e := newEnv(t, "api_edge_runs")
	ws := e.workspace("Plant", "plant")
	made := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "Pump house"})
	node, token := made["node"].(map[string]any)["id"].(string), made["token"].(string)
	base := "/api/v1/edge-nodes/" + node
	var plc modbus.Server
	if err := plc.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer plc.Close()
	plc.Update(func(s *modbus.Server) { s.Holding[1], s.Holding[2] = 7, 5 })
	register := func() (v uint16) { plc.Update(func(s *modbus.Server) { v = s.Holding[2] }); return }

	dir := t.TempDir()
	run := func(allow string) (stop func()) {
		cfg, err := edge.ParseConfig([]byte("server: " + e.srv.URL + "\ntoken: " + token + "\ndataDir: " + dir +
			"\ncommandsEvery: 1s\nforwardEvery: 1s\napp: {allowWrites: " + allow + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- edge.Run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
		return func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	stop := run("false")
	report := func() string { return jsonText(e.root.must(200, "GET", base, nil)["node"]) }
	eventually(t, "a report", func() bool { return strings.Contains(report(), `"allowWrites":false`) })

	spec := map[string]any{"address": plc.Addr(), "every": "1s", "points": []any{
		map[string]any{"stream": "level", "table": "holding", "address": 1},
		map[string]any{"stream": "setpoint", "table": "holding", "address": 2, "writable": true}}}
	test := func(spec any) string {
		t.Helper()
		job := e.root.must(201, "POST", base+"/jobs", map[string]any{"kind": "test", "section": "modbus", "spec": spec})["id"].(string)
		var out string
		eventually(t, "the test", func() bool {
			j := e.root.must(200, "GET", base+"/jobs/"+job, nil)["job"].(map[string]any)
			out = jsonText(j["result"])
			return j["result"] != nil
		})
		return out
	}
	if got := test(spec); !strings.Contains(got, `"level":7`) {
		t.Fatalf("the test read %s", got)
	}
	if got := test(map[string]any{"address": "127.0.0.1:1", "points": spec["points"]}); !strings.Contains(got, `"error"`) && !strings.Contains(got, `"errors"`) {
		t.Fatalf("a test without a device: %s", got)
	}

	id := e.root.must(201, "POST", base+"/devices", map[string]any{"name": "Tank 1", "section": "modbus", "spec": spec})["id"].(string)
	latest := func(stream string) any {
		return e.root.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil)["streams"].(map[string]any)[stream]
	}
	eventually(t, "readings", func() bool { return latest("level") != nil })
	command := func() {
		t.Helper()
		e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "modbus_write", "params": map[string]any{"stream": "setpoint", "value": 9}})
	}
	command()
	time.Sleep(3 * time.Second)
	if register() != 5 {
		t.Fatal("written although the edge computer does not allow it")
	}
	stop()

	stop = run("true")
	defer func() { stop() }()
	eventually(t, "leave to write", func() bool { return strings.Contains(report(), `"allowWrites":true`) })
	command()
	eventually(t, "the register", func() bool { return register() == 9 })

	// A change arrives without a restart.
	spec["points"].([]any)[0].(map[string]any)["stream"] = "depth"
	e.root.must(200, "PUT", base+"/devices/"+id, map[string]any{"section": "modbus", "spec": spec})
	eventually(t, "the new stream", func() bool { return latest("depth") != nil })
	e.root.must(204, "DELETE", base+"/devices/"+id, nil)
	eventually(t, "no devices", func() bool { return !strings.Contains(report(), id) })
}

// TestEdgeFile has the app show what a configuration file has, take a device
// of it over, and give it back.
func TestEdgeFile(t *testing.T) {
	e := newEnvWith(t, "api_edge_file", Options{Sealer: testSealer(t)})
	ws, other := e.workspace("Plant", "plant"), e.workspace("Harbour Foods", "harbour")
	made := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "Pump house"})
	node, token := made["node"].(map[string]any)["id"].(string), made["token"].(string)
	base := "/api/v1/edge-nodes/" + node
	tank, tankTok := e.device(other, "tank", nil, "") // not in the workspace of the edge node
	gate, gateTok := e.device(ws, "gate", nil, "")
	plain, _ := e.device(ws, "plain", nil, "")
	var plc modbus.Server
	if err := plc.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer plc.Close()
	plc.Update(func(s *modbus.Server) { s.Holding[1] = 7 })
	cfg, err := edge.ParseConfig([]byte(`{server: "` + e.srv.URL + `", token: ` + token + `, dataDir: "` + t.TempDir() + `", commandsEvery: 1s, forwardEvery: 1s, app: {},
modbus: [{name: old-tank, address: "` + plc.Addr() + `", token: ` + tankTok + `, every: 1s, points: [{stream: level, table: holding, address: 1}]}],
cameras: [{name: gate, url: "http://127.0.0.1:1/x.jpg", username: u, password: sesame, token: ` + gateTok + `}]}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- edge.Run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	defer func() { cancel(); <-done }()

	get := func() map[string]any { return e.root.must(200, "GET", base, nil) }
	file := func() []any { return get()["file"].([]any) }
	eventually(t, "the file", func() bool { return len(file()) == 2 })
	if s := jsonText(get()); strings.Contains(s, "sesame") || strings.Contains(s, "smd_") || strings.Contains(s, `"key"`) || !strings.Contains(s, edge.InFile) {
		t.Fatalf("the app gets %s", s)
	}
	of := func(c client, id string) map[string]any {
		return c.must(200, "GET", "/api/v1/devices/"+id+"/edge", nil)
	}
	if s := jsonText(of(e.root, tank)); !strings.Contains(s, `"level"`) || !strings.Contains(s, `"canTake":true`) {
		t.Fatalf("the device's own page gets %s", s)
	}
	if s := jsonText(of(e.root, plain)); strings.Contains(s, `"file"`) {
		t.Fatalf("a device of no edge node: %s", s)
	}
	// Somebody of the other workspace learns only that it is read, and how.
	theirs := e.member(other, "admin")
	if s := jsonText(of(theirs, tank)); strings.Contains(s, "Pump house") || strings.Contains(s, plc.Addr()) || !strings.Contains(s, `"modbus"`) {
		t.Fatalf("others get %s", s)
	}
	// An admin of the edge node's workspace alone can't take over what is elsewhere.
	ours := e.member(ws, "admin")
	spec := map[string]any{"address": plc.Addr(), "every": "1s", "points": []any{map[string]any{"stream": "depth", "table": "holding", "address": 1}}}
	body := map[string]any{"section": "modbus", "spec": spec, "deviceId": tank, "fromFile": true}
	if s := jsonText(ours.must(200, "GET", base, nil)["file"]); strings.Contains(s, tank) {
		t.Fatalf("a device of another workspace shows: %s", s)
	}
	ours.must(400, "POST", base+"/devices", body)
	e.root.must(400, "POST", base+"/devices", map[string]any{"section": "modbus", "spec": spec, "deviceId": plain, "fromFile": true})
	e.root.must(400, "POST", base+"/devices", map[string]any{"section": "modbus", "spec": spec, "deviceId": tank})

	latest := func(stream string) map[string]any {
		v, _ := e.root.must(200, "GET", "/api/v1/devices/"+tank+"/latest", nil)["streams"].(map[string]any)[stream].(map[string]any)
		return v
	}
	eventually(t, "readings by the file", func() bool { return latest("level") != nil })
	e.root.must(201, "POST", base+"/devices", body)
	eventually(t, "readings by the app", func() bool { return latest("depth") != nil })
	eventually(t, "the file left alone", func() bool { return len(file()) == 1 && !strings.Contains(jsonText(get()["node"]), "old-tank") })
	time.Sleep(time.Second)
	before := latest("level")["ts"]
	time.Sleep(2500 * time.Millisecond)
	if latest("level")["ts"] != before {
		t.Fatal("still read as the file says")
	}
	// Paused is paused: the file does not step in.
	e.root.must(200, "PUT", base+"/devices/"+tank, map[string]any{"enabled": false})
	time.Sleep(3500 * time.Millisecond)
	if latest("level")["ts"] != before {
		t.Fatal("pausing gave it back to the file")
	}
	e.root.must(204, "DELETE", base+"/devices/"+tank, nil)
	eventually(t, "readings by the file again", func() bool { return latest("level")["ts"] != before })
	if len(file()) != 2 {
		t.Fatal("not in the file any more")
	}

	// The password stays on the edge node, for its own address.
	cam := func(code int, url string) {
		t.Helper()
		e.root.must(code, "POST", base+"/devices", map[string]any{"section": "cameras", "deviceId": gate, "fromFile": true,
			"spec": map[string]any{"url": url, "username": "u", "password": edge.InFile}})
	}
	cam(400, "http://evil.example/x.jpg")
	cam(201, "http://127.0.0.1:1/y.jpg")
	e.root.must(400, "PUT", base+"/devices/"+gate, map[string]any{"section": "cameras", "spec": map[string]any{"url": "http://evil.example/x.jpg", "password": edge.InFile}})
	eventually(t, "the camera", func() bool {
		s := jsonText(get()["node"])
		return strings.Contains(s, gate) && strings.Contains(s, "refused") && !strings.Contains(s, `"problem"`)
	})
}
