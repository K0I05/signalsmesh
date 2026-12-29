package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestWinterRoutes(t *testing.T) {
	e := newEnv(t, "api_winter")
	ws, other := e.workspace("Province", "province"), e.workspace("City", "city")
	editor, viewer, neighbour, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer"), e.member(ws, "admin")
	now := time.Now().UTC()
	at := now.Truncate(time.Hour).Add(30 * time.Minute)
	if at.After(now) {
		at = at.Add(-time.Hour)
	}
	e.eng.Now = func() time.Time { return at }

	file := json.RawMessage(`{"type": "FeatureCollection", "features": [
		{"type": "Feature", "properties": {"name": "Highway 7"}, "geometry": {"type": "LineString", "coordinates": [[-63.57, 44.65], [-63.57, 44.68]]}}]}`)
	add := func(ws string) string {
		r := e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/roads", file)
		return r["roads"].([]any)[0].(map[string]any)["id"].(string)
	}
	road, theirs := add(ws), add(other)
	id, _ := e.device(ws, "km-1", nil, "")
	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"latitude": 44.65, "longitude": -63.57, "road_forecast": map[string]any{"enabled": true}})
	var values []store.ResourceValues
	for t := at.Add(-20 * time.Hour); !t.After(at); t = t.Add(10 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: id, TS: t, Values: map[string]any{"temperature": -3.0, "dewpoint": -4.0, "pavement1.surface_temperature": -2.0}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}

	route := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "North"})["id"].(string)
	set := "/api/v1/resources/" + route + "/attributes/server"
	editor.must(400, "PUT", set, map[string]any{"winter_route": map[string]any{"enabled": true, "roads": []string{road}, "lanes": 99}})
	editor.must(200, "PUT", set, map[string]any{"winter_route": map[string]any{"enabled": true, "roads": []string{road, theirs}, "salt": true}})
	for range 3 { // the station, the road, the route
		if err := e.eng.RunRoads(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	one := "/api/v1/winter-routes/" + route
	r := viewer.must(200, "GET", one, nil)
	if r["problem"] != nil || r["canEdit"] != false || len(r["options"].([]any)) != 5 || !strings.Contains(r["note"].(string), "1 of its roads") {
		t.Fatal(r["problem"], r["note"])
	}
	// The road of the neighbour is not named.
	if l := r["roads"].([]any); len(l) != 1 || l[0].(map[string]any)["name"] != "Highway 7" || l[0].(map[string]any)["km"] != 3.3 {
		t.Fatal(l)
	}
	r = viewer.must(200, "GET", one+"?wait=5", nil)
	found := false
	for _, o := range r["options"].([]any) {
		found = found || o.(map[string]any)["wait"] == 5.0
	}
	if !found {
		t.Error(r["options"])
	}
	viewer.must(400, "GET", one+"?wait=99", nil)
	neighbour.must(404, "GET", one, nil)
	if l := viewer.must(200, "GET", "/api/v1/winter-routes?workspace="+ws, nil)["items"].([]any); len(l) != 1 || len(l[0].(map[string]any)["options"].([]any)) != 2 {
		t.Fatal(l)
	}
	if l := neighbour.must(200, "GET", "/api/v1/winter-routes", nil)["items"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	// A share of the asset does not show the plan.
	admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": route, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}})
	neighbour.must(403, "GET", one, nil)
	neighbour.must(403, "GET", one+"/log", nil)

	// The record.
	round := map[string]any{"at": at.Add(-time.Hour), "plow": true, "material": "salt", "rate": 40, "note": "=1+1"}
	viewer.must(403, "POST", one+"/log", round)
	for k, v := range map[string]any{"at": now.Add(time.Hour), "material": "gravel", "rate": 0} {
		bad := map[string]any{"at": at.Add(-time.Hour), "plow": true, "material": "salt", "rate": 40}
		bad[k] = v
		editor.must(400, "POST", one+"/log", bad)
	}
	entry := editor.must(201, "POST", one+"/log", round)["id"].(string)
	r = viewer.must(200, "GET", one+"/log", nil)
	if l := r["items"].([]any); len(l) != 1 || l[0].(map[string]any)["kind"] != "done" || r["sums"].(map[string]any)["recordedKg"].(float64) < 200 {
		t.Fatal(r)
	}
	advice := store.WinterEntry{RouteID: route, Kind: "advice", At: at.Add(-2 * time.Hour)}
	if err := e.db.AddWinterEntry(t.Context(), &advice); err != nil {
		t.Fatal(err)
	}
	viewer.must(403, "PUT", one+"/log/"+advice.ID, map[string]any{"decision": "follow"})
	editor.must(400, "PUT", one+"/log/"+advice.ID, map[string]any{"decision": "maybe"})
	editor.must(404, "PUT", one+"/log/"+entry, map[string]any{"decision": "follow"})
	if x := editor.must(200, "PUT", one+"/log/"+advice.ID, map[string]any{"decision": "decline", "note": "bridge closed"}); x["decision"] != "decline" || x["by"] == nil {
		t.Fatal(x)
	}
	editor.must(404, "DELETE", one+"/log/"+advice.ID, nil)
	if _, s := viewer.raw("GET", one+"/log.csv", ""); !strings.Contains(s, "bridge closed") || !strings.Contains(s, "'=1+1") {
		t.Error(s)
	}
	editor.must(204, "DELETE", one+"/log/"+entry, nil)

	// The guide.
	path := "/api/v1/workspaces/" + ws + "/winter-guide"
	g := viewer.must(200, "GET", path, nil)
	guide := g["guide"].(map[string]any)
	neighbour.must(404, "GET", path, nil)
	guide["sand"] = 200.0
	editor.must(403, "PUT", path, guide)
	if x := admin.must(200, "PUT", path, guide)["guide"].(map[string]any); x["sand"] != 200.0 || x["workspace"] != ws {
		t.Fatal(x)
	}
	admin.must(400, "PUT", path, map[string]any{"sand": -5})
	if x := admin.must(200, "DELETE", path, nil)["guide"].(map[string]any); x["sand"] != 150.0 {
		t.Fatal(x)
	}
}
