package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestStretches(t *testing.T) {
	e := newEnv(t, "api_stretches")
	ws, other := e.workspace("Province", "province"), e.workspace("City", "city")
	editor, viewer, neighbour, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer"), e.member(ws, "admin")
	// Not in the first minutes of an hour, when stations and roads look at
	// different hours.
	now := time.Now().UTC()
	at := now.Truncate(time.Hour).Add(30 * time.Minute)
	if at.After(now) {
		at = at.Add(-time.Hour)
	}
	e.eng.Now = func() time.Time { return at }

	file := json.RawMessage(`{"type": "FeatureCollection", "features": [
		{"type": "Feature", "properties": {"name": "Highway 7"}, "geometry": {"type": "LineString", "coordinates": [[-63.57, 44.65], [-63.57, 44.68]]}},
		{"type": "Feature", "properties": {"name": "Highway 7", "bridge": "yes"}, "geometry": {"type": "LineString", "coordinates": [[-63.57, 44.68], [-63.57, 44.681]]}},
		{"type": "Feature", "properties": {"name": "Side road"}, "geometry": {"type": "LineString", "coordinates": [[-63.5, 44.6], [-63.5, 44.61]]}}]}`)
	path := "/api/v1/workspaces/" + ws + "/roads"
	viewer.must(403, "POST", path, file)
	neighbour.must(403, "POST", path, file)
	editor.must(400, "POST", path, json.RawMessage(`{"type": "Feature"}`))
	r := editor.must(200, "POST", path+"?dryRun=true", file)
	roads := r["roads"].([]any)
	if first := roads[0].(map[string]any); len(roads) != 2 || r["created"] != 0.0 || first["name"] != "Highway 7" || first["bridges"] != 1.0 || first["km"] != 3.4 {
		t.Fatal(r)
	}
	r = editor.must(200, "POST", path+"?only=Highway+7", file)
	if r["created"] != 1.0 {
		t.Fatal(r)
	}
	road := r["roads"].([]any)[0].(map[string]any)["id"].(string)
	if r = editor.must(200, "POST", path, file); r["created"] != 1.0 || r["roads"].([]any)[0].(map[string]any)["skipped"] == nil {
		t.Fatal(r)
	}

	id, _ := e.device(ws, "km-1", nil, "")
	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"latitude": 44.65, "longitude": -63.57, "road_forecast": map[string]any{"enabled": true}})
	var values []store.ResourceValues
	for t := at.Add(-20 * time.Hour); !t.After(at); t = t.Add(10 * time.Minute) {
		values = append(values, store.ResourceValues{ResourceID: id, TS: t, Values: map[string]any{"temperature": -3.0, "dewpoint": -4.0, "pavement1.surface_temperature": -2.0}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}

	one := "/api/v1/resources/" + road + "/stretches"
	r = viewer.must(200, "GET", one, nil)
	list := r["stretches"].([]any)
	if r["enabled"] != true || r["problem"] != nil || r["at"] == nil || len(list) != 4 {
		t.Fatal(r["problem"], len(list))
	}
	last := list[3].(map[string]any)
	if last["bridge"] != true || len(last["road"].([]any)) != 25 || len(last["reason"].([]any)) != 25 || last["km"].(float64) > 4 {
		t.Fatal(last)
	}
	neighbour.must(404, "GET", one, nil)
	r = viewer.must(200, "GET", "/api/v1/stretches?workspace="+ws, nil)
	if all := r["roads"].([]any); len(all) != 2 {
		t.Fatal(r)
	} else if s := all[0].(map[string]any)["stretches"].([]any)[0].(map[string]any); len(s["codes"].(string)) != 25 || strings.Trim(s["codes"].(string), "0123456") != "" || s["unsure"] != nil {
		t.Fatal(s)
	}
	if r := neighbour.must(200, "GET", "/api/v1/stretches", nil); len(r["roads"].([]any)) != 0 {
		t.Fatal(r)
	}

	// A share of the asset shows the forecast, one of other streams does not.
	share := func(streams ...string) string {
		return admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": road, "granteeKind": "workspace", "granteeId": other,
			"permissions": []string{"view", "read_data"}, "streams": streams})["id"].(string)
	}
	share("service.hours_since_plowed")
	neighbour.must(403, "GET", one, nil)
	if r := neighbour.must(200, "GET", "/api/v1/stretches", nil); len(r["roads"].([]any)) != 0 {
		t.Fatal(r)
	}
	share(stretchStream)
	neighbour.must(200, "GET", one, nil)
	if r := neighbour.must(200, "GET", "/api/v1/stretches", nil); len(r["roads"].([]any)) != 1 {
		t.Fatal(r)
	}
}
