package api

import (
	"context"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
)

func TestFlowsAndAlarmsAPI(t *testing.T) {
	e := newEnv(t, "api_flows")
	ws := e.workspace("Farm", "farm")
	other := e.workspace("Other", "other")
	dev, devToken := e.device(ws, "barn-sensor", map[string]string{"barn": "1"}, "")
	foreign, _ := e.device(other, "elsewhere", nil, "")

	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@farm"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "viewer@farm", "role": "viewer"})
	viewer := e.as("Bearer " + out["token"].(string))

	flow := map[string]any{
		"name": "hourly max",
		"spec": map[string]any{
			"source":    map[string]any{"labels": map[string]string{"barn": "1"}, "stream": "temp"},
			"aggregate": map[string]any{"fn": "max", "window": "1h"},
			"output":    map[string]any{"stream": "temp_max_1h"},
		},
	}
	viewer.must(403, "POST", "/api/v1/workspaces/"+ws+"/flows", flow)
	bad := map[string]any{"name": "x", "spec": map[string]any{
		"source":    map[string]any{"deviceId": foreign, "stream": "temp"},
		"aggregate": map[string]any{"fn": "max", "window": "1h"},
		"output":    map[string]any{"stream": "temp_max"},
	}}
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/flows", bad)
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/flows", map[string]any{"name": "x", "spec": map[string]any{
		"source":    map[string]any{"deviceId": dev, "stream": "temp"},
		"aggregate": map[string]any{"fn": "median", "window": "1h"},
		"output":    map[string]any{"stream": "temp_med"},
	}})
	f := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/flows", flow)
	id := f["id"].(string)
	spec := f["spec"].(map[string]any)["aggregate"].(map[string]any)
	if spec["across"] != "device" || spec["grace"] != "1m0s" {
		t.Fatalf("defaults not filled: %v", spec)
	}
	e.root.must(409, "POST", "/api/v1/workspaces/"+ws+"/flows", flow)
	if items := viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/flows", nil)["items"].([]any); len(items) != 1 {
		t.Fatalf("flows: %v", items)
	}

	// Send data two hours back, backfill, run now, read the result.
	from := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	dc := e.as("Device " + devToken)
	for i, v := range []float64{4, 9, 7} {
		ts := from.Add(time.Duration(i) * 20 * time.Minute).UnixMilli()
		dc.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts, "values": map[string]any{"temp": v}})
	}
	e.root.must(400, "POST", "/api/v1/flows/"+id+"/backfill", map[string]any{"from": time.Now().Add(time.Hour)})
	e.root.must(200, "POST", "/api/v1/flows/"+id+"/backfill", map[string]any{"from": from})
	ran := e.root.must(200, "POST", "/api/v1/flows/"+id+"/run", nil)
	if ran["lastError"] != "" || ran["watermark"] == nil {
		t.Fatalf("run: %v", ran)
	}
	pts := e.root.must(200, "GET", "/api/v1/devices/"+dev+"/streams/temp_max_1h?from="+from.Format(time.RFC3339), nil)["points"].([]any)
	if len(pts) == 0 || pts[0].(map[string]any)["value"].(float64) != 9 {
		t.Fatalf("hourly max: %v", pts)
	}

	// Alarm rule on the aggregate stream.
	rule := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", map[string]any{
		"name": "hot hour",
		"spec": map[string]any{
			"source":    map[string]any{"deviceId": dev, "stream": "temp_max_1h"},
			"condition": map[string]any{"op": "gte", "value": 8},
			"severity":  "critical",
		},
	})
	e.root.must(200, "GET", "/api/v1/alarm-rules/"+rule["id"].(string), nil)
	if err := engine.New(e.db).RunAlarms(context.Background()); err != nil {
		t.Fatal(err)
	}
	alarms := viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/alarms?open=true", nil)["items"].([]any)
	if len(alarms) != 1 {
		t.Fatalf("alarms: %v", alarms)
	}
	aid := alarms[0].(map[string]any)["id"].(string)
	viewer.must(403, "POST", "/api/v1/alarms/"+aid+"/ack", nil)
	acked := e.root.must(200, "POST", "/api/v1/alarms/"+aid+"/ack", nil)
	if acked["ackedAt"] == nil {
		t.Fatal("not acked")
	}
	e.root.must(204, "DELETE", "/api/v1/flows/"+id, nil)
	e.root.must(404, "GET", "/api/v1/flows/"+id, nil)
}

// TestAlarmsBelow: a parent workspace can list the alarms of the workspaces
// inside it, and the device list says what is active. A sibling's alarms and
// the activity of devices that are only shared stay out.
func TestAlarmsBelow(t *testing.T) {
	e := newEnv(t, "api_alarms_below")
	parent := e.workspace("Parent", "parent")
	child := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Child", "slug": "child", "parentId": parent})["id"].(string)
	other := e.workspace("Other", "other")
	for _, ws := range []string{child, other} {
		dev, tok := e.device(ws, "probe", map[string]string{"kind": "probe"}, "")
		e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", map[string]any{"name": "hot", "spec": map[string]any{
			"source": map[string]any{"deviceId": dev, "stream": "t"}, "condition": map[string]any{"op": "gt", "value": 5}, "severity": "critical"}})
		e.as("Device "+tok).must(202, "POST", "/api/v1/ingest", map[string]any{"t": 9})
	}
	e.device(child, "never", nil, "")
	if err := engine.New(e.db).RunAlarms(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@example.com"})
	viewer := e.as("Bearer " + out["token"].(string))
	e.root.must(200, "POST", "/api/v1/workspaces/"+parent+"/members", map[string]any{"email": "viewer@example.com", "role": "viewer"})
	list := func(q string) []any {
		return viewer.must(200, "GET", "/api/v1/workspaces/"+parent+"/alarms?open=true"+q, nil)["items"].([]any)
	}
	if got := list(""); len(got) != 0 {
		t.Fatalf("own alarms only: %v", got)
	}
	got := list("&below=true")
	if len(got) != 1 || got[0].(map[string]any)["workspaceName"] != "Child" {
		t.Fatalf("with children: %v", got)
	}
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": other, "selector": map[string]any{"labels": map[string]string{"kind": "probe"}},
		"granteeKind": "workspace", "granteeId": parent, "permissions": []string{"view"}})
	seen := map[string]map[string]any{}
	for _, d := range viewer.must(200, "GET", "/api/v1/devices?activity=true", nil)["items"].([]any) {
		m := d.(map[string]any)
		seen[m["access"].(string)+" "+m["name"].(string)] = m
	}
	if p := seen["owner probe"]; p["lastSeen"] == nil || p["openAlarms"] != 1.0 {
		t.Fatalf("owned device: %v", p)
	}
	if n := seen["owner never"]; n == nil || n["lastSeen"] != nil {
		t.Fatalf("silent device: %v", n)
	}
	if s := seen["shared probe"]; s == nil || s["lastSeen"] != nil || s["openAlarms"] != nil {
		t.Fatalf("shared device: %v", s)
	}
	// One device at a time says the same.
	if p := viewer.must(200, "GET", "/api/v1/devices/"+seen["owner probe"]["id"].(string), nil); p["lastSeen"] == nil || p["openAlarms"] != 1.0 {
		t.Fatalf("one owned device: %v", p)
	}
	if s := viewer.must(200, "GET", "/api/v1/devices/"+seen["shared probe"]["id"].(string), nil); s["access"] != "shared" || s["lastSeen"] != nil {
		t.Fatalf("one shared device: %v", s)
	}
}

// TestFlowOverSharedDevices: a client workspace averages devices an
// installer shares with it, only from the share's start and only on the
// shared stream.
func TestFlowOverSharedDevices(t *testing.T) {
	e := newEnv(t, "api_flow_shared")
	inst := e.workspace("Installer", "installer")
	client := e.workspace("Client", "client")
	stranger := e.workspace("Stranger", "stranger")
	from := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	a, aTok := e.device(inst, "meter-a", map[string]string{"site": "north"}, "")
	_, bTok := e.device(inst, "meter-b", map[string]string{"site": "north"}, "")
	_, cTok := e.device(inst, "meter-c", map[string]string{"site": "south"}, "")
	for _, tok := range []string{aTok, bTok, cTok} {
		dc := e.as("Device " + tok)
		for i, v := range []float64{10, 20, 30} {
			ts := from.Add(time.Duration(i) * time.Hour).Add(5 * time.Minute).UnixMilli()
			dc.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts, "values": map[string]any{"kwh": v, "secret": 1}})
		}
	}
	// The north site is shared from the second hour on, kwh only.
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": inst,
		"selector": map[string]any{"labels": map[string]string{"site": "north"}}, "granteeKind": "workspace", "granteeId": client,
		"permissions": []string{"read_data"}, "streams": []string{"kwh"}, "dataFrom": from.Add(time.Hour)})
	target := e.root.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": client, "name": "Portfolio"})["id"].(string)

	spec := func(src map[string]any, across string) map[string]any {
		out := map[string]any{"stream": "kwh_avg"}
		if across == "group" {
			out["resourceId"] = target
		}
		return map[string]any{"source": src, "aggregate": map[string]any{"fn": "avg", "window": "1h", "across": across}, "output": out}
	}
	// Per-device results would be written to devices the client does not own.
	e.root.must(400, "POST", "/api/v1/workspaces/"+client+"/flows", map[string]any{"name": "x",
		"spec": spec(map[string]any{"labels": map[string]string{"site": "north"}, "stream": "kwh", "shared": true}, "device")})
	// A stream outside the share is refused for a single device.
	e.root.must(400, "POST", "/api/v1/workspaces/"+client+"/flows", map[string]any{"name": "x",
		"spec": spec(map[string]any{"deviceId": a, "stream": "secret", "shared": true}, "group")})
	e.root.must(400, "POST", "/api/v1/workspaces/"+stranger+"/flows", map[string]any{"name": "x",
		"spec": spec(map[string]any{"deviceId": a, "stream": "kwh", "shared": true}, "group")})
	// Wind reads two streams, and the share must include both.
	e.root.must(400, "POST", "/api/v1/workspaces/"+client+"/flows", map[string]any{"name": "x", "spec": map[string]any{
		"source":    map[string]any{"deviceId": a, "stream": "kwh", "directionStream": "secret", "shared": true},
		"aggregate": map[string]any{"fn": "wind", "window": "1h", "across": "group"},
		"output":    map[string]any{"stream": "wind_1h", "resourceId": target}}})
	e.root.must(201, "POST", "/api/v1/workspaces/"+client+"/flows", map[string]any{"name": "single",
		"spec": spec(map[string]any{"deviceId": a, "stream": "kwh", "shared": true}, "group")})

	f := e.root.must(201, "POST", "/api/v1/workspaces/"+client+"/flows", map[string]any{"name": "portfolio",
		"spec": spec(map[string]any{"labels": map[string]string{"site": "north"}, "stream": "kwh", "shared": true}, "group")})
	id := f["id"].(string)
	e.root.must(200, "POST", "/api/v1/flows/"+id+"/backfill", map[string]any{"from": from})
	if ran := e.root.must(200, "POST", "/api/v1/flows/"+id+"/run", nil); ran["lastError"] != "" {
		t.Fatalf("run: %v", ran)
	}
	pts := e.root.must(200, "GET", "/api/v1/devices/"+target+"/streams/kwh_avg?from="+from.Format(time.RFC3339), nil)["points"].([]any)
	var got []float64
	for _, p := range pts {
		got = append(got, p.(map[string]any)["value"].(float64))
	}
	// Hour 0 is before the share; south is not shared.
	if len(got) != 2 || got[0] != 20 || got[1] != 30 {
		t.Fatalf("portfolio averages %v", got)
	}
}
