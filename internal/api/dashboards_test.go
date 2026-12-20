package api

import (
	"fmt"
	"testing"
	"time"
)

func TestDashboards(t *testing.T) {
	e := newEnv(t, "api_dashboards")
	ws := e.workspace("Fleet", "fleet")
	partner := e.workspace("Partner", "partner")
	d1, tok1 := e.device(ws, "truck-1", map[string]string{"kind": "truck"}, "")
	d2, tok2 := e.device(ws, "truck-2", map[string]string{"kind": "truck"}, "")
	e.device(ws, "depot", map[string]string{"kind": "building"}, "")

	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ops@partner"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+partner+"/members", map[string]any{"email": "ops@partner", "role": "admin"})
	ops := e.as("Bearer " + out["token"].(string))

	// Samples every minute for an hour on truck-1, one on truck-2.
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	c1, c2 := e.as("Device "+tok1), e.as("Device "+tok2)
	for i := range 60 {
		ts := start.Add(time.Duration(i) * time.Minute).UnixMilli()
		c1.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts, "values": map[string]any{"speed": float64(i), "fuel": 50.0}})
	}
	c2.must(202, "POST", "/api/v1/ingest", map[string]any{"speed": 80.0, "fuel": 20.0})

	spec := map[string]any{
		"variables": []any{map[string]any{"name": "truck", "labels": map[string]string{"kind": "truck"}}},
		"widgets": []any{
			map[string]any{"id": "w1", "type": "value", "x": 0, "y": 0, "w": 4, "h": 2, "source": map[string]any{"variable": "truck"}, "streams": []string{"speed"}},
			map[string]any{"id": "w2", "type": "chart", "x": 4, "y": 0, "w": 8, "h": 4, "source": map[string]any{"variable": "truck"}, "streams": []string{"speed"}},
			map[string]any{"id": "w3", "type": "table", "x": 0, "y": 4, "w": 12, "h": 4, "source": map[string]any{"labels": map[string]string{"kind": "truck"}}, "streams": []string{"speed", "fuel"}},
			map[string]any{"id": "w4", "type": "alarms", "x": 0, "y": 8, "w": 6, "h": 3},
		},
	}
	bad := []map[string]any{
		{"widgets": []any{map[string]any{"id": "a", "type": "pie", "x": 0, "y": 0, "w": 4, "h": 2}}},
		{"widgets": []any{map[string]any{"id": "a", "type": "text", "x": 10, "y": 0, "w": 4, "h": 2}}},
		{"widgets": []any{map[string]any{"id": "a", "type": "value", "x": 0, "y": 0, "w": 4, "h": 2, "source": map[string]any{"variable": "nope"}, "streams": []string{"x"}}}},
		{"widgets": []any{map[string]any{"id": "a", "type": "value", "x": 0, "y": 0, "w": 4, "h": 2, "source": map[string]any{"deviceId": "00000000-0000-0000-0000-000000000000"}, "streams": []string{"x"}}}},
	}
	for i, b := range bad {
		e.root.must(400, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": fmt.Sprint("bad", i), "spec": b})
	}
	ops.must(403, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "x", "spec": spec})
	db := e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "Trucks", "labels": map[string]string{"audience": "partners"}, "spec": spec})
	id := db["id"].(string)
	if db["spec"].(map[string]any)["range"] != "24h" {
		t.Fatalf("default range not set: %v", db["spec"])
	}

	// Partner cannot see it until it is shared; then sees it read-only.
	ops.must(404, "GET", "/api/v1/dashboards/"+id, nil)
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{
		"ownerWorkspace": ws, "selector": map[string]any{"kind": "dashboard", "labels": map[string]string{"audience": "partners"}},
		"granteeKind": "workspace", "granteeId": partner, "permissions": []string{"view"},
	})
	got := ops.must(200, "GET", "/api/v1/dashboards/"+id, nil)
	if got["access"] != "shared" || got["canEdit"] != false {
		t.Fatalf("shared view: %v %v", got["access"], got["canEdit"])
	}
	if items := ops.must(200, "GET", "/api/v1/dashboards", nil)["items"].([]any); len(items) != 1 {
		t.Fatalf("partner list: %v", items)
	}
	ops.must(403, "PUT", "/api/v1/dashboards/"+id, map[string]any{"name": "Mine", "spec": spec})

	// The partner sees no data until devices are shared too, then only the
	// streams the share allows.
	tbl := ops.must(200, "GET", "/api/v1/latest?label=kind=truck", nil)["items"].([]any)
	if len(tbl) != 0 {
		t.Fatalf("partner saw devices without a share: %v", tbl)
	}
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{
		"ownerWorkspace": ws, "selector": map[string]any{"kind": "device", "labels": map[string]string{"kind": "truck"}},
		"granteeKind": "workspace", "granteeId": partner, "permissions": []string{"read_data"}, "streams": []string{"speed"},
	})
	tbl = ops.must(200, "GET", "/api/v1/latest?label=kind=truck&stream=speed&stream=fuel", nil)["items"].([]any)
	if len(tbl) != 2 {
		t.Fatalf("partner table: %v", tbl)
	}
	for _, r := range tbl {
		st := r.(map[string]any)["streams"].(map[string]any)
		if _, ok := st["fuel"]; ok || st["speed"] == nil {
			t.Fatalf("stream scope not applied: %v", st)
		}
	}
	all := e.root.must(200, "GET", "/api/v1/latest?device="+d2, nil)["items"].([]any)
	if len(all) != 1 || len(all[0].(map[string]any)["streams"].(map[string]any)) != 2 {
		t.Fatalf("owner latest: %v", all)
	}

	// Downsampled history: 60 one-minute samples into 10-minute buckets.
	from := start.Format(time.RFC3339)
	h := e.root.must(200, "GET", "/api/v1/devices/"+d1+"/streams/speed?bucket=10m&fn=max&from="+from, nil)
	bs := h["buckets"].([]any)
	if len(bs) < 6 || len(bs) > 7 {
		t.Fatalf("buckets: %d", len(bs))
	}
	e.root.must(400, "GET", "/api/v1/devices/"+d1+"/streams/speed?bucket=1s&from=2020-01-01T00:00:00Z", nil)
	e.root.must(400, "GET", "/api/v1/devices/"+d1+"/streams/speed?bucket=1m&fn=median", nil)

	// Saves from a stale copy are refused.
	stamp := db["updatedAt"].(string)
	e.root.must(200, "PUT", "/api/v1/dashboards/"+id, map[string]any{"name": "Trucks", "labels": map[string]string{"audience": "partners"}, "spec": spec, "ifUpdatedAt": stamp})
	e.root.must(409, "PUT", "/api/v1/dashboards/"+id, map[string]any{"name": "Trucks v2", "spec": spec, "ifUpdatedAt": stamp})

	e.root.must(204, "DELETE", "/api/v1/dashboards/"+id, nil)
	ops.must(404, "GET", "/api/v1/dashboards/"+id, nil)
}
