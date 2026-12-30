package api

import (
	"strings"
	"testing"
	"time"
)

// TestReplay looks at a night in which a warning went up and a sensor fell
// silent, from the day after.
func TestReplay(t *testing.T) {
	e := newEnvWith(t, "api_replay", Options{LookEvery: -1})
	ws, other := e.workspace("Town", "town"), e.workspace("Partner", "partner")
	viewer, partner := e.member(ws, "viewer"), e.member(other, "viewer")
	now := time.Now().UTC().Truncate(time.Second)
	back := func(h float64) time.Time { return now.Add(-time.Duration(h * float64(time.Hour))) }
	at := func(h float64) string { return "at=" + back(h).Format(time.RFC3339) }
	send := func(tok string, h float64, values obj) {
		e.ingest(tok, obj{"ts": back(h).Format(time.RFC3339), "values": values})
	}
	rule, ruleTok := e.device(ws, "Warning", map[string]string{"kind": "wind-warning", "site": "a"}, "")
	sign, signTok := e.device(ws, "Sign", map[string]string{"kind": "gust-sign", "site": "a"}, "")
	plow, plowTok := e.device(ws, "Plow", map[string]string{"kind": "truck"}, "")
	e.device(ws, "New", nil, "")
	send(ruleTok, 30, obj{"wind_state": "normal", "gust": 20, "latitude": 45.5, "longitude": -63.5})
	send(ruleTok, 20, obj{"wind_state": "high_wind", "gust": 95})
	send(ruleTok, 19.9, obj{"gust": 97})
	send(ruleTok, 10, obj{"wind_state": "normal", "gust": 30})
	send(signTok, 30, obj{"message": "", "latitude": 45.5, "longitude": -63.5})
	send(signTok, 19.95, obj{"message": "HIGH WIND"})
	send(signTok, 1, obj{"message": ""})
	send(plowTok, 20, obj{"latitude": 45.1, "longitude": -63.1})
	send(plowTok, 5, obj{"latitude": 45.2, "longitude": -63.2})
	design := windDesign()
	design["state"].(obj)["maxAge"] = "1h"
	id := e.root.must(201, "POST", "/api/v1/systems", obj{"workspaceId": ws, "name": "Wind", "spec": obj{"design": design, "site": obj{"site": "a"}}})["id"].(string)
	alarm := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", obj{"name": "Gusts", "spec": obj{
		"source": obj{"deviceId": rule, "stream": "gust"}, "condition": obj{"op": "gte", "value": 200}, "severity": "critical"}})["id"].(string)
	if _, err := e.dbExec(`INSERT INTO alarms (rule_id, workspace_id, resource_id, severity, raised_at, acked_at, cleared_at) VALUES ($1::uuid, $2::uuid, $3::uuid, 'critical', $4, $5, $6)`,
		alarm, ws, rule, back(20), back(19), back(10)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.dbExec(`INSERT INTO incidents (workspace_id, number, title, kind, severity, created_at, created_by_name, started_at, closed_at, closed_by_name, lat, lon)
		VALUES ($1::uuid, 1, 'Truck over', 'crash', 'major', $2, 'x', $2, $3, 'x', 45, -63)`, ws, back(19.95), back(15)); err != nil {
		t.Fatal(err)
	}
	e.root.must(201, "POST", "/api/v1/relations", obj{"from": rule, "to": sign, "kind": "controls", "startsAt": back(25), "endsAt": back(12)})

	over := func(c client, w, when string) obj {
		return c.must(200, "GET", "/api/v1/overview?workspace="+w+"&"+when, nil)
	}
	night := over(viewer, ws, at(19.9))
	needs := stringify(night["needs"])
	if !strings.Contains(needs, "High wind") || !strings.Contains(needs, "Gusts") || !strings.Contains(needs, "Truck over") {
		t.Error("that night:", needs)
	}
	if got := stringify(night["totals"].(obj)["devices"]); got != `{"ok":2,"urgent":1}` {
		t.Error("a device that was added later is left out:", got)
	}
	if got := stringify(over(viewer, ws, at(19.9))["needs"]); strings.Contains(got, `"acked":true`) {
		t.Error("nobody had acknowledged it yet:", got)
	}
	if got := stringify(over(viewer, ws, at(18.9))["needs"]); !strings.Contains(got, "Gusts") || !strings.Contains(got, "No recent data") || !strings.Contains(got, `"silent":`) {
		t.Error("an hour later all were silent:", got)
	}
	if got := stringify(over(viewer, ws, at(29.9))["needs"]); got != "[]" {
		t.Error("the evening before:", got)
	}
	if got := stringify(over(viewer, ws, "x=1")["needs"]); strings.Contains(got, "Truck") || strings.Contains(got, "Gusts") {
		t.Error("now:", got)
	}
	if got := stringify(over(viewer, ws, "at="+now.Add(time.Hour).Format(time.RFC3339))["totals"].(obj)["devices"]); !strings.Contains(got, `"none":1`) {
		t.Error("the future is now:", got)
	}
	viewer.must(400, "GET", "/api/v1/overview?at=yesterday", nil)

	where := func(when string) string {
		return stringify(viewer.must(200, "GET", "/api/v1/overview/map?bbox=45,-64,45.3,-63&zoom=12&workspace="+ws+"&"+when, nil)["markers"])
	}
	if a, b := where(at(6)), where(at(4)); !strings.Contains(a, "45.1") || !strings.Contains(b, "45.2") || strings.Contains(b, "45.1,") {
		t.Error("the plow moved:", a, b)
	}

	y := viewer.must(200, "GET", "/api/v1/systems/"+id+"?"+at(19.9), nil)
	if s := stringify(y); y["label"] != "High wind" || !strings.Contains(s, "HIGH WIND") || !strings.Contains(s, "97") || !strings.Contains(s, `"rule":"Gusts"`) || y["canEdit"] != false {
		t.Error("the system:", s)
	}
	if rows := items(viewer.must(200, "GET", "/api/v1/systems?workspace="+ws+"&"+at(29.9), nil)); len(rows) != 1 || rows[0]["label"] != "Normal" || rows[0]["status"] != "ok" {
		t.Error("systems:", rows)
	}

	thing := viewer.must(200, "GET", "/api/v1/resources/"+rule+"/replay?"+at(18.5), nil)
	if s := stringify(thing); thing["quiet"] != true || !strings.Contains(s, `"value":97`) || !strings.Contains(s, `"acked":true`) {
		t.Error("the device:", s)
	}
	partner.must(404, "GET", "/api/v1/resources/"+rule+"/replay?"+at(18.5), nil)

	for h, want := range map[float64]int{26: 0, 20: 1, 11: 0} {
		got := viewer.must(200, "GET", "/api/v1/relations?workspace="+ws+"&"+at(h), nil)
		if len(items(got)) != want {
			t.Errorf("relations %v h before: %v", h, got)
		}
		hits := viewer.must(200, "GET", "/api/v1/resources/"+rule+"/affects?"+at(h), nil)
		if len(items(hits)) != want {
			t.Errorf("affects %v h before: %v", h, hits)
		}
	}
	if got := stringify(viewer.must(200, "GET", "/api/v1/relations?workspace="+ws+"&"+at(20), nil)["things"]); !strings.Contains(got, `"alarm":"critical"`) {
		t.Error("with the alarms of then:", got)
	}

	line := "/api/v1/replay?workspace=" + ws + "&from=" + back(22).Format(time.RFC3339) + "&to="
	got := viewer.must(200, "GET", line+back(18).Format(time.RFC3339), nil)
	if len(got["alarms"].([]any)) != 1 || len(got["incidents"].([]any)) != 1 || got["more"] != false {
		t.Error("the timeline:", got)
	}
	if got := viewer.must(200, "GET", line+back(21).Format(time.RFC3339), nil); len(got["alarms"].([]any)) != 0 {
		t.Error("before it:", got)
	}
	viewer.must(400, "GET", line+back(23).Format(time.RFC3339), nil)
	partner.must(404, "GET", line+back(18).Format(time.RFC3339), nil)

	// Who is shared a device from a time on does not see what was before.
	e.root.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": ws, "resourceId": plow, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}, "dataFrom": back(6)})
	if got := stringify(over(partner, other, at(4))["totals"]); !strings.Contains(got, `"devices":{"ok":1}`) || !strings.Contains(got, "45.2") {
		t.Error("shared:", got)
	}
	if got := stringify(over(partner, other, at(7))["totals"]); !strings.Contains(got, `"devices":{"hidden":1}`) || strings.Contains(got, "45.1") {
		t.Error("before the share:", got)
	}
	if got := stringify(partner.must(200, "GET", "/api/v1/resources/"+plow+"/replay?"+at(7), nil)); strings.Contains(got, "45.1") {
		t.Error("before the share:", got)
	}
}
