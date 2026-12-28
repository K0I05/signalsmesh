package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestVehicles(t *testing.T) {
	e := newEnv(t, "api_vehicles")
	ws, other := e.workspace("Roads", "roads"), e.workspace("Partner", "partner")
	editor, viewer, partner := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer")
	id, tok := e.device(ws, "Plow 12", map[string]string{"kind": "vehicle"}, "")
	_, plain := e.device(ws, "Thermometer", nil, "")
	e.ingest(plain, map[string]any{"values": map[string]any{"latitude": 45, "longitude": -63}})

	items := func(c client, path string) []any {
		t.Helper()
		return c.must(200, "GET", path, nil)["items"].([]any)
	}
	if n := len(items(editor, "/api/v1/vehicles")); n != 0 {
		t.Fatalf("%d vehicles before there is one", n)
	}
	editor.must(400, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"vehicle": map[string]any{"wheels": 4}})
	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"vehicle": map[string]any{"kind": "plow", "plate": "P-12"}})
	one := func(c client) map[string]any {
		t.Helper()
		list := items(c, "/api/v1/vehicles?workspace="+ws)
		if len(list) != 1 {
			t.Fatalf("%d vehicles", len(list))
		}
		return list[0].(map[string]any)
	}
	if v := one(viewer); v["state"] != "none" || v["setup"].(map[string]any)["plate"] != "P-12" {
		t.Fatalf("%v", v)
	}

	// Its tracker.
	path := "/api/v1/devices/" + id + "/tracker"
	viewer.must(403, "PUT", path, map[string]any{"imei": "356307042441013"})
	editor.must(400, "PUT", path, map[string]any{"imei": "356307042441014"})
	editor.must(204, "PUT", path, map[string]any{"imei": "356307042441013"})
	id2, _ := e.device(ws, "Plow 13", nil, "")
	editor.must(409, "PUT", "/api/v1/devices/"+id2+"/tracker", map[string]any{"imei": "356307042441013"})
	if v := one(editor); v["tracker"].(map[string]any)["imei"] != "356307042441013" {
		t.Fatalf("%v", v)
	}
	editor.must(204, "DELETE", path, nil)
	editor.must(404, "DELETE", path, nil)

	// A road, and a drive along it.
	road := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Main Street", "labels": map[string]string{"kind": "road-segment"}})
	if r, ok := road["asset"].(map[string]any); ok {
		road = r
	}
	roadID := road["id"].(string)
	editor.must(200, "PUT", "/api/v1/resources/"+roadID+"/attributes/server", map[string]any{"path": []any{[]any{45, -63}, []any{45, -62.98}}, "oneway": true})
	now := time.Now().UTC().Truncate(time.Second)
	at := now.Add(-20 * time.Minute)
	for m := -200.0; m <= 1800; m += 100 {
		e.ingest(tok, map[string]any{"ts": at.Format(time.RFC3339), "values": map[string]any{"latitude": 45, "longitude": -63 + m/78627, "speed": 36, "heading": 90,
			"ignition": true, "plow.down": true, "spreader.on": true, "spreader.rate": 100, "spreader.material": "salt"}})
		at = at.Add(10 * time.Second)
	}
	for i := range 6 { // the last day of a new vehicle, some hours at a time
		e.eng.Now = func() time.Time { return time.Now().Add(time.Duration(i) * time.Minute) }
		if err := e.eng.RunVehicles(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if v := one(viewer); v["state"] != "parked" && v["state"] != "stopped" || v["plow"] != true || v["rate"] != 100.0 || v["material"] != "salt" {
		t.Fatalf("%v", v)
	}
	e.ingest(tok, map[string]any{"values": map[string]any{"latitude": 45, "longitude": -62.9, "speed": 50, "heading": 90, "plow.down": false}})
	if v := one(viewer); v["state"] != "moving" || v["plow"] != false || v["speed"] != 50.0 {
		t.Fatalf("%v", v)
	}

	trips := viewer.must(200, "GET", "/api/v1/devices/"+id+"/trips", nil)
	if list := trips["trips"].([]any); len(list) == 0 || len(trips["track"].([]any)) < 10 {
		t.Fatalf("%v", trips)
	}
	viewer.must(400, "GET", "/api/v1/devices/"+id+"/trips?from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z", nil)

	service := items(viewer, "/api/v1/road-service?workspace="+ws)
	if len(service) != 1 {
		t.Fatalf("%v", service)
	}
	if s := service[0].(map[string]any); s["plowedAt"] == nil || s["treatedAt"] == nil || s["lastVehicle"] != "Plow 12" || s["sums"].(map[string]any)["passes"] != 1.0 {
		t.Fatalf("%v", s)
	}
	if list := items(viewer, "/api/v1/road-service/"+roadID); len(list) != 1 || list[0].(map[string]any)["vehicle"] != "Plow 12" {
		t.Fatalf("%v", list)
	}

	// The partner sees nothing, then only what is shared: where it is, from
	// now on.
	if n := len(items(partner, "/api/v1/vehicles")); n != 0 {
		t.Fatalf("%d vehicles without a share", n)
	}
	partner.must(404, "GET", "/api/v1/vehicles?workspace="+ws, nil)
	partner.must(404, "GET", "/api/v1/devices/"+id+"/trips", nil)
	partner.must(404, "GET", "/api/v1/road-service/"+roadID, nil)
	if n := len(items(partner, "/api/v1/road-service")); n != 0 {
		t.Fatalf("%d roads", n)
	}
	share := now.Add(-5 * time.Minute)
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other,
		"permissions": []string{"view", "read_data"}, "streams": []string{"latitude", "longitude", "speed", "heading"}, "dataFrom": share.Format(time.RFC3339)})
	list := items(partner, "/api/v1/vehicles")
	if len(list) != 1 {
		t.Fatalf("%d shared vehicles", len(list))
	}
	if v := list[0].(map[string]any); v["state"] != "moving" || v["plow"] != nil || v["rate"] != nil || v["setup"] != nil || v["tracker"] != nil {
		t.Fatalf("a share of its position gives %v", v)
	}
	q := url.Values{"from": {now.Add(-time.Hour).Format(time.RFC3339)}}
	shared := partner.must(200, "GET", "/api/v1/devices/"+id+"/trips?"+q.Encode(), nil)
	if track := shared["track"].([]any); len(track) != 1 {
		t.Fatalf("the share reaches back: %v", track)
	}
	if strings.Contains(trips["from"].(string), "0001") {
		t.Fatal(trips["from"])
	}
}
