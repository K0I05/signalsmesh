package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestParkingPlaces(t *testing.T) {
	e := newEnv(t, "api_parking")
	ws, far := e.workspace("Streets", "streets"), e.workspace("Far", "far")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(far, "admin")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }
	one, _ := e.device(ws, "Space 1", map[string]string{"parking": "church"}, "")
	two, _ := e.device(ws, "Space 2", map[string]string{"parking": "church", "space": "accessible"}, "")
	other, _ := e.device(far, "Space 3", map[string]string{"parking": "church"}, "")
	var values []store.ResourceValues
	for id, v := range map[string]string{one: "occupied", two: "vacant", other: "occupied"} {
		values = append(values, store.ResourceValues{ResourceID: id, TS: now.Add(-5 * time.Hour), Values: map[string]any{"state": v}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Church Street"})["id"].(string)
	setup := map[string]any{"enabled": true, "spaces": 2, "sensors": map[string]any{"parking": "church"}, "stream": "state", "limit": 60}
	set := "/api/v1/resources/" + id + "/attributes/server"
	viewer.must(403, "PUT", set, map[string]any{"parking": setup})
	editor.must(400, "PUT", set, map[string]any{"parking": map[string]any{"spaces": 0}})
	editor.must(200, "PUT", set, map[string]any{"parking": setup, "latitude": 44.6, "longitude": -63.5})
	for range 9 {
		if err := e.eng.RunRoads(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	list := viewer.must(200, "GET", "/api/v1/parkings?workspace="+ws, nil)["items"].([]any)
	if len(list) != 1 {
		t.Fatal(list)
	}
	// Sensors with the same label elsewhere do not count.
	if s := list[0].(map[string]any)["state"].(map[string]any); s["free"] != 1.0 || s["known"] != 2.0 || s["over"] != 1.0 {
		t.Fatal(s)
	}
	path := "/api/v1/parkings/" + id
	v := viewer.must(200, "GET", path, nil)
	spaces := v["spaces"].([]any)
	if len(spaces) != 2 || spaces[0].(map[string]any)["taken"] != true || spaces[0].(map[string]any)["until"] == nil || spaces[1].(map[string]any)["taken"] != false ||
		spaces[1].(map[string]any)["kind"] != "accessible" || v["canEdit"] != false || len(v["week"].([]any)) != 7 || len(v["hours"].([]any)) < 4 || v["pending"] != nil {
		t.Fatal(v)
	}
	if code, text := viewer.raw("GET", path+"/hours.csv", ""); code != 200 || strings.Count(text, "\n") < 5 || !strings.Contains(text, ",50.0,0,60,0") {
		t.Fatal(code, text)
	}
	viewer.must(400, "GET", path+"/hours.csv?from=yesterday", nil)
	neighbour.must(404, "GET", path, nil)
	e.member(ws, "admin").must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": far, "permissions": []string{"view", "read_data"}})
	neighbour.must(403, "GET", path, nil)
	neighbour.must(403, "GET", path+"/hours.csv", nil)
}
