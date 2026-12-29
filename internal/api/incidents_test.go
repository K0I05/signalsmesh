package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
)

func TestIncidents(t *testing.T) {
	e := newEnv(t, "api_incidents")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	where := map[string]string{"kind": "sign", "corridor": "102"}
	sign, token := e.device(ws, "sign", where, "")
	signal, _ := e.device(ws, "signal", map[string]string{"kind": "signal", "corridor": "102"}, "")
	station, _ := e.device(ws, "station", map[string]string{"kind": "weather", "corridor": "102"}, "")
	private, _ := e.device(other, "their sign", where, "")
	base := "/api/v1/workspaces/" + ws
	e.root.must(200, "PUT", "/api/v1/resources/"+station+"/attributes/server", obj{"latitude": 45.5, "longitude": -73.5})
	e.root.must(200, "PUT", "/api/v1/resources/"+signal+"/attributes/server", obj{"incident_pattern": 7})
	viewer, editor, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")

	// Plans.
	spec := obj{"about": "Warn drivers", "kinds": []any{"crash"}, "tasks": []any{"Send the tow truck"},
		"contacts": []any{obj{"name": "Police", "phone": "555-0100"}}, "actions": []any{
			obj{"title": "Warn", "command": "write", "to": obj{"label": "corridor", "labels": obj{"kind": "sign"}},
				"params": obj{"stream": "message", "value": obj{"text": "CRASH AHEAD\n{{incident.lanes}}"}}},
			obj{"title": "Timing", "command": "write", "to": obj{"label": "corridor", "labels": obj{"kind": "signal"}},
				"params": obj{"stream": "pattern", "value": obj{"pattern": "{{attributes.incident_pattern}}", "minutes": 30}}}}}
	viewer.must(403, "POST", base+"/response-plans", obj{"name": "Crash", "spec": spec})
	outsider.must(403, "POST", base+"/response-plans", obj{"name": "Crash", "spec": spec})
	editor.must(400, "POST", base+"/response-plans", obj{"name": "Crash", "spec": obj{}})
	editor.must(400, "POST", base+"/response-plans", obj{"name": "Theirs", "spec": obj{"actions": []any{
		obj{"title": "x", "command": "write", "to": obj{"resourceId": private}}}}})
	plan := editor.must(201, "POST", base+"/response-plans", obj{"name": "Crash", "spec": spec})["id"].(string)
	editor.must(409, "POST", base+"/response-plans", obj{"name": "Crash", "spec": spec})
	viewer.must(200, "GET", "/api/v1/response-plans/"+plan, nil)
	viewer.must(403, "PUT", "/api/v1/response-plans/"+plan, obj{"name": "Crash", "spec": spec})
	outsider.must(404, "GET", "/api/v1/response-plans/"+plan, nil)
	outsider.must(404, "GET", base+"/response-plans", nil)
	foreign := outsider.must(201, "POST", "/api/v1/workspaces/"+other+"/response-plans", obj{"name": "Theirs", "spec": spec})["id"].(string)

	// Opening one at a device takes over where that is.
	list := base + "/incidents"
	viewer.must(403, "POST", list, obj{"title": "x"})
	outsider.must(403, "POST", list, obj{"title": "x"})
	outsider.must(404, "GET", list, nil)
	editor.must(400, "POST", list, obj{"kind": "crash"})
	editor.must(400, "POST", list, obj{"title": "x", "severity": "huge"})
	editor.must(400, "POST", list, obj{"title": "x", "startedAt": time.Now().Add(time.Hour)})
	editor.must(400, "POST", list, obj{"title": "x", "position": []any{91, 0}})
	editor.must(400, "POST", list, obj{"title": "x", "resourceId": private})
	inc := editor.must(201, "POST", list, obj{"title": "Two cars", "kind": "crash", "resourceId": station})
	if inc["number"] != 1.0 || inc["lat"] != 45.5 || inc["location"] != "station" || inc["labels"].(obj)["corridor"] != "102" || inc["labels"].(obj)["kind"] != nil {
		t.Errorf("%v", inc)
	}
	path := "/api/v1/incidents/" + inc["id"].(string)
	outsider.must(404, "GET", path, nil)
	get := func(c client) obj { t.Helper(); return c.must(200, "GET", path, nil) }
	if v := get(viewer); v["canEdit"] != false || len(v["plans"].([]any)) != 1 || v["plans"].([]any)[0].(obj)["suggested"] != true {
		t.Errorf("%v", v)
	}
	if n := len(items(viewer.must(200, "GET", list, nil))); n != 1 {
		t.Errorf("%d open", n)
	}

	// The proposal: a gap in the message is said, the neighbor's sign is not touched.
	propose := func(c client) []any {
		t.Helper()
		return c.must(200, "GET", path+"/plans/"+plan, nil)["actions"].([]any)
	}
	viewer.must(403, "GET", path+"/plans/"+plan, nil)
	editor.must(400, "GET", path+"/plans/"+foreign, nil)
	p := propose(editor)
	if len(p) != 2 || !strings.Contains(p[0].(obj)["problem"].(string), "incident.lanes") || p[1].(obj)["problem"] != nil {
		t.Errorf("%v", p)
	}
	viewer.must(403, "PATCH", path, obj{"lanes": "LEFT LANE CLOSED"})
	editor.must(200, "PATCH", path, obj{"lanes": "LEFT LANE CLOSED", "severity": "major"})
	for _, c := range []client{editor, e.root} { // an administrator sees both signs, the plan only this workspace's
		if p = propose(c); len(p) != 2 || p[0].(obj)["deviceId"] != sign || p[0].(obj)["problem"] != nil {
			t.Errorf("%v", p)
		}
	}

	// Sending: as somebody saw and changed it, with the priority of people's messages.
	msg := obj{"stream": "message", "value": obj{"text": "CRASH AHEAD\nMERGE RIGHT"}}
	act := func(device string, params any) obj {
		return obj{"title": "Warn", "deviceId": device, "command": "write", "params": params}
	}
	viewer.must(403, "POST", path+"/actions", obj{"actions": []any{act(sign, msg)}})
	editor.must(400, "POST", path+"/actions", obj{})
	editor.must(400, "POST", path+"/actions", obj{"actions": []any{act(sign, msg), act(private, msg)}}) // none is sent
	editor.must(400, "POST", path+"/actions", obj{"actions": []any{obj{"title": "", "deviceId": sign, "command": "write"}}})
	editor.must(204, "POST", path+"/actions", obj{"planId": plan, "actions": []any{act(sign, msg), act(signal, p[1].(obj)["params"])}})
	v := get(editor)
	actions, tasks := v["actions"].([]any), v["tasks"].([]any)
	if len(actions) != 2 || len(tasks) != 2 || v["active"] != 2.0 {
		t.Fatalf("%v", v)
	}
	if a := stringify(actions[0]); !strings.Contains(a, `"priority":128`) || !strings.Contains(a, "MERGE RIGHT") || !strings.Contains(a, `"active":true`) {
		t.Error(a)
	}
	if a := stringify(actions[1]); !strings.Contains(a, `"undo":{"stream":"pattern","value":null}`) {
		t.Error(a)
	}
	editor.must(204, "POST", path+"/actions", obj{"planId": plan}) // its tasks are not added twice
	if v := get(editor); len(v["tasks"].([]any)) != 2 {
		t.Errorf("%v", v["tasks"])
	}

	// The sign answers.
	device := e.as("Device " + token)
	for _, c := range items(device.must(200, "GET", "/api/v1/device/commands", nil)) {
		device.must(200, "POST", "/api/v1/device/commands/"+c["id"].(string), obj{"ok": true})
	}
	shows := func(text string) any {
		t.Helper()
		if err := e.db.WritePoints(t.Context(), sign, time.Now().Add(time.Second), map[string]any{"message": text}); err != nil {
			t.Fatal(err)
		}
		return get(viewer)["actions"].([]any)[0].(obj)["showing"]
	}
	if s := shows("CRASH AHEAD\nMERGE RIGHT"); s != true {
		t.Error(s)
	}
	if s := shows("SOMETHING ELSE"); s != false {
		t.Error(s)
	}

	// It is held for the incident, which only that can end.
	hold := "/api/v1/devices/" + sign + "/hold"
	if h := viewer.must(200, "GET", hold, nil)["hold"]; h == nil || h.(obj)["incident"].(obj)["number"] != 1.0 {
		t.Errorf("%v", h)
	}
	editor.must(409, "DELETE", hold, nil)

	// Another incident sees that the sign is in use.
	inc2 := editor.must(201, "POST", list, obj{"title": "Debris", "kind": "debris", "resourceId": station, "lanes": "X"})
	if inc2["number"] != 2.0 {
		t.Errorf("%v", inc2)
	}
	p = editor.must(200, "GET", "/api/v1/incidents/"+inc2["id"].(string)+"/plans/"+plan, nil)["actions"].([]any)
	if a := p[0].(obj); a["inUse"].(obj)["number"] != 1.0 || a["shows"] != "SOMETHING ELSE" {
		t.Errorf("%v", a)
	}

	// Tasks, notes and times.
	task := path + "/tasks/" + tasks[1].(obj)["id"].(string)
	viewer.must(403, "PUT", task, obj{"done": true})
	editor.must(204, "PUT", task, obj{"done": true, "result": "On the way"})
	editor.must(204, "POST", path+"/tasks", obj{"title": "Sweep the road"})
	editor.must(400, "POST", path+"/tasks", obj{})
	editor.must(400, "POST", path+"/notes", obj{"text": " "})
	viewer.must(403, "POST", path+"/notes", obj{"text": "x"})
	editor.must(204, "POST", path+"/notes", obj{"text": "Two people hurt"})
	editor.must(400, "PATCH", path, obj{"times": obj{"responded": time.Now().Add(-time.Hour)}})
	editor.must(400, "PATCH", path, obj{"times": obj{"responded": time.Now().Add(time.Hour)}})
	editor.must(400, "PATCH", path, obj{"times": obj{"lunch": time.Now()}})
	if v := editor.must(200, "PATCH", path, obj{"times": obj{"responded": time.Now()}}); v["respondedAt"] == nil {
		t.Errorf("%v", v)
	}
	if v := editor.must(200, "PATCH", path, obj{"times": obj{"responded": nil}}); v["respondedAt"] != nil {
		t.Errorf("%v", v)
	}

	// Taking one back, then closing takes back the rest.
	one := get(editor)["actions"].([]any)[0].(obj)["id"]
	viewer.must(403, "POST", path+"/actions/end", obj{})
	if n := editor.must(200, "POST", path+"/actions/end", obj{"ids": []any{one}})["ended"]; n != 1.0 {
		t.Error(n)
	}
	viewer.must(403, "POST", path+"/close", obj{})
	editor.must(400, "POST", path+"/close", obj{"outcome": "x"})
	if v := editor.must(200, "POST", path+"/close", obj{"note": "Road is clear"}); v["closedAt"] == nil || v["outcome"] != "resolved" || v["active"] != 0.0 {
		t.Errorf("%v", v)
	}
	editor.must(409, "POST", path+"/close", obj{})
	editor.must(409, "PATCH", path, obj{"title": "x"})
	editor.must(409, "POST", path+"/actions", obj{"actions": []any{act(sign, msg)}})
	editor.must(204, "POST", path+"/notes", obj{"text": "Report sent"})
	v = get(viewer)
	log := stringify(v["log"])
	for _, want := range []string{"Opened", "severity: major", "Used the plan Crash", "Warn: sent to sign", "Called Police. On the way", "Two people hurt",
		"Responders on scene", "Taken back: Responders", "Warn: taken back on sign", "Closed", "Road is clear", "Report sent"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in %s", want, log)
		}
	}
	if n := len(items(viewer.must(200, "GET", list+"?closed=true&below=true", nil))); n != 1 {
		t.Errorf("%d closed", n)
	}
	viewer.must(403, "POST", path+"/reopen", nil)
	editor.must(200, "POST", path+"/reopen", nil)
	editor.must(409, "POST", path+"/reopen", nil)

	audit := stringify(e.root.must(200, "GET", base+"/audit", nil))
	for _, want := range []string{"response-plan.create", "incident.open", "incident.respond", "command.send", "incident.end-actions", "incident.close", "incident.reopen"} {
		if !strings.Contains(audit, want) {
			t.Errorf("no %s in the audit log", want)
		}
	}

	// A bundle carries the plans.
	_, yml := editor.raw("GET", base+"/export", "")
	third := e.workspace("Third", "third")
	for _, want := range []string{"create", "unchanged"} {
		if code, out := e.root.raw("POST", "/api/v1/workspaces/"+third+"/apply", yml); code != 200 || !strings.Contains(out, `"kind":"responsePlan","name":"Crash","action":"`+want+`"`) {
			t.Errorf("%d %s\n%s", code, out, yml)
		}
	}
	editor.must(204, "DELETE", "/api/v1/response-plans/"+plan, nil)
}

func TestIncidentFromAlarm(t *testing.T) {
	e := newEnv(t, "api_incident_alarm")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	detector, _ := e.device(ws, "detector", map[string]string{"corridor": "102"}, "")
	e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", obj{"name": "Stopped vehicle", "spec": obj{
		"source": obj{"deviceId": detector, "stream": "stopped"}, "condition": obj{"op": "gt", "value": 0}, "severity": "critical"}})
	if err := e.db.WritePoints(t.Context(), detector, time.Now(), map[string]any{"stopped": 1.0}); err != nil {
		t.Fatal(err)
	}
	if err := engine.New(e.db).RunAlarms(t.Context()); err != nil {
		t.Fatal(err)
	}
	alarm := items(e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/alarms", nil))[0]["id"].(string)
	list := "/api/v1/workspaces/" + ws + "/incidents"
	e.root.must(400, "POST", "/api/v1/workspaces/"+other+"/incidents", obj{"alarmId": alarm, "title": "x"})
	i := e.root.must(201, "POST", list, obj{"alarmId": alarm, "kind": "stopped-vehicle"})
	if i["title"] != "Stopped vehicle" || i["resourceName"] != "detector" || i["alarmId"] != alarm {
		t.Errorf("%v", i)
	}
	e.root.must(409, "POST", list, obj{"alarmId": alarm})
	path := "/api/v1/incidents/" + i["id"].(string)
	if a := e.root.must(200, "GET", path, nil)["alarm"]; a.(obj)["id"] != alarm {
		t.Errorf("%v", a)
	}
	e.root.must(200, "POST", path+"/close", obj{"outcome": "false-alarm"})
	e.root.must(201, "POST", list, obj{"alarmId": alarm})
	e.root.must(409, "POST", path+"/reopen", nil)
}

// A sign that another agency shares with this workspace can be part of its
// response, if they let it be commanded.
func TestIncidentSharedDevice(t *testing.T) {
	e := newEnv(t, "api_incident_shared")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	theirs, _ := e.device(other, "their sign", map[string]string{"kind": "sign", "corridor": "102"}, "")
	base := "/api/v1/workspaces/" + ws
	editor := e.member(ws, "editor")
	plan := editor.must(201, "POST", base+"/response-plans", obj{"name": "Warn", "spec": obj{"actions": []any{obj{"title": "Warn", "command": "write",
		"to": obj{"label": "corridor", "labels": obj{"kind": "sign"}}, "params": obj{"stream": "message", "value": "CRASH"}}}}})["id"].(string)
	i := editor.must(201, "POST", base+"/incidents", obj{"title": "Crash", "labels": obj{"corridor": "102"}})
	path := "/api/v1/incidents/" + i["id"].(string)
	first := func() obj {
		t.Helper()
		return editor.must(200, "GET", path+"/plans/"+plan, nil)["actions"].([]any)[0].(obj)
	}
	if a := first(); a["deviceId"] != nil || a["problem"] == nil {
		t.Errorf("%v", a)
	}
	grant := e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": other, "resourceId": theirs, "granteeKind": "workspace", "granteeId": ws, "permissions": []any{"view"}})["id"].(string)
	if a := first(); a["deviceId"] != theirs || a["problem"] != "you may not send commands to it" {
		t.Errorf("%v", a)
	}
	send := obj{"actions": []any{obj{"title": "Warn", "deviceId": theirs, "command": "write", "params": obj{"stream": "message", "value": "CRASH"}}}}
	editor.must(400, "POST", path+"/actions", send)
	e.root.must(200, "POST", "/api/v1/grants/"+grant+"/revoke", nil)
	e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": other, "resourceId": theirs, "granteeKind": "workspace", "granteeId": ws, "permissions": []any{"view", "command"}})
	if a := first(); a["problem"] != nil {
		t.Errorf("%v", a)
	}
	editor.must(204, "POST", path+"/actions", send)
	// Its owner sees that it is in use, but nothing about the incident.
	h := e.member(other, "viewer").must(200, "GET", "/api/v1/devices/"+theirs+"/hold", nil)
	if s := stringify(h); strings.Contains(s, "Crash") || strings.Contains(s, i["id"].(string)) || !strings.Contains(s, "incident 1") {
		t.Error(s)
	}
}

// A plan of a workspace inside another does not name what is only shared
// with the outer one to those who can't see it.
func TestIncidentSharedAbove(t *testing.T) {
	e := newEnv(t, "api_incident_above")
	region, other := e.workspace("Region", "region"), e.workspace("Other", "other")
	town := e.root.must(201, "POST", "/api/v1/workspaces", obj{"name": "Town", "slug": "town", "parentId": region})["id"].(string)
	theirs, _ := e.device(other, "their sign", map[string]string{"kind": "sign", "corridor": "102"}, "")
	e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": other, "resourceId": theirs, "granteeKind": "workspace", "granteeId": region, "permissions": []any{"view", "command"}})
	base := "/api/v1/workspaces/" + town
	plan := e.root.must(201, "POST", base+"/response-plans", obj{"name": "Warn", "spec": obj{"actions": []any{obj{"title": "Warn", "command": "write",
		"to": obj{"label": "corridor", "labels": obj{"kind": "sign"}}, "params": obj{"stream": "message", "value": "CRASH"}}}}})["id"].(string)
	i := e.root.must(201, "POST", base+"/incidents", obj{"title": "Crash", "labels": obj{"corridor": "102"}})["id"].(string)
	path := "/api/v1/incidents/" + i + "/plans/" + plan
	if s := stringify(e.member(town, "editor").must(200, "GET", path, nil)); strings.Contains(s, "their sign") || strings.Contains(s, theirs) {
		t.Error(s)
	}
	if s := stringify(e.member(region, "editor").must(200, "GET", path, nil)); !strings.Contains(s, "their sign") {
		t.Error(s)
	}
}
