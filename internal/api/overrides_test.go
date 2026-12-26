package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestOverrides(t *testing.T) {
	e := newEnv(t, "api_overrides")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	station, _ := e.device(ws, "station", map[string]string{"kind": "weather", "corridor": "102"}, "")
	sign, token := e.device(ws, "sign", map[string]string{"kind": "sign", "corridor": "102"}, "")
	base := "/api/v1/workspaces/" + ws
	auto := e.root.must(201, "POST", base+"/automations", obj{"name": "ice", "spec": obj{
		"source": obj{"labels": obj{"kind": "weather"}}, "when": "icy", "steps": []any{
			obj{"type": "command", "command": "write", "params": obj{"stream": "message", "value": "ICE"},
				"to": obj{"label": "corridor", "kind": "device", "labels": obj{"kind": "sign"}}, "approval": obj{}, "end": obj{"when": "icy == 0"}}}}})["id"].(string)
	e.root.must(201, "POST", base+"/automations", obj{"name": "asks nothing", "spec": obj{"source": obj{"resourceId": sign}, "when": "x",
		"steps": []any{obj{"type": "command", "command": "write"}}}})
	viewer, editor, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")

	// Who may let it send without asking.
	list := func(c client) obj { return items(c.must(200, "GET", base+"/automatic?below=true", nil))[0] }
	if v := list(viewer); v["canSet"] != false || v["automatic"] != false || v["resourceId"] != station || v["targets"] != 1.0 {
		t.Errorf("%v", v)
	}
	put := "/api/v1/automations/" + auto + "/automatic"
	on := obj{"resourceIds": []any{station}, "automatic": true}
	viewer.must(403, "PUT", put, on)
	outsider.must(404, "PUT", put, on)
	outsider.must(404, "GET", base+"/automatic", nil)
	editor.must(400, "PUT", put, obj{"resourceIds": []any{sign}, "automatic": true}) // not what it runs on
	editor.must(204, "PUT", put, on)
	if v := list(editor); v["automatic"] != true || v["canSet"] != true || !strings.Contains(v["setBy"].(string), "@") {
		t.Errorf("%v", v)
	}

	send := func() {
		t.Helper()
		var run string
		if err := e.dbQueryRow(`INSERT INTO automation_runs (automation_id, resource_id, queue_id, ts, spec, status, next_at)
			SELECT id, '`+station+`', (random()*1e9)::bigint, now(), spec, 'queued', now() FROM automations WHERE name = 'ice' RETURNING id::text`, &run); err != nil {
			t.Fatal(err)
		}
		if err := e.db.SendAutomatic(t.Context(), store.Approval{WorkspaceID: ws, AutomationID: &auto, AutomationName: "ice", ResourceID: &station,
			ResourceName: "station", Values: []byte(`{}`), Command: "write", Params: []byte(`{"stream":"message","value":"ICE"}`), TTL: time.Minute,
			Targets: []store.ApprovalTarget{{ID: sign, Name: "sign"}}, CreatedAt: time.Now()},
			store.Run{ID: run, Status: "done", NextAt: time.Now(), State: []byte(`{}`), Log: []byte(`[]`)}, false); err != nil {
			t.Fatal(err)
		}
	}
	live := func(c client, want int) []obj {
		t.Helper()
		l := items(c.must(200, "GET", base+"/approvals?live=true&below=true", nil))
		if len(l) != want {
			t.Fatalf("want %d, got %v", want, l)
		}
		return l
	}
	device := e.as("Device " + token)
	// answer has the sign carry out what waits, and report what it shows.
	answer := func(shows string) string {
		t.Helper()
		var last string
		for _, c := range items(device.must(200, "GET", "/api/v1/device/commands", nil)) {
			last = stringify(c["params"])
			device.must(200, "POST", "/api/v1/device/commands/"+c["id"].(string), obj{"ok": true})
		}
		if err := e.db.WritePoints(t.Context(), sign, time.Now().Add(time.Second), map[string]any{"message": shows}); err != nil {
			t.Fatal(err)
		}
		return last
	}

	send()
	if v := live(viewer, 1)[0]; v["canDecide"] != false || v["status"] != "sent" || v["showing"] != nil {
		t.Errorf("%v", v)
	}
	answer("ICE")
	v := live(editor, 1)[0]
	if v["canDecide"] != true || v["showing"].(obj)[sign] != true {
		t.Errorf("%v", v)
	}
	a := "/api/v1/approvals/" + v["id"].(string) + "/override"
	viewer.must(403, "POST", a, obj{})
	outsider.must(404, "POST", a, obj{})
	editor.must(400, "POST", a, obj{"for": "25h"})
	editor.must(400, "POST", a, obj{"params": "x"})
	out := editor.must(200, "POST", a, obj{"for": "30m", "reason": "road is dry"})
	if out["endReason"] != "road is dry" || len(out["endCommands"].([]any)) != 1 {
		t.Errorf("%v", out)
	}
	editor.must(409, "POST", a, obj{})
	live(editor, 0)
	if got := answer(""); !strings.Contains(got, `"replaces":"ICE"`) {
		t.Errorf("%s", got)
	}

	// The hold it left, and its release.
	hold := "/api/v1/devices/" + sign + "/hold"
	h := items(viewer.must(200, "GET", base+"/holds?below=true", nil))
	if len(h) != 1 || h[0]["deviceId"] != sign || h[0]["reason"] != "road is dry" {
		t.Errorf("%v", h)
	}
	if viewer.must(200, "GET", hold, nil)["hold"] == nil {
		t.Error("no hold")
	}
	viewer.must(403, "DELETE", hold, nil)
	outsider.must(404, "GET", hold, nil)
	editor.must(204, "DELETE", hold, nil)
	if got := viewer.must(200, "GET", hold, nil); got["hold"] != nil {
		t.Errorf("%v", got)
	}
	viewer.must(403, "PUT", hold, obj{})
	editor.must(400, "PUT", hold, obj{"for": "x"})
	editor.must(200, "PUT", hold, obj{"for": "10m"})
	editor.must(204, "DELETE", hold, nil)

	// A message of one's own has the priority of people's messages.
	send()
	answer("ICE")
	a = "/api/v1/approvals/" + live(editor, 1)[0]["id"].(string) + "/override"
	editor.must(200, "POST", a, obj{"params": obj{"stream": "message", "value": obj{"text": "EXIT CLOSED", "priority": 90}}})
	if got := answer("EXIT CLOSED"); !strings.Contains(got, "EXIT CLOSED") || !strings.Contains(got, `"priority":128`) {
		t.Errorf("%s", got)
	}
	editor.must(204, "DELETE", hold, nil)

	// Once something else is on the sign, it is no longer live.
	send()
	answer("QUEUE AHEAD")
	live(editor, 0)

	editor.must(204, "PUT", put, obj{"resourceIds": []any{station}, "automatic": false})
	if v := list(editor); v["automatic"] != false {
		t.Errorf("%v", v)
	}
	log := stringify(e.root.must(200, "GET", base+"/audit", nil))
	for _, want := range []string{"automation.automatic", "approval.takedown", "approval.replace", "device.hold", "device.release"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %s in %s", want, log)
		}
	}
}
