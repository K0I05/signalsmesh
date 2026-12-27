package api

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestApprovals(t *testing.T) {
	e := newEnv(t, "api_approvals")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	sign, token := e.device(ws, "sign", map[string]string{"kind": "sign"}, "")
	base := "/api/v1/workspaces/" + ws
	auto := e.root.must(201, "POST", base+"/automations", obj{"name": "ice", "spec": obj{
		"source": obj{"resourceId": sign}, "when": "icy", "steps": []any{
			obj{"type": "command", "command": "write", "params": obj{"stream": "message", "value": "ICE"}, "approval": obj{"note": "ice"}}}}})
	try := e.root.must(200, "POST", base+"/automations/test", obj{"spec": auto["spec"], "resourceId": sign})
	if !strings.Contains(stringify(try["steps"]), "would ask for approval to send write") {
		t.Errorf("trial %v", try)
	}
	propose := func() string {
		t.Helper()
		var run string
		if err := e.dbQueryRow(`INSERT INTO automation_runs (automation_id, resource_id, queue_id, ts, spec, status, next_at)
			SELECT id, '`+sign+`', (random()*1e9)::bigint, now(), spec, 'queued', now() FROM automations RETURNING id::text`, &run); err != nil {
			t.Fatal(err)
		}
		id, now := auto["id"].(string), time.Now()
		err := e.db.Propose(t.Context(), store.Approval{WorkspaceID: ws, AutomationID: &id, AutomationName: "ice", ResourceID: &sign,
			ResourceName: "sign", Values: []byte(`{}`), Command: "write", Params: []byte(`{"stream":"message","value":"ICE"}`), TTL: time.Minute,
			Targets: []store.ApprovalTarget{{ID: sign, Name: "sign"}}, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
			store.Run{ID: run, Status: "waiting", NextAt: now.Add(time.Hour), State: []byte(`{}`), Log: []byte(`[]`)}, false)
		if err != nil {
			t.Fatal(err)
		}
		return "/api/v1/approvals/" + items(e.root.must(200, "GET", base+"/approvals?pending=true", nil))[0]["id"].(string)
	}
	viewer, editor, outsider := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")

	a := propose()
	for c, want := range map[client]bool{viewer: false, editor: true} {
		if got := items(c.must(200, "GET", base+"/approvals?pending=true&below=true", nil)); len(got) != 1 || got[0]["canDecide"] != want {
			t.Errorf("%v", got)
		}
	}
	viewer.must(403, "POST", a+"/approve", obj{})
	viewer.must(403, "POST", a+"/reject", obj{})
	outsider.must(404, "GET", base+"/approvals", nil)
	outsider.must(404, "GET", a, nil)
	outsider.must(404, "POST", a+"/approve", obj{})
	editor.must(400, "POST", a+"/approve", obj{"params": "x"})
	editor.must(400, "POST", a+"/reject", obj{"params": obj{"x": 1}})
	// What is changed is checked like a command sent from the device's page.
	if _, err := e.dbExec(`UPDATE approvals SET command = 'downlink'`); err != nil {
		t.Fatal(err)
	}
	editor.must(400, "POST", a+"/approve", obj{"params": obj{"stream": "message"}})
	if _, err := e.dbExec(`UPDATE approvals SET command = 'write'`); err != nil {
		t.Fatal(err)
	}
	if n := len(items(e.root.must(200, "GET", "/api/v1/devices/"+sign+"/commands", nil))); n != 0 {
		t.Fatalf("%d commands before approval", n)
	}
	out := editor.must(200, "POST", a+"/approve", obj{"params": obj{"stream": "message", "value": "ICY"}})
	if out["status"] != "approved" || !strings.Contains(out["decidedBy"].(string), "@") || len(out["commands"].([]any)) != 1 {
		t.Errorf("%v", out)
	}
	if code, body := editor.raw("POST", a+"/reject", "{}"); code != 409 && code != 403 {
		t.Errorf("answered twice: %d %s", code, body)
	}
	cmds := items(e.as("Device "+token).must(200, "GET", "/api/v1/device/commands", nil))
	if len(cmds) != 1 || !strings.Contains(stringify(cmds[0]), "ICY") {
		t.Errorf("%v", cmds)
	}
	b := propose()
	if out = editor.must(200, "POST", b+"/reject", obj{"reason": "road is dry"}); out["status"] != "rejected" || out["reason"] != "road is dry" {
		t.Errorf("%v", out)
	}
	if code, body := editor.raw("POST", b+"/approve", "{}"); code != 409 || !strings.Contains(body, "turned it down") {
		t.Errorf("%d %s", code, body)
	}
	if n := len(items(e.root.must(200, "GET", "/api/v1/devices/"+sign+"/commands", nil))); n != 1 {
		t.Errorf("%d commands", n)
	}
	if hist := items(viewer.must(200, "GET", base+"/approvals", nil)); len(hist) != 2 {
		t.Errorf("%v", hist)
	}
	if log := stringify(e.root.must(200, "GET", base+"/audit", nil)); !strings.Contains(log, "approval.approve") || !strings.Contains(log, "approval.reject") || !strings.Contains(log, `"changed":true`) {
		t.Errorf("audit %s", log)
	}
}
