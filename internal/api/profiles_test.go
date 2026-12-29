package api

import (
	"strings"
	"testing"
)

// TestConnectionProfiles checks that a change of a type's connection reaches
// the devices that follow it, and no others.
func TestConnectionProfiles(t *testing.T) {
	e := newEnvWith(t, "api_profiles", Options{Sealer: testSealer(t), LoRaWAN: &LoRaWANInfo{Region: "US915", Addr: ":1700"}})
	ws := e.workspace("Plant", "plant")
	node := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "Pump house"})["node"].(map[string]any)["id"].(string)
	type m = map[string]any
	points := func(stream string) []any { return []any{m{"stream": stream, "table": "holding", "address": 0}} }

	conn := func(stream, quiet string) m {
		return m{"edge": m{"section": "modbus", "spec": m{"address": "10.9.9.9", "every": "5s", "points": points(stream)}}, "quietAfter": quiet}
	}
	body := func(c m) m { return m{"name": "Meter", "spec": m{"streams": []any{}, "connection": c}} }
	made := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", body(conn("power", "10m")))
	typ := "/api/v1/device-types/" + made["id"].(string)
	if s := jsonText(made); strings.Contains(s, "10.9.9.9") {
		t.Fatalf("a type keeps no address: %s", s)
	}
	e.root.must(400, "PUT", typ, body(m{"quietAfter": "soon"}))
	e.root.must(400, "PUT", typ, body(m{"edge": m{"section": "modbus", "spec": m{"points": []any{m{"stream": "x", "table": "nope"}}}}}))
	e.root.must(400, "PUT", typ, body(m{"edge": m{"section": "beacons", "spec": m{}}}))

	add := func(name, address, stream string) string {
		t.Helper()
		return e.root.must(201, "POST", "/api/v1/edge-nodes/"+node+"/devices", m{"section": "modbus", "name": name, "deviceTypeId": made["id"],
			"spec": m{"address": address, "unit": 4, "every": "5s", "points": points(stream)}})["id"].(string)
	}
	a, b, own := add("a", "10.0.0.1", "power"), add("b", "10.0.0.2", "power"), add("own", "10.0.0.3", "other")
	differs := func(id string) string {
		t.Helper()
		p := e.root.must(200, "GET", "/api/v1/devices/"+id+"/connection", nil)["profile"].(m)
		return jsonText(p["differs"])
	}
	if differs(a) != `["times"]` || differs(own) != `["edge","times"]` {
		t.Fatalf("differs: %s, %s", differs(a), differs(own))
	}
	apply := func(ids ...string) m { return e.root.must(200, "POST", typ+"/apply", m{"ids": ids}) }
	if r := apply(a, b); r["changed"] != 2.0 || differs(a) != `[]` {
		t.Fatalf("applied: %v, %s", r, differs(a))
	}

	// A new register map reaches a and b, which keep their addresses.
	r := e.root.must(200, "PUT", typ, body(conn("energy", "20m")))["applied"].(m)
	if r["changed"] != 2.0 || len(r["skipped"].([]any)) != 0 {
		t.Fatalf("applied: %v", r)
	}
	spec := func(id string) string {
		return jsonText(e.root.must(200, "GET", "/api/v1/devices/"+id+"/edge", nil)["device"].(m)["spec"])
	}
	if s := spec(a); !strings.Contains(s, `"10.0.0.1"`) || !strings.Contains(s, `"unit":4`) || !strings.Contains(s, `"energy"`) {
		t.Fatalf("a: %s", s)
	}
	if s := spec(own); !strings.Contains(s, `"other"`) {
		t.Fatalf("own was changed: %s", s)
	}
	if l := e.root.must(200, "GET", "/api/v1/devices/"+a, nil)["labels"].(m); l["quiet_after"] != "20m" {
		t.Fatalf("labels: %v", l)
	}
	if apply(own); differs(own) != `[]` || !strings.Contains(spec(own), `"10.0.0.3"`) {
		t.Fatalf("own after it was asked for: %s", spec(own))
	}

	// Who may: editors change streams and times, but not what an edge node
	// reads. Viewers change nothing.
	ed, vi := e.member(ws, "editor"), e.member(ws, "viewer")
	ed.must(403, "PUT", typ, body(conn("power", "20m")))
	ed.must(200, "PUT", typ, body(conn("energy", "30m")))
	if r := ed.must(200, "POST", typ+"/apply", m{"ids": []string{a}}); len(r["skipped"].([]any)) != 0 {
		t.Fatalf("nothing to change, so nothing to skip: %v", r)
	}
	e.root.must(200, "PUT", "/api/v1/edge-nodes/"+node+"/devices/"+a, m{"section": "modbus", "spec": m{"address": "10.0.0.1", "points": points("mine")}})
	if r := ed.must(200, "POST", typ+"/apply", m{"ids": []string{a}}); len(r["skipped"].([]any)) != 1 || !strings.Contains(spec(a), "mine") {
		t.Fatalf("an editor changed what an edge node reads: %v", r)
	}
	if r := vi.must(200, "POST", typ+"/apply", m{"ids": []string{a}}); r["changed"] != 0.0 {
		t.Fatalf("a viewer changed something: %v", r)
	}

	// LoRaWAN: the class and payload format, while keys stay.
	lora, _ := e.device(ws, "soil", nil, made["id"].(string))
	e.root.must(200, "PUT", "/api/v1/devices/"+lora+"/lorawan", m{"devEui": "0004A30B001C0530", "appKey": "2B7E151628AED2A6ABF7158809CF4F3C", "class": "C", "codec": m{"format": "cayenne"}})
	with := func(format string) m { return m{"lorawan": m{"class": "C", "codec": m{"format": format}}} }
	e.root.must(200, "PUT", typ, body(with("cayenne")))
	if differs(lora) != `[]` {
		t.Fatalf("soil differs: %s", differs(lora))
	}
	e.root.must(200, "PUT", typ, body(with("hex")))
	if l := e.root.must(200, "GET", "/api/v1/devices/"+lora+"/lorawan", nil); l["codec"].(m)["format"] != "hex" || l["devEui"] != "0004A30B001C0530" {
		t.Fatalf("soil: %v", l)
	}

	// A bundle without a profile leaves the one that is there.
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/apply", m{"apiVersion": "signalsmesh/v1", "deviceTypes": []any{m{"name": "Meter", "spec": m{"streams": []any{}}}}})
	if s := jsonText(e.root.must(200, "GET", typ, nil)); !strings.Contains(s, `"lorawan"`) {
		t.Fatalf("the bundle took the profile away: %s", s)
	}
}
