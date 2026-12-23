package api

import (
	"testing"
	"time"
)

func TestLatestAttributes(t *testing.T) {
	e := newEnv(t, "api_latest_attrs")
	ws := e.workspace("Site", "site")
	partner := e.workspace("Partner", "partner")
	d, tok := e.device(ws, "pump", map[string]string{"kind": "pump"}, "")
	dev := e.as("Device " + tok)
	dev.must(202, "POST", "/api/v1/ingest", map[string]any{"rpm": 900.0})
	e.root.must(200, "PUT", "/api/v1/resources/"+d+"/attributes/server", map[string]any{"room": "B2", "fan": "server"})
	e.root.must(200, "PUT", "/api/v1/resources/"+d+"/attributes/shared", map[string]any{"fan": true, "speed": 3})
	dev.must(204, "POST", "/api/v1/device/attributes", map[string]any{"speed": 2})

	get := func(c client, q string) map[string]any {
		t.Helper()
		items := c.must(200, "GET", "/api/v1/latest?device="+d+q, nil)["items"].([]any)
		if len(items) == 0 {
			return nil
		}
		out := map[string]any{}
		for k, p := range items[0].(map[string]any)["streams"].(map[string]any) {
			out[k] = p.(map[string]any)["value"]
		}
		return out
	}
	got := get(e.root, "&stream=rpm&stream=attr:room&stream=attr:fan&stream=attr:speed&stream=attr:none")
	want := map[string]any{"rpm": 900.0, "attr:room": "B2", "attr:fan": true, "attr:speed": 2.0}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if got := get(e.root, ""); len(got) != 1 {
		t.Fatalf("attributes must be asked for: %v", got)
	}
	e.root.must(400, "GET", "/api/v1/latest?device="+d+"&stream=attr:a%20b", nil)

	// Someone who may only view the device learns no attribute.
	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ops@partner"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+partner+"/members", map[string]any{"email": "ops@partner", "role": "admin"})
	ops := e.as("Bearer " + out["token"].(string))
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": d,
		"granteeKind": "workspace", "granteeId": partner, "permissions": []string{"view"}})
	if got := get(ops, "&stream=rpm&stream=attr:room"); len(got) != 0 {
		t.Fatalf("view-only share read %v", got)
	}
}

func TestLocalDayBuckets(t *testing.T) {
	e := newEnv(t, "api_local_buckets")
	ws := e.workspace("Site", "site")
	d, tok := e.device(ws, "meter", nil, "")
	dev := e.as("Device " + tok)
	loc, err := time.LoadLocation("America/Halifax")
	if err != nil {
		t.Skip(err)
	}
	// One reading an hour for three local days; clocks go back on 1 November 2026.
	from := time.Date(2026, 10, 31, 0, 0, 0, 0, loc)
	to := time.Date(2026, 11, 3, 0, 0, 0, 0, loc)
	var batch []map[string]any
	for ts := from; ts.Before(to); ts = ts.Add(time.Hour) {
		batch = append(batch, map[string]any{"ts": ts.UnixMilli(), "values": map[string]any{"kwh": 1.0}})
	}
	dev.must(202, "POST", "/api/v1/ingest", batch)

	span := "&from=" + from.UTC().Format(time.RFC3339) + "&to=" + to.UTC().Format(time.RFC3339)
	path := "/api/v1/devices/" + d + "/streams/kwh?fn=sum" + span
	days := e.root.must(200, "GET", path+"&bucket=24h&tz=America/Halifax", nil)["buckets"].([]any)
	if len(days) != 3 {
		t.Fatalf("%d local days: %v", len(days), days)
	}
	for i, want := range []float64{24, 25, 24} {
		b := days[i].(map[string]any)
		ts, _ := time.Parse(time.RFC3339, b["ts"].(string))
		if b["value"] != want || !ts.Equal(from.AddDate(0, 0, i)) {
			t.Errorf("day %d: %v at %v, want %v", i, b["value"], ts.In(loc), want)
		}
	}
	// Hours stay apart when the clocks go back, and UTC days stay the default.
	if hours := e.root.must(200, "GET", path+"&bucket=1h&tz=America/Halifax", nil)["buckets"].([]any); len(hours) != 73 {
		t.Errorf("%d hours, want 73", len(hours))
	}
	if days := e.root.must(200, "GET", path+"&bucket=24h", nil)["buckets"].([]any); len(days) != 4 {
		t.Errorf("%d UTC days, want 4", len(days))
	}
	e.root.must(400, "GET", path+"&bucket=24h&tz=Local", nil)
	e.root.must(400, "GET", path+"&bucket=24h&tz=Mars/Base", nil)
}
