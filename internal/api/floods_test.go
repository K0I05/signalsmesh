package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestFloodPlaces(t *testing.T) {
	e := newEnv(t, "api_floods")
	ws, far := e.workspace("Roads", "roads"), e.workspace("Far", "far")
	editor, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(far, "admin")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }
	sensor, _ := e.device(ws, "Brook level", nil, "")
	theirs, _ := e.device(far, "Far level", nil, "")
	var values []store.ResourceValues
	for at := now.Add(-9 * time.Hour); !at.After(now); at = at.Add(3 * time.Minute) {
		v := 0.5
		if h := now.Sub(at).Hours(); h > 6 && h < 7 {
			v = 2.2
		}
		values = append(values, store.ResourceValues{ResourceID: sensor, TS: at, Values: map[string]any{"level": v}}, store.ResourceValues{ResourceID: theirs, TS: at, Values: map[string]any{"level": 7.7}})
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	place := func(name string) string {
		return editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": name})["id"].(string)
	}
	set := func(code int, by client, id string, change map[string]any) {
		t.Helper()
		setup := map[string]any{"enabled": true, "device": sensor, "stream": "level", "unit": "m", "road": 2}
		for k, v := range change {
			setup[k] = v
		}
		by.must(code, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"flood": setup, "latitude": 44.6, "longitude": -63.5})
	}
	id, wrong, bare := place("Mill Brook"), place("Elsewhere"), place("Office")
	set(403, viewer, id, nil)
	for _, bad := range []map[string]any{{"unit": "miles"}, {"road": "high"}, {"watch": 2.5}, {"lead": 1}, {"stream": ""}, {"reads": "smell"}} {
		set(400, editor, id, bad)
	}
	set(200, editor, id, nil)
	set(200, editor, wrong, map[string]any{"device": theirs})
	if err := e.eng.RunRoads(t.Context()); err != nil {
		t.Fatal(err)
	}

	list := viewer.must(200, "GET", "/api/v1/floods?workspace="+ws, nil)["items"].([]any)
	if len(list) != 2 {
		t.Fatal(list)
	}
	other, mine := list[0].(map[string]any), list[1].(map[string]any)
	if s := mine["state"].(map[string]any); s["height"] != 0.5 || s["level"] != 0.0 || mine["position"].([]any)[0] != 44.6 {
		t.Fatal(mine)
	}
	// A sensor of somebody else gives nothing away.
	if other["state"] != nil || !strings.Contains(other["problem"].(string), "another workspace") {
		t.Fatal(other)
	}
	one := "/api/v1/floods/" + id
	v := viewer.must(200, "GET", one, nil)
	events := v["events"].([]any)
	if len(events) != 1 || events[0].(map[string]any)["peak"] != 2.2 || v["canEdit"] != false || v["names"].(map[string]any)[sensor] != "Brook level" {
		t.Fatal(v)
	}
	if code, text := viewer.raw("GET", one+"/events.csv", ""); code != 200 || strings.Count(text, "\n") != 2 || !strings.Contains(text, ",2.20,") {
		t.Fatal(code, text)
	}
	viewer.must(404, "GET", "/api/v1/floods/"+bare, nil)
	viewer.must(404, "GET", "/api/v1/floods/nonsense", nil)

	// People elsewhere see nothing, and with a share the streams alone.
	neighbour.must(404, "GET", one, nil)
	if l := neighbour.must(200, "GET", "/api/v1/floods", nil)["items"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	e.member(ws, "admin").must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": far, "permissions": []string{"view", "read_data"}})
	neighbour.must(403, "GET", one, nil)
	neighbour.must(403, "GET", one+"/events.csv", nil)
}
