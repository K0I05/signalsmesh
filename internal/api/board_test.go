package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPublicDashboard(t *testing.T) {
	e := newEnv(t, "api_public_dashboard")
	ws, other := e.workspace("Farm", "farm"), e.workspace("Other", "other")
	admin, _ := e.person("admin@farm", ws, "admin")
	editor, _ := e.person("editor@farm", ws, "editor")
	device := func(owner, name string, labels map[string]string, values map[string]any) string {
		id, tok := e.device(owner, name, labels, "")
		e.ingest(tok, values)
		return id
	}
	reading := map[string]any{"temperature": 21.5, "door_code": "1234", "rpm": 5}
	a := device(ws, "pump-a", map[string]string{"kind": "pump", "building": "A", "customer": "secret"}, reading)
	b := device(ws, "pump-b", map[string]string{"kind": "pump", "building": "B"}, reading)
	valve := device(ws, "valve", map[string]string{"kind": "valve", "building": "A"}, reading)
	stray := device(ws, "stray", map[string]string{"kind": "valve", "building": "Z"}, reading)
	hidden := device(ws, "camera-9", map[string]string{"kind": "camera"}, reading)
	foreign := device(other, "foreign", map[string]string{"kind": "pump", "building": "A"}, reading)
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": other, "resourceId": foreign,
		"granteeKind": "workspace", "granteeId": ws, "permissions": []string{"read_data"}, "reshare": true})
	e.root.must(200, "PUT", "/api/v1/resources/"+a+"/attributes/server", map[string]any{"room": "B2", "note": "private"})
	for _, st := range []string{"temperature", "door_code"} {
		if _, err := e.dbExec(`WITH r AS (INSERT INTO alarm_rules (workspace_id, name, spec) VALUES ($1, $2, jsonb_build_object('source', jsonb_build_object('stream', $3::text))) RETURNING id)
			INSERT INTO alarms (rule_id, workspace_id, resource_id, severity, raised_at) SELECT id, $1, $4, 'major', now() FROM r`, ws, st+" alarm", st, a); err != nil {
			t.Fatal(err)
		}
	}

	pump := map[string]any{"labels": map[string]string{"kind": "pump"}}
	widget := func(id, kind string, source map[string]any, extra map[string]any) map[string]any {
		w := map[string]any{"id": id, "type": kind, "x": 0, "y": 0, "w": 4, "h": 3, "source": source}
		for k, v := range extra {
			w[k] = v
		}
		return w
	}
	spec := map[string]any{
		"pages": []any{map[string]any{"id": "site", "name": "Site"}, map[string]any{"id": "one", "name": "One", "hidden": true}},
		"variables": []any{
			map[string]any{"name": "building", "labels": map[string]string{"kind": "pump"}, "by": "building"},
			map[string]any{"name": "device", "labels": map[string]string{"kind": "pump", "building": "$building"}},
		},
		"widgets": []any{
			widget("t", "table", pump, map[string]any{"streams": []string{"temperature", "attr:room"}}),
			widget("v", "status", map[string]any{"labels": map[string]string{"kind": "valve", "building": "$building"}}, map[string]any{"streams": []string{"rpm"}}),
			widget("f", "value", map[string]any{"deviceId": foreign}, map[string]any{"streams": []string{"temperature"}}),
			widget("c", "control", map[string]any{"variable": "device"}, map[string]any{"options": map[string]any{
				"controls": []any{map[string]any{"kind": "button", "name": "secret_command"}}}}),
			widget("d", "diagram", map[string]any{"variable": "device"}, map[string]any{"options": map[string]any{
				"svg": "<svg/>", "bindings": []any{map[string]any{"element": "x", "stream": "temperature", "action": "text"}},
				"clicks": []any{map[string]any{"element": "x", "command": "secret_command"}, map[string]any{"element": "x", "page": "one"}}}}),
			widget("lo", "loop", map[string]any{"deviceId": a}, map[string]any{"options": map[string]any{
				"loop": map[string]any{"value": "temperature", "setpoint": "temperature", "change": []any{"setpoint"}, "reason": true}}}),
			widget("al", "alarms", map[string]any{}, nil),
		},
	}
	body := map[string]any{"workspaceId": ws, "name": "Pumps", "spec": spec}
	dash := editor.must(201, "POST", "/api/v1/dashboards", body)["id"].(string)

	share := func(extra map[string]any) map[string]any {
		m := map[string]any{"ownerWorkspace": ws, "resourceId": dash, "granteeKind": "public", "permissions": []string{"read_data"}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	editor.must(403, "POST", "/api/v1/grants", share(nil))
	g := admin.must(201, "POST", "/api/v1/grants", share(nil))
	base := "/api/v1/shared/" + g["linkToken"].(string)
	anon := e.as("")

	page := anon.must(200, "GET", base, nil)
	text := stringify(page)
	for _, leak := range []string{"secret", "camera-9", "stray", "foreign", "door_code", "ownerWorkspace", `"change"`} {
		if strings.Contains(text, leak) {
			t.Errorf("the page tells %q: %s", leak, text)
		}
	}
	if len(page["devices"].([]any)) != 3 {
		t.Fatalf("devices: %v", page["devices"])
	}

	latest := func(q string) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range items(anon.must(200, "GET", base+"/latest?"+q, nil)) {
			out[it["device"].(map[string]any)["name"].(string)] = it["streams"].(map[string]any)
		}
		return out
	}
	got := latest("label=kind=pump")
	if len(got) != 2 || len(got["pump-a"]) != 1 || got["pump-a"]["temperature"] == nil {
		t.Errorf("only what tiles show: %v", got)
	}
	got = latest("device=" + a + "&stream=door_code&stream=attr:room&stream=attr:note")
	if len(got["pump-a"]) != 1 || got["pump-a"]["attr:room"] == nil {
		t.Errorf("only the attribute a tile shows: %v", got)
	}
	if got = latest("device=" + b + "&device=" + valve + "&device=" + hidden + "&device=" + stray + "&device=" + foreign); len(got) != 2 || len(got["valve"]) != 1 || got["valve"]["rpm"] == nil {
		t.Errorf("only devices on the dashboard: %v", got)
	}
	anon.must(400, "GET", base+"/latest?label=customer=secret", nil)

	hist := func(want int, id, stream string) {
		t.Helper()
		anon.must(want, "GET", base+"/devices/"+id+"/streams/"+stream, nil)
	}
	hist(200, a, "temperature")
	hist(200, a, "temperature?states=")
	hist(403, a, "door_code")
	hist(403, a, "door_code?states=")
	hist(403, valve, "temperature")
	for _, id := range []string{hidden, stray, foreign, dash} {
		hist(404, id, "temperature")
	}
	if as := items(anon.must(200, "GET", base+"/alarms", nil)); len(as) != 1 || as[0]["ruleName"] != "temperature alarm" || as[0]["resourceId"] != nil {
		t.Errorf("alarms: %v", as)
	}
	anon.must(401, "GET", "/api/v1/dashboards/"+dash, nil)
	anon.must(401, "POST", "/api/v1/devices/"+a+"/commands", map[string]any{"name": "secret_command"})

	// While it is public, only admins decide what the tiles show.
	put := map[string]any{"name": "Pumps", "spec": spec}
	if v := editor.must(200, "GET", "/api/v1/dashboards/"+dash, nil); v["canEdit"] != false || v["public"] != true {
		t.Errorf("editor sees %v %v", v["canEdit"], v["public"])
	}
	editor.must(403, "PUT", "/api/v1/dashboards/"+dash, put)
	yaml := func(who client) (int, string) {
		return who.raw("POST", "/api/v1/workspaces/"+ws+"/apply",
			"apiVersion: signalsmesh/v1\ndashboards:\n- name: Pumps\n  spec:\n    widgets:\n    - {id: t, type: table, x: 0, \"y\": 0, w: 4, h: 3, source: {labels: {kind: camera}}}\n")
	}
	if code, msg := yaml(editor); code != 400 || !strings.Contains(msg, "public link") {
		t.Errorf("an editor's bundle: %d %s", code, msg)
	}
	admin.must(200, "PUT", "/api/v1/dashboards/"+dash, put)

	// Limits of the share apply on top of the tiles.
	limited := admin.must(201, "POST", "/api/v1/grants", share(map[string]any{"streams": []string{"rpm"}, "dataFrom": time.Now().Add(-time.Hour)}))
	lbase := "/api/v1/shared/" + limited["linkToken"].(string)
	anon.must(403, "GET", lbase+"/devices/"+a+"/streams/temperature", nil)
	anon.must(403, "GET", lbase+"/devices/"+a+"/streams/rpm", nil) // no tile shows it for pumps
	from := url.QueryEscape(time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339))
	if h := anon.must(200, "GET", lbase+"/devices/"+valve+"/streams/rpm?from="+from, nil); h["clamped"] != true {
		t.Errorf("history start: %v", h)
	}
	for _, it := range items(anon.must(200, "GET", lbase+"/latest?device="+a+"&stream=attr:room&stream=temperature", nil)) {
		if len(it["streams"].(map[string]any)) != 0 {
			t.Errorf("limited to rpm: %v", it)
		}
	}
	view := admin.must(201, "POST", "/api/v1/grants", share(map[string]any{"permissions": []string{"view"}}))
	anon.must(403, "GET", "/api/v1/shared/"+view["linkToken"].(string)+"/devices/"+a+"/streams/temperature", nil)

	for _, id := range []any{g["id"], limited["id"], view["id"]} {
		admin.must(200, "POST", "/api/v1/grants/"+id.(string)+"/revoke", nil)
	}
	for _, p := range []string{"", "/latest?device=" + a, "/alarms", "/devices/" + a + "/streams/temperature"} {
		anon.must(404, "GET", base+p, nil)
	}
	editor.must(200, "PUT", "/api/v1/dashboards/"+dash, put)

	// A table without streams shows them all, still without attributes.
	spec["widgets"] = []any{widget("t", "table", pump, nil)}
	editor.must(200, "PUT", "/api/v1/dashboards/"+dash, put)
	g = admin.must(201, "POST", "/api/v1/grants", share(nil))
	base = "/api/v1/shared/" + g["linkToken"].(string)
	if got = latest("device=" + a + "&stream=door_code&stream=attr:room"); len(got["pump-a"]) != 1 || got["pump-a"]["door_code"] == nil {
		t.Errorf("all streams: %v", got)
	}
	anon.must(404, "GET", base+"/alarms", nil)

	// A dashboard received from someone else cannot be made public, and a
	// device link opens none of the dashboard paths.
	foreignDash := e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": other, "name": "Theirs", "spec": map[string]any{"widgets": []any{}}})["id"]
	parent := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": other, "resourceId": foreignDash,
		"granteeKind": "workspace", "granteeId": ws, "permissions": []string{"read_data"}, "reshare": true})
	admin.must(400, "POST", "/api/v1/grants", map[string]any{"parentGrantId": parent["id"], "resourceId": foreignDash, "granteeKind": "public", "permissions": []string{"read_data"}})
	dl := admin.must(201, "POST", "/api/v1/grants", share(map[string]any{"resourceId": a}))
	anon.must(404, "GET", "/api/v1/shared/"+dl["linkToken"].(string)+"/latest?device="+a+"&stream=attr:note", nil)
}
