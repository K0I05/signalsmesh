package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestWasteAreas(t *testing.T) {
	e := newEnv(t, "api_waste")
	ws, far := e.workspace("Parks", "parks"), e.workspace("Far", "far")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(far, "admin")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }
	put := func(id string, v map[string]any) {
		t.Helper()
		editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", v)
	}
	bin := func(ws, name string, lon, before, fill float64) string {
		t.Helper()
		id, _ := e.device(ws, name, map[string]string{"waste": "park"}, "")
		if lon != 0 {
			put(id, map[string]any{"latitude": 44.6, "longitude": lon})
		}
		if err := e.db.WriteMany(t.Context(), []store.ResourceValues{
			{ResourceID: id, TS: now.Add(-49 * time.Hour), Values: map[string]any{"fill": before}},
			{ResourceID: id, TS: now.Add(-time.Hour), Values: map[string]any{"fill": fill}}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	third := bin(ws, "=Pier", -63.53, 60, 85)
	first := bin(ws, "Gate", -63.51, 65, 90)
	soon := bin(ws, "Pond", -63.52, 50, 70) // 10 a day: at 80 % in 23 hours
	bin(ws, "Hill", -63.60, 10, 12)
	lost := bin(ws, "Yard", 0, 65, 88)
	bin(far, "Elsewhere", 0, 65, 90)
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Waterfront"})["id"].(string)
	viewer.must(403, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"waste": map[string]any{}})
	editor.must(400, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"waste": map[string]any{"stream": "fill"}})
	put(id, map[string]any{"waste": map[string]any{"enabled": true, "bins": map[string]any{"waste": "park"}, "stream": "fill", "start": []float64{44.6, -63.5}}})
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := viewer.must(200, "GET", "/api/v1/waste-areas?workspace="+ws, nil)["items"].([]any)
	if s := list[0].(map[string]any)["state"].(map[string]any); len(list) != 1 || s["bins"] != 5.0 || s["due"] != 3.0 || s["soon"] != 4.0 {
		t.Fatal(list)
	}
	path := "/api/v1/waste-areas/" + id
	v := viewer.must(200, "GET", path, nil)
	r := v["round"].(map[string]any)
	stops := r["stops"].([]any)
	// Out along the road and back, about 2 x 2.4 km. All of them are 2 x 7.9 km.
	if len(stops) != 3 || !strings.Contains(first+third, stops[0].(string)) || stops[1] != soon || r["nowhere"].([]any)[0] != lost ||
		r["metres"].(float64) < 4700 || r["metres"].(float64) > 4800 || r["all"].(float64) < 15700 || r["all"].(float64) > 15900 || len(v["bins"].([]any)) != 5 || v["canEdit"] != false || v["pending"] != nil {
		t.Fatal(v)
	}
	if r := viewer.must(200, "GET", path+"?ahead=0", nil)["round"].(map[string]any); len(r["stops"].([]any)) != 2 || r["ahead"] != 0.0 {
		t.Fatal(r)
	}
	viewer.must(400, "GET", path+"?ahead=99", nil)
	if code, text := viewer.raw("GET", path+"/round.csv?ahead=0", ""); code != 200 || strings.Count(text, "\n") != 4 || !strings.Contains(text, "3,Yard,88,,") || !strings.Contains(text, ",'=Pier,85,44.600000,-63.530000") {
		t.Fatal(code, text)
	}
	if code, text := viewer.raw("GET", path+"/emptied.csv", ""); code != 200 || strings.Count(text, "\n") != 1 {
		t.Fatal(code, text)
	}
	neighbour.must(404, "GET", path, nil)
	e.member(ws, "admin").must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": far, "permissions": []string{"view", "read_data"}})
	for _, p := range []string{"", "/round.csv", "/emptied.csv"} {
		neighbour.must(403, "GET", path+p, nil)
	}
}
