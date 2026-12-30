package api

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestFloors(t *testing.T) {
	e := newEnv(t, "api_floors")
	ws, other := e.workspace("Town", "town"), e.workspace("Neighbour", "neighbour")
	editor, second, viewer, neighbour := e.member(ws, "editor"), e.member(ws, "admin"), e.member(ws, "viewer"), e.member(other, "editor")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }
	stat, _ := e.device(ws, "Thermostat", nil, "")
	theirs, _ := e.device(other, "Their thermostat", nil, "")
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Library"})["id"].(string)
	setup := func(more map[string]any) {
		b := map[string]any{"enabled": true, "type": "library", "tz": "UTC", "hours": []any{map[string]any{"days": []int{1, 2, 3, 4, 5, 6, 7}, "from": "00:00", "to": "24:00"}}}
		for k, v := range more {
			b[k] = v
		}
		editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"building": b})
	}
	setup(nil)
	say := func(temperature, setpoint float64) {
		if err := e.db.WriteMany(t.Context(), []store.ResourceValues{{ResourceID: stat, TS: now, Values: map[string]any{"temperature": temperature, "setpoint": setpoint, "co2": 1250.0}}}); err != nil {
			t.Fatal(err)
		}
	}
	say(18.4, 20)

	floors := "/api/v1/buildings/" + id + "/floors"
	room := func(device string) map[string]any {
		return map[string]any{"name": "Reading room", "corners": [][]float64{{0, 0}, {0.5, 0}, {0.5, 1}}, "inside": map[string]any{"device": device, "stream": "temperature"},
			"setpoint": map[string]any{"device": device, "stream": "setpoint", "min": 16, "max": 23}}
	}
	ground := func(rooms ...any) map[string]any { return map[string]any{"name": "Ground floor", "rooms": rooms} }
	viewer.must(403, "POST", floors, ground(room(stat)))
	neighbour.must(404, "POST", floors, ground())
	editor.must(400, "POST", floors, ground(room(theirs)))
	editor.must(400, "POST", floors, ground(room(stat), room(stat)))
	air := room(stat)
	air["air"] = map[string]any{"device": theirs, "stream": "co2"}
	editor.must(400, "POST", floors, ground(air))
	editor.must(400, "POST", floors, ground(map[string]any{"name": "x", "corners": [][]float64{{0, 0}, {2, 0}, {1, 1}}}))
	floor := editor.must(201, "POST", floors, ground(room(stat)))["id"].(string)

	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 40, 20))); err != nil {
		t.Fatal(err)
	}
	one := floors + "/" + floor
	if code, _ := editor.raw("PUT", one+"/picture", "<svg/>"); code != 400 {
		t.Fatal(code)
	}
	if code, _ := viewer.raw("PUT", one+"/picture", pic.String()); code != 403 {
		t.Fatal(code)
	}
	if code, text := editor.raw("PUT", one+"/picture", pic.String()); code != 204 {
		t.Fatal(code, text)
	}
	if code, text := viewer.raw("GET", one+"/picture", ""); code != 200 || text != pic.String() {
		t.Fatal(code)
	}
	neighbour.must(404, "GET", one+"/picture", nil)
	look := func() map[string]any {
		t.Helper()
		v := viewer.must(200, "GET", floors, nil)
		f := v["items"].([]any)[0].(map[string]any)
		if v["inUse"] != true || f["width"] != 40.0 || f["name"] != "Ground floor" {
			t.Fatal(v)
		}
		return f["rooms"].([]any)[0].(map[string]any)
	}
	if r := look(); r["temperature"] != 18.4 || r["set"] != 20.0 || r["co2"] != 1250.0 || r["asked"] != nil {
		t.Fatal(r)
	}

	// And as it was two hours ago, before the setpoint was ever reported.
	if err := e.db.WriteMany(t.Context(), []store.ResourceValues{{ResourceID: stat, TS: now.Add(-3 * time.Hour), Values: map[string]any{"temperature": 15.5}}}); err != nil {
		t.Fatal(err)
	}
	then := viewer.must(200, "GET", floors+"?at="+now.Add(-2*time.Hour).Format(time.RFC3339), nil)
	if r := then["items"].([]any)[0].(map[string]any)["rooms"].([]any)[0].(map[string]any); r["temperature"] != 15.5 || r["set"] != nil {
		t.Fatal(r)
	}
	if r := look(); r["temperature"] != 18.4 {
		t.Fatal(r)
	}

	// Anybody of the workspace asks, and somebody else approves.
	ask := "/api/v1/buildings/" + id + "/setpoints"
	want := func(value float64, more ...any) map[string]any {
		m := map[string]any{"floor": floor, "room": "Reading room", "value": value, "reason": "story hour"}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	neighbour.must(404, "POST", ask, want(21))
	viewer.must(400, "POST", ask, want(24))
	viewer.must(404, "POST", ask, want(21, "room", "Attic"))
	viewer.must(400, "POST", ask, want(21, "until", now.Add(-time.Hour)))
	first := viewer.must(201, "POST", ask, want(22))
	if first["canDecide"] != false || first["mine"] != true {
		t.Fatal(first)
	}
	viewer.must(409, "POST", ask, want(21))
	a := func(v map[string]any, what string) string {
		return "/api/v1/approvals/" + v["id"].(string) + "/" + what
	}
	viewer.must(403, "POST", a(first, "approve"), map[string]any{})
	viewer.must(200, "POST", a(first, "reject"), map[string]any{}) // takes it back

	commands := func() []any {
		return editor.must(200, "GET", "/api/v1/devices/"+stat+"/commands", nil)["items"].([]any)
	}
	until := now.Add(3 * time.Hour)
	evening := editor.must(201, "POST", ask, want(22, "until", until))
	editor.must(403, "POST", a(evening, "approve"), map[string]any{})
	second.must(400, "POST", a(evening, "approve"), map[string]any{"params": map[string]any{"stream": "setpoint", "value": 40}})
	if len(commands()) != 0 || look()["asked"] == nil {
		t.Fatal("sent without an answer")
	}
	second.must(200, "POST", a(evening, "approve"), map[string]any{})
	if l := commands(); len(l) != 1 || l[0].(map[string]any)["params"].(map[string]any)["value"] != 22.0 {
		t.Fatal(l)
	}
	say(19, 22)
	if r := look(); r["asked"] != nil || r["changed"] == nil {
		t.Fatal(r)
	}

	// A longer one follows it, and still goes back to what was before both.
	now = now.Add(time.Hour)
	longer := second.must(201, "POST", ask, want(21, "until", until.Add(time.Hour)))
	editor.must(200, "POST", a(longer, "approve"), map[string]any{})
	run := func() {
		t.Helper()
		if err := e.eng.RunRoads(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	now = until.Add(time.Minute)
	run()
	if n := len(commands()); n != 2 {
		t.Fatal(n)
	}
	now = until.Add(time.Hour)
	run()
	run()
	if l := commands(); len(l) != 3 || l[0].(map[string]any)["params"].(map[string]any)["value"] != 20.0 {
		t.Fatal(l)
	}
	if r := look(); r["changed"] != nil {
		t.Fatal(r)
	}

	// One that stays, approved by the same person where the building allows it.
	setup(map[string]any{"alone": true})
	stays := editor.must(201, "POST", ask, want(19))
	editor.must(200, "POST", a(stays, "approve"), map[string]any{})
	if r := look(); r["changed"] != nil || r["asked"] != nil {
		t.Fatal(r)
	}
	// Nobody answers.
	late := viewer.must(201, "POST", ask, want(18))
	now = now.Add(25 * time.Hour)
	run()
	if v := viewer.must(200, "GET", "/api/v1/approvals/"+late["id"].(string), nil); v["status"] != "expired" {
		t.Fatal(v)
	}
	editor.must(204, "DELETE", one, nil)
	viewer.must(404, "GET", one+"/picture", nil)
}
