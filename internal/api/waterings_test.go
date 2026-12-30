package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestWaterings(t *testing.T) {
	e := newEnv(t, "api_waterings")
	ws, other := e.workspace("Farm", "farm"), e.workspace("Neighbour", "neighbour")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "editor")
	now := time.Now().UTC()
	e.eng.Now = func() time.Time { return now }
	station, _ := e.device(ws, "station", nil, "")
	valve, token := e.device(ws, "valve", nil, "")
	foreign, _ := e.device(other, "their valve", nil, "")
	var values []store.ResourceValues
	for at := now.AddDate(0, 0, -6); !at.After(now); at = at.Add(30 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: station, TS: at, Values: map[string]any{"temperature": 18.0 + float64(at.Hour()%12), "humidity": 60.0, "rain": 0.0}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Potatoes"})["id"].(string)
	set := func(valve string) map[string]any {
		return map[string]any{
			"field": map[string]any{"enabled": true, "crop": "potato", "station": station, "water": map[string]any{"enabled": true, "start": now.AddDate(0, 0, -60).Format("2006-01-02"),
				"full": now.AddDate(0, 0, -4).Format("2006-01-02"), "short": 20, "soil": "sand", "rate": 6, "valve": valve, "most": 240}},
			"area": [][2]float64{{45, -64}, {45, -63.99}, {45.01, -63.99}, {45.01, -64}}}
	}
	attrs := "/api/v1/resources/" + id + "/attributes/server"
	editor.must(400, "PUT", attrs, map[string]any{"field": map[string]any{"enabled": true, "crop": "potato", "water": map[string]any{"enabled": true}}})
	editor.must(200, "PUT", attrs, set(valve))
	run := func() {
		t.Helper()
		now = now.Add(2 * time.Second)
		for range 2 {
			if err := e.eng.RunRoads(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := e.eng.RunOnce(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	run()
	one := "/api/v1/fields/" + id
	soil := func() map[string]any {
		t.Helper()
		r := viewer.must(200, "GET", one, nil)
		s, ok := r["soil"].(map[string]any)
		if !ok {
			t.Fatalf("%v", r)
		}
		return s
	}
	x := soil()
	if a := x["advice"].(map[string]any); a["need"] != 3.0 || a["give"].(float64) < 10 || len(x["days"].([]any)) != 5 || x["canWater"] != false || x["valve"].(map[string]any)["name"] != "valve" {
		t.Fatalf("%v", x)
	}
	if l := viewer.must(200, "GET", "/api/v1/fields?workspace="+ws, nil)["items"].([]any); l[0].(map[string]any)["water"].(map[string]any)["need"] != 3.0 {
		t.Error(l)
	}
	if l := viewer.must(200, "GET", "/api/v1/crops", nil)["soils"].([]any); len(l) != 9 {
		t.Error(l)
	}

	// Rain that somebody read.
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	viewer.must(403, "PUT", one+"/water-days/"+yesterday, map[string]any{"rain": 5})
	editor.must(400, "PUT", one+"/water-days/2020-01-01", map[string]any{"rain": 5})
	editor.must(400, "PUT", one+"/water-days/"+yesterday, map[string]any{"rain": -5})
	editor.must(204, "PUT", one+"/water-days/"+yesterday, map[string]any{"rain": 9})
	if d := soil()["days"].([]any)[3].(map[string]any); d["rain"] != 9.0 || d["byHand"] != true {
		t.Error(d)
	}

	// Orders.
	orders := one + "/waterings"
	viewer.must(403, "POST", orders, map[string]any{"minutes": 60})
	neighbour.must(404, "POST", orders, map[string]any{"minutes": 60})
	editor.must(400, "POST", orders, map[string]any{"minutes": 300})
	editor.must(400, "POST", orders, map[string]any{"minutes": 60, "startsAt": now.Add(80 * time.Hour)})
	editor.must(400, "POST", orders, map[string]any{"minutes": 60, "startsAt": now.Add(-time.Hour)})
	w := editor.must(201, "POST", orders, map[string]any{"minutes": 60, "startsAt": now.Add(time.Hour)})
	if w["mm"] != 6.0 || w["seconds"] != 3600.0 || w["status"] != "planned" || w["createdBy"] == "" {
		t.Fatal(w)
	}
	editor.must(409, "POST", orders, map[string]any{"minutes": 60})
	viewer.must(403, "DELETE", orders+"/"+w["id"].(string), nil)
	neighbour.must(404, "DELETE", orders+"/"+w["id"].(string), nil)
	if w := editor.must(200, "DELETE", orders+"/"+w["id"].(string), nil); w["status"] != "cancelled" {
		t.Error(w)
	}
	editor.must(409, "DELETE", orders+"/"+w["id"].(string), nil)

	w = editor.must(201, "POST", orders, map[string]any{"minutes": 30})
	run()
	c := e.as("Device "+token).must(200, "GET", "/api/v1/device/commands", nil)["items"].([]any)
	if len(c) != 1 || c[0].(map[string]any)["name"] != "water" || c[0].(map[string]any)["params"].(map[string]any)["seconds"] != 1800.0 {
		t.Fatal(c)
	}
	e.as("Device "+token).must(200, "POST", "/api/v1/device/commands/"+c[0].(map[string]any)["id"].(string), map[string]any{"ok": true})
	run()
	if w := soil()["waterings"].([]any)[0].(map[string]any); w["status"] != "running" {
		t.Fatal(w)
	}
	if w := editor.must(200, "DELETE", orders+"/"+w["id"].(string), nil); w["status"] != "running" || w["stoppedBy"] == nil {
		t.Error(w)
	}

	if _, s := viewer.raw("GET", one+"/water.csv", ""); !strings.Contains(s, "evaporation") || strings.Count(s, "\n") < 5 {
		t.Error(s)
	}
	// A valve of others cannot be used.
	editor.must(200, "PUT", attrs, set(foreign))
	editor.must(409, "POST", orders, map[string]any{"minutes": 30})
}
