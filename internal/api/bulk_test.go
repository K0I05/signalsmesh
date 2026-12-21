package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBulkAndImport(t *testing.T) {
	e := newEnv(t, "api_bulk")
	ws := e.workspace("Plant", "plant")
	other := e.workspace("Other", "other")
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", map[string]any{
		"name": "Meter", "spec": map[string]any{"streams": []any{map[string]any{"name": "kwh", "type": "number"}}, "strict": true},
	})["id"].(string)
	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "v@plant"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "v@plant", "role": "viewer"})
	viewer := e.as("Bearer " + out["token"].(string))

	// CSV import: dry run, then real, with a duplicate and a bad type.
	csv := "name,type,label:site,label:line\nm-1,Meter,north,1\nm-2,Meter,north,2\nm-3,,south,1\nm-1,Meter,north,1\nm-4,Nope,north,1\n"
	code, body := e.root.raw("POST", "/api/v1/devices/import?workspace="+ws+"&dryRun=true", csv)
	if code != 200 || strings.Count(body, `"line"`) != 5 || strings.Contains(body, "smd_") {
		t.Fatalf("dry run %d %s", code, body)
	}
	code, body = viewer.raw("POST", "/api/v1/devices/import?workspace="+ws, csv)
	if code != 403 {
		t.Fatalf("viewer import: %d", code)
	}
	code, body = e.root.raw("POST", "/api/v1/devices/import?workspace="+ws, csv)
	var imp struct {
		Created []struct{ Name, ID, Token string }
		Skipped []struct {
			Line   int
			Reason string
		}
	}
	_ = json.Unmarshal([]byte(body), &imp)
	if code != 200 || len(imp.Created) != 3 || len(imp.Skipped) != 2 || !strings.HasPrefix(imp.Created[0].Token, "smd_") {
		t.Fatalf("import %d %s", code, body)
	}
	if imp.Skipped[0].Line != 5 || imp.Skipped[1].Line != 6 {
		t.Fatalf("skip lines: %+v", imp.Skipped)
	}
	code, _ = e.root.raw("POST", "/api/v1/devices/import?workspace="+ws, "id,name\nx,y\n")
	if code != 400 {
		t.Fatal("unknown column accepted")
	}
	e.device(other, "o-1", map[string]string{"site": "north"}, "")

	// Batch ingest: history in one call, strict type checked for every sample.
	dc := e.as("Device " + imp.Created[0].Token)
	base := time.Now().Add(-time.Hour).UnixMilli()
	batch := []any{}
	for i := range 50 {
		batch = append(batch, map[string]any{"ts": base + int64(i)*60000, "values": map[string]any{"kwh": float64(i)}})
	}
	if res := dc.must(202, "POST", "/api/v1/ingest", batch); res["samples"].(float64) != 50 {
		t.Fatalf("batch: %v", res)
	}
	latest := e.root.must(200, "GET", "/api/v1/devices/"+imp.Created[0].ID+"/latest", nil)["streams"].(map[string]any)
	if latest["kwh"].(map[string]any)["value"].(float64) != 49 {
		t.Fatalf("latest after batch: %v", latest)
	}
	dc.must(400, "POST", "/api/v1/ingest", []any{map[string]any{"kwh": 1.0}, map[string]any{"volts": 230.0}})
	dc.must(400, "POST", "/api/v1/ingest", []any{})

	// Bulk label: north devices of Plant only (Other's device is untouched).
	sel := map[string]any{"labels": map[string]string{"site": "north"}}
	dry := e.root.must(200, "POST", "/api/v1/devices/bulk", merge(sel, map[string]any{"action": "label", "addLabels": map[string]string{"zone": "a"}, "dryRun": true}))
	if dry["matched"].(float64) != 3 || dry["changed"].(float64) != 0 { // m-1, m-2 and o-1 (root sees all)
		t.Fatalf("dry bulk: %v", dry)
	}
	res := e.root.must(200, "POST", "/api/v1/devices/bulk", merge(sel, map[string]any{"workspace": ws, "action": "label", "addLabels": map[string]string{"zone": "a"}, "removeLabels": []string{"line"}}))
	if res["changed"].(float64) != 2 {
		t.Fatalf("bulk label: %v", res)
	}
	got := e.root.must(200, "GET", "/api/v1/devices?label=zone=a", nil)["items"].([]any)
	if len(got) != 2 || got[0].(map[string]any)["labels"].(map[string]any)["line"] != nil {
		t.Fatalf("after label: %v", got)
	}
	viewer.must(403, "POST", "/api/v1/devices/bulk", merge(sel, map[string]any{"workspace": ws, "action": "delete"}))

	// Bulk set and clear type, then delete.
	res = e.root.must(200, "POST", "/api/v1/devices/bulk", map[string]any{"workspace": ws, "labels": map[string]string{"site": "south"}, "action": "set_type", "deviceTypeId": typ})
	if res["changed"].(float64) != 1 {
		t.Fatalf("set type: %v", res)
	}
	e.root.must(400, "POST", "/api/v1/devices/bulk", map[string]any{"workspace": other, "labels": map[string]string{"site": "north"}, "action": "set_type", "deviceTypeId": typ})
	res = e.root.must(200, "POST", "/api/v1/devices/bulk", map[string]any{"workspace": ws, "labels": map[string]string{"zone": "a"}, "action": "delete"})
	if res["changed"].(float64) != 2 {
		t.Fatalf("delete: %v", res)
	}
	if n := len(e.root.must(200, "GET", "/api/v1/devices?workspace="+ws, nil)["items"].([]any)); n != 1 {
		t.Fatalf("devices left: %d", n)
	}
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
