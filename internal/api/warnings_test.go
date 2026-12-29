package api

import (
	"context"
	"strings"
	"testing"
)

func roadWarning() obj {
	return obj{"inputs": []obj{{"key": "visibility", "name": "Visibility", "part": "weather", "stream": "visibility"}},
		"levels": []obj{{"key": "fog", "name": "Fog", "severity": "advisory", "any": []obj{{"of": []obj{{"input": "visibility", "op": "lt", "value": 500}}}}}},
		"responses": []obj{{"key": "slow", "levels": []string{"fog"}, "action": "message", "part": "signs", "text": "FOG {{visibility}} M"},
			{"key": "tell", "levels": []string{"fog"}, "action": "email", "emails": []string{"ops@example.com"}}}}
}

func TestSystemWarning(t *testing.T) {
	e := newEnvWith(t, "api_warnings", Options{LookEvery: -1})
	top, other := e.workspace("Roads", "roads"), e.workspace("Other", "other")
	editor, viewer, stranger := e.member(top, "editor"), e.member(top, "viewer"), e.member(other, "admin")
	_, station := e.device(top, "Station", map[string]string{"kind": "road-weather", "site": "a"}, "")
	sign, _ := e.device(top, "Sign", map[string]string{"kind": "message-sign", "site": "a"}, "")
	foreign, _ := e.device(other, "Theirs", map[string]string{"kind": "message-sign", "site": "a"}, "")
	e.ingest(station, obj{"visibility": 300})

	design := obj{"type": "Fog warning", "parts": []obj{{"key": "weather", "name": "Weather", "labels": obj{"kind": "road-weather"}},
		{"key": "signs", "name": "Signs", "labels": obj{"kind": "message-sign"}}}, "warning": roadWarning()}
	tmpl := editor.must(201, "POST", "/api/v1/workspaces/"+top+"/system-templates", obj{"name": "Fog", "design": design})["id"].(string)
	sys := obj{"workspaceId": top, "name": "Alder Pass", "templateId": tmpl, "spec": obj{"site": obj{"site": "a"}}}
	id := editor.must(201, "POST", "/api/v1/systems", sys)["id"].(string)
	url := "/api/v1/systems/" + id + "/warning"
	work := func() {
		t.Helper()
		if err := e.eng.RunWarnings(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	stranger.must(404, "GET", url, nil)
	v := viewer.must(200, "GET", url, nil)
	if v["mode"] != "" || v["own"] != false || v["warning"] == nil || v["now"] != nil || v["canEdit"] != false {
		t.Fatalf("%v", v)
	}
	viewer.must(403, "PUT", url, obj{"mode": "on"})
	editor.must(400, "PUT", url, obj{"mode": "maybe"})
	editor.must(409, "PUT", url+"/level", obj{"level": "fog"})

	// Trying it keeps nothing.
	try := editor.must(200, "POST", url+"/try", obj{"hours": 1})
	if got := stringify(try["does"]); !strings.Contains(got, `"name":"Sign"}],"text":"FOG 300 M"`) || len(try["spans"].([]any)) == 0 {
		t.Error(try)
	}
	try = editor.must(200, "POST", url+"/try", obj{"values": obj{"visibility": 900}})
	if try["now"].(obj)["level"] != 0.0 {
		t.Error(try)
	}
	editor.must(400, "POST", url+"/try", obj{"values": obj{"wind": 1}})
	viewer.must(403, "POST", url+"/try", obj{})

	// Watching works the level out and sends nothing.
	editor.must(200, "PUT", url, obj{"mode": "watch"})
	work()
	row := items(viewer.must(200, "GET", "/api/v1/systems?workspace="+top, nil))[0]
	if row["label"] != "Fog (only watching)" || row["level"] != "advisory" {
		t.Errorf("%v", row)
	}

	// On, with words of its own.
	own := roadWarning()
	own["responses"].([]obj)[0]["devices"] = []string{foreign}
	editor.must(400, "PUT", url, obj{"mode": "on", "warning": own})
	own["responses"].([]obj)[0]["devices"] = []string{sign}
	v = editor.must(200, "PUT", url, obj{"mode": "on", "warning": own})
	if v["own"] != true {
		t.Error(v)
	}
	work()
	v = editor.must(200, "GET", url, nil)
	rs := v["responses"].([]any)
	slow, tell := rs[0].(obj), rs[1].(obj)
	if v["now"].(obj)["level"] != 1.0 || slow["asks"] != true || slow["canSet"] != true || slow["automatic"] != false || tell["asks"] != false || v["canLevel"] != true || len(v["changes"].([]any)) != 1 {
		t.Fatalf("%v", v)
	}
	auto := "/api/v1/automations/" + slow["automationId"].(string)
	if n := len(items(editor.must(200, "GET", "/api/v1/workspaces/"+top+"/automations", nil))); n != 0 {
		t.Error("they are not in the list of automations:", n)
	}
	editor.must(409, "DELETE", auto, nil)
	if n := len(items(editor.must(200, "GET", "/api/v1/workspaces/"+top+"/automatic", nil))); n != 1 {
		t.Error("automatic:", n)
	}
	editor.must(204, "PUT", auto+"/automatic", obj{"resourceIds": []string{id}, "automatic": true})
	if v = viewer.must(200, "GET", url, nil); v["responses"].([]any)[0].(obj)["automatic"] != true || v["canLevel"] != false {
		t.Error(v)
	}

	// Changing the system otherwise leaves its warning alone.
	sys["name"] = "Alder Pass West"
	editor.must(200, "PUT", "/api/v1/systems/"+id, sys)
	if v = viewer.must(200, "GET", url, nil); v["mode"] != "on" || v["own"] != true {
		t.Error(v)
	}

	// By hand.
	viewer.must(403, "PUT", url+"/level", obj{"level": "none"})
	editor.must(400, "PUT", url+"/level", obj{"level": "snow"})
	editor.must(400, "PUT", url+"/level", obj{"level": "none", "for": "99h"})
	v = editor.must(200, "PUT", url+"/level", obj{"level": "none", "for": "30m", "reason": "camera shows a clear road"})
	if v["manual"].(obj)["reason"] != "camera shows a clear road" {
		t.Error(v)
	}
	work()
	if v = viewer.must(200, "GET", url, nil); v["now"].(obj)["level"] != 0.0 || v["now"].(obj)["worked"] != 1.0 {
		t.Error(v)
	}
	if v = editor.must(200, "PUT", url+"/level", obj{"level": nil}); v["manual"] != nil {
		t.Error(v)
	}

	// It moves with the workspace, its devices by name.
	b := editor.must(200, "GET", "/api/v1/workspaces/"+top+"/export?format=json", nil)
	if got := stringify(b["systems"]); !strings.Contains(got, `"devices":["@Sign"]`) || !strings.Contains(got, `"warningMode":"on"`) {
		t.Error(got)
	}
	editor.must(204, "DELETE", "/api/v1/systems/"+id, nil)
	stranger.must(404, "GET", url, nil)
	work()
}
