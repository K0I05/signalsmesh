package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTagsAndInterlocks(t *testing.T) {
	e := newEnv(t, "api_tags")
	ws, other := e.workspace("Plant", "plant"), e.workspace("Other", "other")
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", obj{"name": "Mixer", "spec": obj{"commands": []any{
		obj{"name": "run", "interlocks": []any{obj{"allow": "level > 20", "when": "params.value == true", "message": "The tank is too low"}}},
		obj{"name": "beep"}}}})["id"].(string)
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/device-types", obj{"name": "Bad", "spec": obj{"commands": []any{
		obj{"name": "run", "interlocks": []any{obj{"allow": "level >"}}}}}})
	pump, token := e.device(ws, "Pump 1", nil, typ)
	viewer, editor, second, admin, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "editor"), e.member(ws, "admin"), e.member(other, "admin")
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", obj{"email": "editor-" + other + "@test", "role": "editor"})
	path := "/api/v1/devices/" + pump
	send := func(want int, name string, on bool) obj {
		t.Helper()
		return editor.must(want, "POST", path+"/commands", obj{"name": name, "params": obj{"value": on}, "reason": "morning start"})
	}

	// The interlock: unknown, too low, and then fine.
	if m := send(409, "run", true)["error"].(string); !strings.Contains(m, "The tank is too low (level is not known)") {
		t.Error(m)
	}
	send(201, "run", false)
	device := e.as("Device " + token)
	device.must(202, "POST", "/api/v1/ingest", obj{"level": 10})
	send(409, "run", true)
	device.must(202, "POST", "/api/v1/ingest", obj{"level": 50})
	if c := send(201, "run", true); c["reason"] != "morning start" || c["expiresAt"].(string) > time.Now().Add(6*time.Minute).UTC().Format(time.RFC3339) {
		t.Errorf("an interlock should shorten the wait: %v", c)
	}
	if v := editor.must(200, "GET", path+"/control", nil); len(v["interlocks"].([]any)) != 1 || v["canCommand"] != true {
		t.Errorf("%v", v)
	}
	if v := viewer.must(200, "GET", path+"/control", nil); len(v["interlocks"].([]any)) != 0 || v["canCommand"] != false {
		t.Errorf("%v", v)
	}

	// Tags.
	tag := obj{"kind": "stop", "note": "Working on the shaft"}
	viewer.must(403, "POST", path+"/tags", tag)
	outsider.must(404, "POST", path+"/tags", tag)
	outsider.must(404, "GET", path+"/control", nil)
	editor.must(400, "POST", path+"/tags", obj{"kind": "stop"})
	editor.must(400, "POST", path+"/tags", obj{"kind": "x", "note": "y"})
	caution := editor.must(201, "POST", path+"/tags", obj{"kind": "caution", "note": "Noisy"})["tag"].(obj)["id"].(string)
	send(201, "beep", true)
	set := editor.must(201, "POST", path+"/tags", tag)
	if set["cancelled"] != 3.0 {
		t.Errorf("unanswered commands should be cancelled: %v", set)
	}
	stop := set["tag"].(obj)["id"].(string)
	if m := send(409, "beep", true)["error"].(string); !strings.Contains(m, "Working on the shaft") {
		t.Error(m)
	}
	admin.must(409, "PUT", "/api/v1/resources/"+pump+"/attributes/shared", obj{"speed": 3})
	admin.must(200, "PUT", "/api/v1/resources/"+pump+"/attributes/server", obj{"speed": 3})
	if n := len(items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/tags", nil))); n != 2 {
		t.Errorf("%d tags", n)
	}
	outsider.must(404, "GET", "/api/v1/workspaces/"+ws+"/tags", nil)
	second.must(403, "POST", "/api/v1/tags/"+stop+"/remove", obj{})
	outsider.must(404, "POST", "/api/v1/tags/"+stop+"/remove", obj{})
	admin.must(204, "POST", "/api/v1/tags/"+stop+"/remove", obj{"note": "Done"})
	editor.must(204, "POST", "/api/v1/tags/"+caution+"/remove", nil)
	editor.must(404, "POST", "/api/v1/tags/"+caution+"/remove", nil)
	send(201, "beep", true)

	// All of it is in the log.
	base := "/api/v1/workspaces/" + ws + "/log"
	log := func(q string) []map[string]any { t.Helper(); return items(viewer.must(200, "GET", base+"?"+q, nil)) }
	if all := log(""); len(all) != 8 || all[0]["kind"] != "command" || !strings.Contains(all[0]["text"].(string), "morning start") {
		t.Errorf("%d %v", len(all), all)
	}
	if n := len(log("kind=tag&q=" + url.QueryEscape("shaft"))); n != 2 {
		t.Errorf("%d about the shaft", n)
	}
	seen, after := 0, ""
	for page := 0; page < 9; page++ {
		v := viewer.must(200, "GET", base+"?limit=2&after="+url.QueryEscape(after), nil)
		seen += len(items(v))
		if after = v["next"].(string); after == "" {
			break
		}
	}
	if seen != 8 {
		t.Errorf("paging gave %d", seen)
	}
}

func TestOperatorLogNotes(t *testing.T) {
	e := newEnv(t, "api_log")
	ws, other := e.workspace("Plant", "plant"), e.workspace("Other", "other")
	pump, _ := e.device(ws, "Pump 1", nil, "")
	theirs, _ := e.device(other, "Theirs", nil, "")
	viewer, editor, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")
	base := "/api/v1/workspaces/" + ws + "/log"
	viewer.must(403, "POST", base, obj{"text": "x"})
	outsider.must(404, "POST", base, obj{"text": "x"})
	outsider.must(404, "GET", base, nil)
	outsider.must(404, "GET", base+".csv", nil)
	editor.must(400, "POST", base, obj{"text": " "})
	editor.must(400, "POST", base, obj{"text": "x", "deviceId": theirs})
	editor.must(204, "POST", base, obj{"text": "Heard a noise", "deviceId": pump})
	editor.must(204, "POST", base, obj{"text": "Watch pump 1", "handover": true})
	editor.must(204, "POST", base, obj{"text": "=1+1"})
	v := viewer.must(200, "GET", base, nil)
	if len(items(v)) != 3 || v["handover"].(obj)["text"] != "Watch pump 1" {
		t.Errorf("%v", v)
	}
	if n := len(items(viewer.must(200, "GET", base+"?device="+pump, nil))); n != 1 {
		t.Errorf("%d for the pump", n)
	}
	viewer.must(400, "GET", base+"?kind=x", nil)
	viewer.must(400, "GET", base+"?after=x", nil)
	viewer.must(400, "GET", base+"?from=2020-01-01T00:00:00Z", nil)
}

func TestShelving(t *testing.T) {
	e := newEnv(t, "api_shelve")
	ws, other := e.workspace("Plant", "plant"), e.workspace("Other", "other")
	pump, _ := e.device(ws, "Pump 1", nil, "")
	viewer, editor, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")
	var alarm string
	if err := e.dbQueryRow(`WITH r AS (INSERT INTO alarm_rules (workspace_id, name, spec) VALUES ('`+ws+`', 'Hot', '{}') RETURNING id)
		INSERT INTO alarms (rule_id, workspace_id, resource_id, severity, raised_at) SELECT id, '`+ws+`', '`+pump+`', 'major', now() FROM r RETURNING id::text`, &alarm); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/alarms/" + alarm
	count := func() any {
		return items(viewer.must(200, "GET", "/api/v1/devices?activity=true&workspace="+ws, nil))[0]["openAlarms"]
	}
	if count() != 1.0 {
		t.Errorf("open: %v", count())
	}
	in := obj{"for": "2h", "reason": "Known, part ordered"}
	viewer.must(403, "POST", path+"/shelve", in)
	outsider.must(404, "POST", path+"/shelve", in)
	editor.must(400, "POST", path+"/shelve", obj{"for": "2h"})
	editor.must(400, "POST", path+"/shelve", obj{"for": "2000h", "reason": "x"})
	a := editor.must(200, "POST", path+"/shelve", in)
	if a["shelved"].(obj)["reason"] != "Known, part ordered" || count() != nil {
		t.Errorf("%v, open: %v", a, count())
	}
	list := "/api/v1/workspaces/" + ws + "/shelves"
	outsider.must(404, "GET", list, nil)
	shelf := items(viewer.must(200, "GET", list, nil))[0]
	if shelf["open"] != true || shelf["ruleName"] != "Hot" {
		t.Errorf("%v", shelf)
	}
	id := "/api/v1/shelves/" + shelf["id"].(string)
	viewer.must(403, "DELETE", id, nil)
	outsider.must(404, "DELETE", id, nil)
	editor.must(204, "DELETE", id, nil)
	editor.must(404, "DELETE", id, nil)
	if n := len(items(viewer.must(200, "GET", list, nil))); n != 0 || count() != 1.0 {
		t.Errorf("%d shelves, open %v", n, count())
	}

	a = editor.must(200, "POST", path+"/ack", obj{"note": "On my way"})
	if a["ackNote"] != "On my way" || a["ackedByName"] == "" {
		t.Errorf("%v", a)
	}
	editor.must(200, "POST", path+"/ack", nil)
	log := items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/log", nil))
	if len(log) != 4 { // raised, shelved, taken off, acknowledged
		t.Errorf("%v", log)
	}
}

// A tag stops a firmware update that is on its way, and one that is to come.
func TestTagStopsFirmware(t *testing.T) {
	e := newEnv(t, "api_tag_firmware")
	ws := e.workspace("Fleet", "fleet")
	first, _ := e.device(ws, "a", map[string]string{"kind": "meter"}, "")
	second, _ := e.device(ws, "b", map[string]string{"kind": "meter"}, "")
	if code, out := e.root.raw("POST", "/api/v1/workspaces/"+ws+"/firmware?name=meter&version=2.0.0", "image"); code != 201 {
		t.Fatal(out)
	}
	fw := items(e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/firmware", nil))[0]["id"]
	ro := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/rollouts", obj{"name": "x", "firmwareId": fw, "labels": obj{"kind": "meter"}, "waveSize": 1, "waveEvery": "0s", "maxFailurePct": 100})
	tick := func() {
		t.Helper()
		if err := e.eng.RunRollouts(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	tag := obj{"kind": "stop", "note": "Open"}
	tick()
	if out := e.root.must(201, "POST", "/api/v1/devices/"+first+"/tags", tag); out["cancelled"] != 1.0 {
		t.Errorf("%v", out)
	}
	state := func() obj {
		t.Helper()
		return e.root.must(200, "GET", "/api/v1/rollouts/"+ro["id"].(string), nil)["rollout"].(obj)
	}
	if got := state(); got["counts"].(obj)["failed"] != 1.0 {
		t.Errorf("the update that was on its way should count as failed: %v", got)
	}
	e.root.must(201, "POST", "/api/v1/devices/"+second+"/tags", tag)
	for range 4 {
		tick()
	}
	if got := state(); got["counts"].(obj)["failed"] != 2.0 || got["status"] != "done" {
		t.Errorf("%v", got)
	}
}

func TestOperatorOptions(t *testing.T) {
	e := newEnv(t, "api_operator_options")
	ws := e.workspace("Plant", "plant")
	device, _ := e.device(ws, "Pump", nil, "")
	save := func(want int, age any, kind string, options obj) {
		t.Helper()
		spec := obj{"widgets": []any{obj{"id": "a", "type": kind, "x": 0, "y": 0, "w": 4, "h": 4, "source": obj{"deviceId": device}, "streams": []any{"level"}, "options": options}}}
		if age != nil {
			spec["staleAfter"] = age
		}
		e.root.must(want, "POST", "/api/v1/dashboards", obj{"workspaceId": ws, "name": kind, "spec": spec})
	}
	control := func(ttl string) obj {
		return obj{"controls": []any{obj{"kind": "button", "name": "run", "reason": true, "ttl": ttl}}}
	}
	save(201, "15m", "value", obj{"staleAfter": "90s"})
	save(400, "soon", "value", obj{})
	save(400, nil, "value", obj{"staleAfter": "soon"})
	save(400, nil, "diagram", obj{"staleAfter": 5})
	save(201, nil, "control", control("1m"))
	save(400, nil, "control", control("1s"))
	save(400, nil, "diagram", obj{"svg": "<svg/>", "clicks": []any{obj{"element": "a", "command": "x", "ttl": "never"}}})
}
