package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestBuildings(t *testing.T) {
	e := newEnv(t, "api_buildings")
	ws, other := e.workspace("Town", "town"), e.workspace("Neighbour", "neighbour")
	editor, viewer, neighbour, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer"), e.member(ws, "admin")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }

	o := viewer.must(200, "GET", "/api/v1/building-options", nil)
	if len(o["regions"].([]any)) < 14 || len(o["fuels"].([]any)) != 5 || len(o["holidays"].([]any)) < 20 {
		t.Fatal(o)
	}
	fan, _ := e.device(ws, "Fan", nil, "")
	meter, _ := e.device(ws, "Meter", nil, "")
	var values []store.ResourceValues
	count := 0.0
	for at := now.AddDate(0, 0, -70); !at.After(now); at = at.Add(30 * time.Minute) {
		count += 5
		values = append(values, store.ResourceValues{ResourceID: fan, TS: at, Values: map[string]any{"running": 1.0, "outside": float64(at.YearDay() % 9)}}, store.ResourceValues{ResourceID: meter, TS: at, Values: map[string]any{"energy": count}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Library"})["id"].(string)
	set, one := "/api/v1/resources/"+id+"/attributes/server", "/api/v1/buildings/"+id
	viewer.must(404, "GET", one, nil)
	editor.must(400, "PUT", set, map[string]any{"building": map[string]any{"enabled": true, "type": "castle"}})
	// Closed all year, so that the fan is always wrong.
	editor.must(200, "PUT", set, map[string]any{"building": map[string]any{"enabled": true, "type": "library", "area": 500, "region": "CA-NB", "tz": "UTC", "hours": []any{},
		"equipment": []any{map[string]any{"device": fan, "stream": "running", "kind": "ventilation", "rating": 2}},
		"meters":    []any{map[string]any{"device": meter, "stream": "energy", "fuel": "electricity"}}, "outside": map[string]any{"device": fan, "stream": "outside"},
		"tariffs": map[string]any{"electricity": map[string]any{"price": 0.2}}}})
	if v := viewer.must(200, "GET", one, nil); v["pending"] != true {
		t.Fatal(v)
	}
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}
	v := viewer.must(200, "GET", one, nil)
	last, run := v["last"].(map[string]any), v["running"].([]any)
	if v["pending"] != nil || v["open"] != false || v["canEdit"] != false || last["days"] != 30.0 || last["used"].(float64) < 7199 || last["used"].(float64) > 7201 || last["cost"].(float64) < 1439 || run[0].(map[string]any)["longer"] != true || last["perArea"].(float64) < 0.479 ||
		len(run) != 1 || run[0].(map[string]any)["name"] != "Fan" || v["runningCost"].([]any)[0].(float64) <= 0 {
		t.Fatalf("%v %v", last, run)
	}
	q := v["equipment"].([]any)[0].(map[string]any)
	if f := q["findings"].([]any); len(f) != 1 || f[0].(map[string]any)["kind"] != "always" || len(q["week"].([]any)) != 7 || q["hours"].(float64) < 671 || len(q["episodes"].([]any)) != 1 {
		t.Fatalf("%v", q)
	}
	if b := v["baseline"].(map[string]any); b["days"].(float64) < 40 || v["change"].(map[string]any)["clear"] != false {
		t.Fatal(b, v["change"])
	}
	if l := viewer.must(200, "GET", "/api/v1/buildings?workspace="+ws, nil)["items"].([]any); len(l) != 1 || l[0].(map[string]any)["last"].(map[string]any)["days"] != 30.0 {
		t.Fatal(l)
	}
	if l := neighbour.must(200, "GET", "/api/v1/buildings", nil)["items"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	neighbour.must(404, "GET", one, nil)
	admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}})
	neighbour.must(403, "GET", one, nil)
	neighbour.must(403, "GET", one+"/days.csv", nil)
	code, text := viewer.raw("GET", one+"/days.csv", "")
	if code != 200 || !strings.HasPrefix(text, "day,open,hours with readings,Electricity (kWh)") || strings.Count(text, "\n") < 60 {
		t.Fatal(code, text)
	}

	// The year by month, for a city.
	year := viewer.must(200, "GET", one+"/year", nil)
	if m := year["months"].([]any); len(m) != int(now.Month()) && now.Day() > 1 || year["limit"] != nil || year["fuels"].([]any)[0].(map[string]any)["unit"] != "kWh" {
		t.Fatal(year)
	}
	neighbour.must(403, "GET", one+"/year", nil)
	viewer.must(400, "GET", one+"/year?year=1999", nil)
	viewer.must(400, "GET", one+"/year.csv?fuel=peat", nil)
	last30 := now.AddDate(0, 0, -now.Day()) // a day in the month before, which is whole
	code, text = viewer.raw("GET", one+"/year.csv?fuel=electricity&year="+last30.Format("2006"), "")
	first := last30.AddDate(0, 0, 1-last30.Day())
	if want := first.Format(time.DateOnly) + "," + last30.Format(time.DateOnly) + ","; code != 200 || !strings.HasPrefix(text, "Start Date,End Date,Usage (kWh),Cost (CAD)\n") || !strings.Contains(text, want) {
		t.Fatal(code, text)
	}

	// What it contains comes from the relationships, also through rooms.
	room := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Room"})["id"].(string)
	editor.must(201, "POST", "/api/v1/relations", map[string]any{"from": id, "kind": "contains", "to": room})
	editor.must(201, "POST", "/api/v1/relations", map[string]any{"from": room, "kind": "contains", "to": fan})
	if l := viewer.must(200, "GET", "/api/v1/resources/"+id+"/contains", nil)["devices"].([]any); len(l) != 1 || l[0] != fan {
		t.Fatal(l)
	}
}
