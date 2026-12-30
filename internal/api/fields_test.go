package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestFields(t *testing.T) {
	e := newEnv(t, "api_fields")
	ws, other := e.workspace("Farm", "farm"), e.workspace("Neighbour", "neighbour")
	editor, viewer, neighbour, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer"), e.member(ws, "admin")
	now := time.Now().UTC()
	e.eng.Now = func() time.Time { return now }

	if l := viewer.must(200, "GET", "/api/v1/crops", nil)["items"].([]any); len(l) < 10 || l[0].(map[string]any)["id"] != "apple" {
		t.Fatal(l)
	}
	station, _ := e.device(ws, "station", nil, "")
	var values []store.ResourceValues
	for at := now.Add(-50 * time.Hour); !at.After(now); at = at.Add(10 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: station, TS: at, Values: map[string]any{"temperature": -1.0, "humidity": 80.0}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	hours := []map[string]any{}
	for h := range 40 {
		hours = append(hours, map[string]any{"time": now.Truncate(time.Hour).Add(time.Duration(h-2) * time.Hour), "air": -1, "dew": -4, "wind": 1, "cloud": 0})
	}
	editor.must(204, "PUT", "/api/v1/devices/"+station+"/weather-forecast", map[string]any{"name": "Test", "hours": hours})

	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "North block"})["id"].(string)
	set := "/api/v1/resources/" + id + "/attributes/server"
	editor.must(400, "PUT", set, map[string]any{"field": map[string]any{"enabled": true, "crop": "rice"}})
	editor.must(200, "PUT", set, map[string]any{
		"field": map[string]any{"enabled": true, "crop": "strawberry", "stage": "bloom", "station": station, "since": now.AddDate(0, 0, -2).Format("2006-01-02")},
		"area":  [][2]float64{{45, -64}, {45, -63.99}, {45.01, -63.99}, {45.01, -64}}})
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}
	one := "/api/v1/fields/" + id
	r := viewer.must(200, "GET", one, nil)
	o, _ := r["outlook"].(map[string]any)
	if r["problem"] != nil || r["level"] != 1.0 && r["level"] != 2.0 || o == nil || o["source"] != "own" || len(o["hours"].([]any)) != 25 || r["canEdit"] != false || r["station"].(map[string]any)["name"] != "station" || r["hectares"].(float64) < 80 || len(r["days"].([]any)) < 3 {
		t.Fatalf("%v", r)
	}
	if l := viewer.must(200, "GET", "/api/v1/fields?workspace="+ws, nil)["items"].([]any); len(l) != 1 || l[0].(map[string]any)["outlook"].(map[string]any)["hours"] != nil || l[0].(map[string]any)["degrees"] == nil {
		t.Fatal(l)
	}
	if l := neighbour.must(200, "GET", "/api/v1/fields", nil)["items"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	neighbour.must(404, "GET", one, nil)
	// A share of the asset shows its streams, not the setup and the nights.
	admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}})
	neighbour.must(403, "GET", one, nil)
	neighbour.must(403, "GET", one+"/days.csv", nil)

	// Other assets are no fields, and one that is switched off says nothing.
	plain := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Barn"})["id"].(string)
	viewer.must(404, "GET", "/api/v1/fields/"+plain, nil)
	editor.must(200, "PUT", set, map[string]any{"field": map[string]any{"enabled": false}})
	if r := viewer.must(200, "GET", one, nil); r["outlook"] != nil || r["level"] != 0.0 {
		t.Fatal(r)
	}
	// The field is on the map as an area.
	m := viewer.must(200, "GET", "/api/v1/overview/map?workspace="+ws+"&bbox=44.9,-64.1,45.1,-63.9&zoom=12", nil)
	if l := m["lines"].([]any); len(l) != 1 || l[0].(map[string]any)["area"] != true || !strings.Contains(l[0].(map[string]any)["name"].(string), "North") {
		t.Fatal(m)
	}
}
