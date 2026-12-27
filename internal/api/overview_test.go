package api

import (
	"strings"
	"testing"
	"time"
)

func windDesign() obj {
	return obj{"type": "High wind warning", "by": "site", "parts": []obj{
		{"key": "rule", "name": "Wind warning", "labels": obj{"kind": "wind-warning"}, "streams": []string{"gust"}},
		{"key": "signs", "name": "Signs", "labels": obj{"kind": "gust-sign"}, "streams": []string{"message", "attr:maker"}}},
		"state":    obj{"parts": []string{"rule"}, "stream": "wind_state", "rules": []obj{{"op": "eq", "value": "high_wind", "level": "warning", "label": "High wind"}}},
		"settings": []obj{{"key": "threshold", "name": "Gust limit", "part": "rule", "unit": "km/h", "stream": "settings", "shown": "wind.settings.threshold"}}}
}

func TestOverviewAndSystems(t *testing.T) {
	e := newEnvWith(t, "api_overview", Options{LookEvery: -1})
	top, other := e.workspace("Roads", "roads"), e.workspace("Other", "other")
	inside := e.root.must(201, "POST", "/api/v1/workspaces", obj{"name": "North", "slug": "north", "parentId": top})["id"].(string)
	editor, viewer, stranger := e.member(top, "editor"), e.member(top, "viewer"), e.member(other, "admin")
	insider := e.member(inside, "viewer")

	rule, ruleTok := e.device(inside, "Warning a", map[string]string{"kind": "wind-warning", "site": "a"}, "")
	sign, signTok := e.device(inside, "Sign a", map[string]string{"kind": "gust-sign", "site": "a"}, "")
	e.device(top, "Warning b", map[string]string{"kind": "wind-warning", "site": "b"}, "")
	foreign, foreignTok := e.device(other, "Theirs", map[string]string{"kind": "gust-sign", "site": "a"}, "")
	e.ingest(ruleTok, obj{"wind_state": "high_wind", "gust": 95, "latitude": 45.5, "longitude": -63.5})
	e.ingest(signTok, obj{"message": "95 KM/H", "latitude": 45.6, "longitude": -63.6})
	e.ingest(foreignTok, obj{"message": "secret", "latitude": 10, "longitude": 10})
	e.root.must(200, "PUT", "/api/v1/resources/"+sign+"/attributes/server", obj{"maker": "Kestrel"})
	e.root.must(200, "PUT", "/api/v1/resources/"+rule+"/attributes/server", obj{"wind": obj{"settings": obj{"threshold": 80}}})

	// A template of the workspace above serves the ones inside it.
	tmpl := editor.must(201, "POST", "/api/v1/workspaces/"+top+"/system-templates", obj{"name": "Wind", "design": windDesign()})["id"].(string)
	viewer.must(403, "POST", "/api/v1/workspaces/"+top+"/system-templates", obj{"name": "Mine", "design": windDesign()})
	insider.must(200, "GET", "/api/v1/system-templates/"+tmpl, nil)
	insider.must(403, "PUT", "/api/v1/system-templates/"+tmpl, obj{"name": "Wind", "design": windDesign()})
	stranger.must(404, "GET", "/api/v1/system-templates/"+tmpl, nil)
	bad := windDesign()
	bad["state"].(obj)["parts"] = []string{"nowhere"}
	editor.must(400, "POST", "/api/v1/workspaces/"+top+"/system-templates", obj{"name": "Bad", "design": bad})

	sites := "/api/v1/system-templates/" + tmpl + "/sites?by=site&workspace="
	if got := stringify(items(editor.must(200, "GET", sites+top, nil))); got != `[{"parts":{"rule":1,"signs":1},"value":"a"},{"parts":{"rule":1},"value":"b"}]` {
		t.Error("sites:", got)
	}
	stranger.must(404, "GET", sites+other, nil)
	many := obj{"workspaceId": top, "by": "site", "values": []string{"a", "b", "nowhere"}, "name": "Wind at {site}"}
	viewer.must(403, "POST", "/api/v1/system-templates/"+tmpl+"/systems", many)
	if got := stringify(editor.must(201, "POST", "/api/v1/system-templates/"+tmpl+"/systems", many)); got != `{"created":["a","b"],"skipped":["nowhere"]}` {
		t.Error(got)
	}
	if got := stringify(editor.must(201, "POST", "/api/v1/system-templates/"+tmpl+"/systems", many)["created"]); got != `[]` {
		t.Error("again:", got)
	}

	list := items(viewer.must(200, "GET", "/api/v1/systems?workspace="+top, nil))
	if len(list) != 2 || list[0]["label"] != "High wind" || list[0]["status"] != "urgent" || list[0]["equipment"] != 2.0 || list[1]["status"] != "none" {
		t.Fatalf("%v", list)
	}
	id := list[0]["id"].(string)
	y := viewer.must(200, "GET", "/api/v1/systems/"+id, nil)
	parts := stringify(y["parts"])
	if y["canEdit"] != false || !strings.Contains(parts, `"threshold":80`) || !strings.Contains(parts, "Kestrel") || !strings.Contains(parts, "95 KM/H") || strings.Contains(parts, "secret") {
		t.Errorf("%v", y)
	}
	stranger.must(404, "GET", "/api/v1/systems/"+id, nil)
	stranger.must(404, "GET", "/api/v1/systems/"+id+"/events", nil)
	insider.must(404, "GET", "/api/v1/systems/"+id, nil)
	stranger.must(404, "GET", "/api/v1/overview?workspace="+top, nil)

	// By hand, and only from here.
	own := obj{"workspaceId": top, "name": "Hand", "spec": obj{"design": windDesign(), "members": obj{"signs": []string{sign}}}}
	hand := editor.must(201, "POST", "/api/v1/systems", own)["id"].(string)
	editor.must(409, "POST", "/api/v1/systems", own)
	own["name"], own["spec"].(obj)["members"] = "Foreign", obj{"signs": []string{foreign}}
	editor.must(400, "POST", "/api/v1/systems", own)
	own["templateId"] = tmpl
	editor.must(400, "POST", "/api/v1/systems", own)
	editor.must(200, "PUT", "/api/v1/systems/"+hand, obj{"name": "Hand 2", "templateId": tmpl, "spec": obj{"members": obj{"signs": []string{sign}}}})
	viewer.must(403, "DELETE", "/api/v1/systems/"+hand, nil)
	editor.must(409, "DELETE", "/api/v1/system-templates/"+tmpl, nil)

	// The map and what needs someone.
	over := viewer.must(200, "GET", "/api/v1/overview?workspace="+top, nil)
	needs := over["needs"].([]any)
	if len(needs) != 1 || needs[0].(obj)["id"] != id {
		t.Errorf("needs: %v", needs)
	}
	if totals := stringify(over["totals"].(obj)["devices"]); totals != `{"none":1,"ok":2}` {
		t.Error(totals)
	}
	m := viewer.must(200, "GET", "/api/v1/overview/map?bbox=-90,-180,90,180&zoom=3&workspace="+top, nil)
	if got := stringify(m["markers"]); strings.Contains(got, "device") || !strings.Contains(got, `"count":2`) {
		t.Error("two systems stand for their devices:", got)
	}
	m = viewer.must(200, "GET", "/api/v1/overview/map?bbox=45.55,-63.7,45.7,-63.55&zoom=17&workspace="+top, nil)
	if got := stringify(m["markers"]); !strings.Contains(got, sign) || strings.Contains(got, rule) {
		t.Error("only what is there:", got)
	}
	for _, q := range []string{"bbox=1,2,3&zoom=3", "bbox=a,b,c,d&zoom=3", "bbox=5,0,1,1&zoom=3", "bbox=NaN,0,1,1&zoom=3", "bbox=0,0,1,1&zoom=99", "bbox=0,0,1,1&zoom=3&status=odd"} {
		viewer.must(400, "GET", "/api/v1/overview/map?"+q, nil)
	}

	// A share of the system tells its state and place, not its devices.
	grant := e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": top, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}})
	seen := stranger.must(200, "GET", "/api/v1/systems/"+id, nil)
	if s := stringify(seen); seen["label"] != "High wind" || seen["access"] != "shared" || seen["lat"] == nil || strings.Contains(s, sign) || strings.Contains(s, "KM/H") || strings.Contains(s, "design") {
		t.Error("shared:", s)
	}
	stranger.must(403, "DELETE", "/api/v1/systems/"+id, nil)
	if got := stringify(stranger.must(200, "GET", "/api/v1/systems/"+id+"/events", nil)["items"]); got != "[]" {
		t.Error("the log is not shared:", got)
	}
	over = stranger.must(200, "GET", "/api/v1/overview?workspace="+other, nil)
	if got := stringify(over["totals"].(obj)["systems"]); got != `{"urgent":1}` {
		t.Error(got)
	}
	e.root.must(200, "POST", "/api/v1/grants/"+grant["id"].(string)+"/revoke", nil)
	stranger.must(404, "GET", "/api/v1/systems/"+id, nil)
	e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": top, "selector": obj{"kind": "system", "labels": obj{"public": "yes"}}, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view"}})
	editor.must(200, "PUT", "/api/v1/systems/"+hand, obj{"name": "Hand 2", "labels": obj{"public": "yes"}, "templateId": tmpl, "spec": obj{}})
	if got := names(stranger.must(200, "GET", "/api/v1/systems?workspace="+other, nil)); strings.Join(got, ",") != "Hand 2" {
		t.Error("shared by label:", got)
	}

	// Events of its devices.
	e.root.must(201, "POST", "/api/v1/devices/"+sign+"/commands", obj{"name": "write", "params": obj{"stream": "message"}})
	if got := items(viewer.must(200, "GET", "/api/v1/systems/"+id+"/events", nil)); len(got) != 1 || got[0]["deviceName"] != "Sign a" {
		t.Error("events:", got)
	}
	if got := items(viewer.must(200, "GET", "/api/v1/systems/"+hand+"/events", nil)); len(got) != 0 {
		t.Error("events of an empty system:", got)
	}
	editor.must(204, "DELETE", "/api/v1/systems/"+id, nil)
	editor.must(404, "GET", "/api/v1/systems/"+id, nil)
}

func TestMapViews(t *testing.T) {
	e := newEnv(t, "api_map_views")
	ws := e.workspace("Roads", "roads")
	editor, viewer := e.member(ws, "editor"), e.member(ws, "viewer")
	stranger := e.member(e.workspace("Other", "other"), "admin")
	at := "/api/v1/workspaces/" + ws + "/map-views"
	view := obj{"name": "West", "spec": obj{"labels": obj{"region": "west"}, "center": []float64{45, -63}, "zoom": 8}}
	mine := viewer.must(201, "POST", at, view)["id"].(string)
	viewer.must(201, "POST", at, view) // again: replaced
	view["shared"] = true
	viewer.must(403, "POST", at, view)
	shared := editor.must(201, "POST", at, view)["id"].(string)
	if got := items(viewer.must(200, "GET", at, nil)); len(got) != 2 {
		t.Error(got)
	}
	if got := items(editor.must(200, "GET", at, nil)); len(got) != 1 {
		t.Error("someone's own view:", got)
	}
	stranger.must(404, "GET", at, nil)
	stranger.must(404, "DELETE", "/api/v1/map-views/"+shared, nil)
	editor.must(404, "DELETE", "/api/v1/map-views/"+mine, nil)
	viewer.must(403, "DELETE", "/api/v1/map-views/"+shared, nil)
	viewer.must(204, "DELETE", "/api/v1/map-views/"+mine, nil)
	view["spec"] = obj{"center": []float64{99, 0}}
	editor.must(400, "POST", at, view)
}

func TestQuietDevicesNeedSomeone(t *testing.T) {
	e := newEnvWith(t, "api_overview_quiet", Options{LookEvery: -1})
	ws := e.workspace("Roads", "roads")
	_, tok := e.device(ws, "Old", nil, "")
	e.ingest(tok, obj{"ts": time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339), "values": obj{"t": 1}})
	needs := e.root.must(200, "GET", "/api/v1/overview?workspace="+ws, nil)["needs"].([]any)
	if len(needs) != 1 || needs[0].(obj)["status"] != "quiet" {
		t.Error(needs)
	}
}

// Set by a person, a position counts before the reported one: on tiles, on the
// map and for incidents.
func TestSetPositionWins(t *testing.T) {
	e := newEnvWith(t, "api_set_position", Options{LookEvery: -1})
	ws := e.workspace("Roads", "roads")
	id, token := e.device(ws, "unit", map[string]string{"kind": "rsu"}, "")
	e.root.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"latitude": 44.0, "longitude": -63.0})
	e.ingest(token, obj{"latitude": 10, "longitude": 10})
	e.as("Device "+token).must(204, "POST", "/api/v1/device/attributes", obj{"latitude": 20, "longitude": 20})
	row := e.root.must(200, "GET", "/api/v1/latest?label=kind%3Drsu&stream=attr:latitude", nil)["items"].([]any)[0].(map[string]any)
	p := row["streams"].(map[string]any)["attr:latitude"].(map[string]any)
	if p["value"] != 44.0 || p["scope"] != "server" {
		t.Errorf("tile: %v", p)
	}
	o := e.root.must(200, "GET", "/api/v1/overview?workspace="+ws, nil)["totals"].(map[string]any)
	if b := o["bounds"].([]any); b[0] != 44.0 || b[1] != -63.0 {
		t.Errorf("map: %v", b)
	}
	i := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/incidents", map[string]any{"title": "Crash", "kind": "crash", "severity": "major", "resourceId": id})
	if i["lat"] != 44.0 || i["lon"] != -63.0 {
		t.Errorf("incident: %v", i)
	}
}
