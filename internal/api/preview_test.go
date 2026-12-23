package api

import (
	"testing"
	"time"
)

// TestFlowPreview works an unsaved flow out over recent samples, writes
// nothing, and keeps to what the caller may create.
func TestFlowPreview(t *testing.T) {
	e := newEnv(t, "api_flow_preview")
	ws := e.workspace("Farm", "farm")
	other := e.workspace("Other", "other")
	a, aTok := e.device(ws, "barn-a", map[string]string{"barn": "1"}, "")
	_, bTok := e.device(ws, "barn-b", map[string]string{"barn": "1"}, "")
	e.device(ws, "barn-silent", map[string]string{"barn": "1"}, "")
	foreign, _ := e.device(other, "elsewhere", nil, "")

	// The devices went quiet two days ago: the preview ends there.
	from := time.Now().UTC().Add(-50 * time.Hour).Truncate(time.Hour)
	for i, tok := range []string{aTok, bTok} {
		for h := range 3 {
			for m, v := range []float64{10, 20} {
				ts := from.Add(time.Duration(h)*time.Hour + time.Duration(m)*20*time.Minute)
				e.as("Device "+tok).must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts.UnixMilli(), "values": map[string]any{"temp": v + float64(100*i+h)}})
			}
		}
	}
	spec := func(src map[string]any, agg map[string]any) map[string]any {
		src["stream"] = "temp"
		return map[string]any{"spec": map[string]any{"source": src, "aggregate": agg, "output": map[string]any{"stream": "temp_avg_1h"}}}
	}
	barn := func() map[string]any { return map[string]any{"labels": map[string]string{"barn": "1"}} }
	path := "/api/v1/workspaces/" + ws + "/flows/preview"
	values := func(out map[string]any, i int) []float64 {
		var vs []float64
		for _, p := range out["results"].([]any)[i].(map[string]any)["streams"].(map[string]any)["temp_avg_1h"].([]any) {
			vs = append(vs, p.(map[string]any)["value"].(float64))
		}
		return vs
	}

	out := e.root.must(200, "POST", path, spec(barn(), map[string]any{"fn": "avg", "window": "1h"}))
	if out["matched"].(float64) != 3 || out["sending"].(float64) != 2 || len(out["windows"].([]any)) != 4 {
		t.Fatalf("preview: %v", out)
	}
	if end, _ := time.Parse(time.RFC3339, out["to"].(string)); !end.Equal(from.Add(3 * time.Hour)) {
		t.Fatalf("ends at %v, want the end of the last window with samples", end)
	}
	if v := values(out, 0); len(v) != 3 || v[0] != 15 || v[2] != 17 {
		t.Fatalf("barn-a: %v", v)
	}
	if in := out["inputs"].([]any); len(in) != 2 || len(in[0].(map[string]any)["points"].([]any)) != 6 {
		t.Fatalf("inputs: %v", in)
	}

	// A group flow can be tried before it has a place for its results.
	out = e.root.must(200, "POST", path, spec(barn(), map[string]any{"fn": "avg", "window": "1h", "across": "group"}))
	if v := values(out, 0); len(out["results"].([]any)) != 1 || len(v) != 3 || v[0] != 65 {
		t.Fatalf("group: %v", out["results"])
	}

	// Nothing was written.
	if pts := e.root.must(200, "GET", "/api/v1/devices/"+a+"/latest", nil); pts["temp_avg_1h"] != nil {
		t.Fatalf("preview wrote %v", pts)
	}
	if items := e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/flows", nil)["items"].([]any); len(items) != 0 {
		t.Fatalf("preview saved %v", items)
	}

	e.root.must(400, "POST", path, spec(barn(), map[string]any{"fn": "avg", "window": "7m"}))
	e.root.must(400, "POST", path, spec(map[string]any{"deviceId": foreign}, map[string]any{"fn": "avg", "window": "1h"}))
	user := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@farm"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "viewer@farm", "role": "viewer"})
	e.as("Bearer "+user["token"].(string)).must(403, "POST", path, spec(barn(), map[string]any{"fn": "avg", "window": "1h"}))
}

// TestAlarmPreview says when an unsaved rule would have raised alarms, and
// raises none.
func TestAlarmPreview(t *testing.T) {
	e := newEnv(t, "api_alarm_preview")
	ws := e.workspace("Farm", "farm")
	other := e.workspace("Other", "other")
	_, calm := e.device(ws, "a-calm", map[string]string{"room": "cold"}, "")
	_, warm := e.device(ws, "b-warm", map[string]string{"room": "cold"}, "")
	foreign, _ := e.device(other, "elsewhere", nil, "")
	now := time.Now().UTC()
	for m := 100; m > 0; m -= 10 {
		v := -20.0
		if m <= 60 && m > 30 {
			v = -5
		}
		ts := now.Add(-time.Duration(m) * time.Minute).UnixMilli()
		e.as("Device "+calm).must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts, "values": map[string]any{"temp": -20}})
		e.as("Device "+warm).must(202, "POST", "/api/v1/ingest", map[string]any{"ts": ts, "values": map[string]any{"temp": v}})
	}
	path := "/api/v1/workspaces/" + ws + "/alarm-rules/preview"
	body := func(src map[string]any, hold string) map[string]any {
		src["stream"] = "temp"
		return map[string]any{"hours": 6, "spec": map[string]any{"source": src, "condition": map[string]any{"op": "gt", "value": -10}, "for": hold,
			"notify": map[string]any{"emails": []string{"half typed"}}}}
	}
	cold := func() map[string]any { return map[string]any{"labels": map[string]string{"room": "cold"}} }
	out := e.root.must(200, "POST", path, body(cold(), "15m"))
	first := out["devices"].([]any)[0].(map[string]any)
	if out["raised"].(float64) != 1 || out["alarmed"].(float64) != 1 || out["used"].(float64) != 2 || first["name"] != "b-warm" {
		t.Fatalf("preview: %v", out)
	}
	if out = e.root.must(200, "POST", path, body(cold(), "45m")); out["raised"].(float64) != 0 || len(out["devices"].([]any)[1].(map[string]any)["spans"].([]any)) != 1 {
		t.Fatalf("held 30 minutes, needs 45: %v", out)
	}
	if items := e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/alarms", nil)["items"].([]any); len(items) != 0 {
		t.Fatalf("preview raised %v", items)
	}
	e.root.must(400, "POST", path, body(map[string]any{"deviceId": foreign}, "15m"))
	user := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@farm"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "viewer@farm", "role": "viewer"})
	e.as("Bearer "+user["token"].(string)).must(403, "POST", path, body(cold(), "15m"))
}
