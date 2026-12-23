package api

import (
	"strings"
	"testing"
	"time"
)

type obj = map[string]any

func TestCalculationsAndAutomations(t *testing.T) {
	e := newEnv(t, "api_processing")
	ws := e.workspace("Plant", "plant")
	other := e.workspace("Other", "other")
	dev, token := e.device(ws, "tank", map[string]string{"kind": "tank"}, "")
	foreign, _ := e.device(other, "far", nil, "")
	base := "/api/v1/workspaces/" + ws

	calc := obj{"source": obj{"labels": obj{"kind": "tank"}}, "outputs": []any{obj{"stream": "volume", "expr": "level * 2.5"}}}
	auto := obj{"source": obj{"resourceId": dev}, "when": "level > 80", "steps": []any{
		obj{"type": "webhook", "url": "https://hooks.example/x", "body": obj{"text": "{{device.name}} at {{level}}"}}}}

	c := e.root.must(201, "POST", base+"/calculations", obj{"name": "volume", "spec": calc})
	e.root.must(409, "POST", base+"/calculations", obj{"name": "volume", "spec": calc})
	a := e.root.must(201, "POST", base+"/automations", obj{"name": "overflow", "spec": auto})
	for _, bad := range []obj{
		{"name": "x", "spec": obj{"source": obj{"labels": obj{"kind": "tank"}}, "outputs": []any{obj{"stream": "v", "expr": "level *"}}}},
		{"name": "x", "spec": obj{"source": obj{"resourceId": foreign}, "outputs": []any{obj{"stream": "v", "expr": "level"}}}},
		{"name": "x", "spec": obj{"source": obj{"resourceId": dev}, "outputs": []any{obj{"stream": "v", "expr": "level"}}, "to": obj{"resourceId": foreign}}},
		{"name": "", "spec": calc},
		{"name": "x"},
	} {
		e.root.must(400, "POST", base+"/calculations", bad)
	}

	// Roles: viewers read, editors write, only admins use secrets.
	viewer, editor := e.member(ws, "viewer"), e.member(ws, "editor")
	outsider := e.member(other, "admin")
	viewer.must(200, "GET", base+"/automations", nil)
	viewer.must(200, "GET", "/api/v1/automations/"+a["id"].(string)+"/runs", nil)
	viewer.must(403, "POST", base+"/calculations", obj{"name": "y", "spec": calc})
	viewer.must(403, "POST", base+"/automations/test", obj{"spec": auto, "resourceId": dev})
	viewer.must(403, "DELETE", "/api/v1/calculations/"+c["id"].(string), nil)
	outsider.must(404, "GET", base+"/calculations", nil)
	outsider.must(404, "GET", "/api/v1/calculations/"+c["id"].(string), nil)
	outsider.must(404, "GET", "/api/v1/automations/"+a["id"].(string)+"/runs", nil)
	outsider.must(404, "GET", base+"/processing", nil)
	secret := obj{"source": obj{"resourceId": dev}, "when": "level > 80", "steps": []any{
		obj{"type": "if", "when": "level > 90", "then": []any{obj{"type": "webhook", "url": "https://hooks.example/${secret:HOOK}"}}}}}
	editor.must(403, "POST", base+"/automations", obj{"name": "s", "spec": secret})
	editor.must(403, "PUT", "/api/v1/automations/"+a["id"].(string), obj{"name": "overflow", "spec": secret})
	e.root.must(201, "POST", base+"/automations", obj{"name": "s", "spec": secret})
	_, yml := e.root.raw("GET", base+"/export", "")
	if !strings.Contains(yml, "resourceId: '@tank'") || !strings.Contains(yml, "level * 2.5") {
		t.Fatalf("export:\n%s", yml)
	}
	if code, out := editor.raw("POST", base+"/apply", yml); code != 400 || !strings.Contains(out, "only workspace admins") {
		t.Errorf("editor applied a secret: %d %s", code, out)
	}
	if code, out := e.root.raw("POST", base+"/apply", yml); code != 200 || strings.Count(out, "unchanged") != 3 {
		t.Errorf("apply: %d %s", code, out)
	}

	// Trying it out writes nothing.
	e.as("Device "+token).must(202, "POST", "/api/v1/ingest", obj{"level": 90})
	try := editor.must(200, "POST", base+"/calculations/test", obj{"spec": calc, "resourceId": dev})
	if try["streams"].(obj)["volume"] != 225.0 {
		t.Errorf("trial %v", try)
	}
	try = editor.must(200, "POST", base+"/automations/test", obj{"spec": auto, "resourceId": dev})
	if steps := try["steps"].([]any); try["holds"] != true || !strings.Contains(stringify(steps), "tank at 90") {
		t.Errorf("trial %v", try)
	}
	editor.must(400, "POST", base+"/calculations/test", obj{"spec": calc, "resourceId": foreign})

	if q := viewer.must(200, "GET", base+"/processing", nil); q["waiting"] != 1.0 {
		t.Errorf("queue %v", q)
	}
	if b := editor.must(202, "POST", "/api/v1/calculations/"+c["id"].(string)+"/backfill", obj{"from": time.Now().Add(-time.Hour)}); b["queued"] != 1.0 {
		t.Errorf("backfill %v", b)
	}
	editor.must(400, "POST", "/api/v1/calculations/"+c["id"].(string)+"/backfill", obj{"from": time.Now().Add(-500 * 24 * time.Hour)})

	up := editor.must(200, "PUT", "/api/v1/calculations/"+c["id"].(string), obj{"name": "vol", "spec": calc, "enabled": false})
	if up["name"] != "vol" || up["enabled"] != false {
		t.Errorf("update %v", up)
	}
	editor.must(204, "DELETE", "/api/v1/calculations/"+c["id"].(string), nil)
	e.root.must(404, "GET", "/api/v1/calculations/"+c["id"].(string), nil)
}
