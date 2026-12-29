package api

import (
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestRoadForecast(t *testing.T) {
	e := newEnv(t, "api_roads")
	ws, other := e.workspace("Province", "province"), e.workspace("City", "city")
	id, _ := e.device(ws, "km-12", nil, "")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer")
	path := "/api/v1/devices/" + id + "/road-forecast"
	if r := viewer.must(200, "GET", path, nil); r["enabled"] != false || len(r["forecasts"].([]any)) != 0 {
		t.Fatal(r)
	}
	setup := func(v map[string]any) {
		editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"latitude": 44.65, "longitude": -63.57, "road_forecast": v})
	}
	setup(map[string]any{"enabled": true, "surface": "sand"})
	if r := viewer.must(200, "GET", path, nil); r["problem"] == nil {
		t.Fatal(r)
	}
	setup(map[string]any{"enabled": true})
	now := time.Now().UTC()
	var values []store.ResourceValues
	for at := now.Add(-20 * time.Hour); !at.After(now); at = at.Add(10 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: id, TS: at, Values: map[string]any{"temperature": -3.0, "dewpoint": -4.0,
			"pavement1.surface_temperature": -2.0, "pavement1.condition": "ice_warning", "pavement1.friction": 0.2}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := viewer.must(200, "GET", path, nil)
	list := r["forecasts"].([]any)
	if len(list) != 1 || r["weatherProblem"] == nil || r["problem"] != nil || r["at"] == nil {
		t.Fatal(r)
	}
	f := list[0].(map[string]any)
	hours := f["hours"].([]any)
	first := hours[0].(map[string]any)
	if f["source"] != "station" || f["measured"] != true || len(hours) != 25 || first["condition"] != "ice" || first["grip"] != 0.2 {
		t.Fatal(f["source"], f["measured"], first)
	}
	if m := r["measured"].([]any); len(m) < 70 || len(m) > 75 || m[0].(map[string]any)["condition"] != "ice" {
		t.Fatal(len(m), m[0])
	}

	neighbour.must(404, "GET", path, nil)
	share := func(streams []string) {
		g := map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"},
			"dataFrom": now.Add(-2 * time.Hour).Format(time.RFC3339)}
		if streams != nil {
			g["streams"] = streams
		}
		e.root.must(201, "POST", "/api/v1/grants", g)
	}
	share([]string{"temperature"})
	neighbour.must(403, "GET", path, nil)
	share(nil)
	if m := neighbour.must(200, "GET", path, nil)["measured"].([]any); len(m) > 14 {
		t.Fatalf("a share from two hours ago shows %d readings", len(m))
	}
}

func TestOwnWeatherForecast(t *testing.T) {
	e := newEnv(t, "api_ownweather")
	ws := e.workspace("Province", "province")
	id, _ := e.device(ws, "km-12", nil, "")
	editor, viewer := e.member(ws, "editor"), e.member(ws, "viewer")
	path := "/api/v1/devices/" + id + "/weather-forecast"
	now := time.Now().UTC().Truncate(time.Hour)
	hours := func(change func(i int, h map[string]any)) map[string]any {
		var out []map[string]any
		for i := range 30 {
			h := map[string]any{"time": now.Add(time.Duration(i) * time.Hour).Format(time.RFC3339), "air": -2, "humidity": 90, "wind": 3, "cloud": 100, "precip": 0.5, "snow": 100}
			if change != nil {
				change(i, h)
			}
			out = append(out, h)
		}
		return map[string]any{"name": "Our weather office", "hours": out}
	}
	viewer.must(403, "PUT", path, hours(nil))
	for name, bad := range map[string]func(int, map[string]any){
		"no air":       func(_ int, h map[string]any) { delete(h, "air") },
		"in °F":        func(_ int, h map[string]any) { h["air"] = 70 },
		"order":        func(_ int, h map[string]any) { h["time"] = now.Format(time.RFC3339) },
		"years off":    func(i int, h map[string]any) { h["time"] = now.AddDate(3, 0, i).Format(time.RFC3339) },
		"no dew point": func(_ int, h map[string]any) { delete(h, "humidity") },
	} {
		if r := editor.must(400, "PUT", path, hours(bad)); r["error"] == "" {
			t.Error(name)
		}
	}
	editor.must(400, "PUT", path, map[string]any{"hours": []any{}})
	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"latitude": 44.65, "longitude": -63.57, "road_forecast": map[string]any{"enabled": true, "weather": "own"}})
	var values []store.ResourceValues
	for at := now.Add(-20 * time.Hour); !at.After(now); at = at.Add(20 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: id, TS: at, Values: map[string]any{"temperature": -2.0, "dewpoint": -4.0, "pavement1.surface_temperature": -1.0}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	run := func() map[string]any {
		t.Helper()
		if err := e.eng.RunRoads(t.Context()); err != nil {
			t.Fatal(err)
		}
		return viewer.must(200, "GET", "/api/v1/devices/"+id+"/road-forecast", nil)
	}
	if r := run(); r["used"] != "station" || r["weatherProblem"] != "your own source: nobody sent one for the next 24 hours" {
		t.Error(r["used"], r["weatherProblem"], r["problem"])
	}
	// It is used at once, not only from the next hour on.
	editor.must(204, "PUT", path, hours(nil))
	r := run()
	if r["used"] != "own" || r["weatherProblem"] != nil || len(r["forecasts"].([]any)) != 2 {
		t.Fatal(r["used"], r["weatherProblem"], r["problem"])
	}
	if f := r["forecasts"].([]any)[0].(map[string]any); f["source"] != "own" || f["place"] != "Our weather office" {
		t.Error(f["source"], f["place"])
	}
}
