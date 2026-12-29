package api

import (
	"strings"
	"testing"
	"time"
)

func TestCalibrations(t *testing.T) {
	e := newEnv(t, "api_calibrations")
	ws, other := e.workspace("Plant", "plant"), e.workspace("Other", "other")
	viewer, editor, partner := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")
	id, _ := e.device(ws, "Tank 1", nil, "")
	path, list := "/api/v1/devices/"+id+"/calibrations", "/api/v1/workspaces/"+ws+"/calibrations"
	day := func(days int) string { return time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }
	state := func(stream string) any {
		t.Helper()
		for _, x := range items(viewer.must(200, "GET", list, nil)) {
			if x["stream"] == stream {
				return x["state"]
			}
		}
		return nil
	}

	old := editor.must(201, "POST", path, obj{"stream": "level", "doneOn": day(-400), "dueOn": day(-35), "result": "passed"})
	viewer.must(403, "POST", path, obj{"stream": "level", "doneOn": day(-1), "result": "passed"})
	partner.must(404, "GET", path, nil)
	partner.must(404, "GET", list, nil)
	for _, x := range []obj{
		{"stream": "level", "doneOn": day(5), "result": "passed"}, {"stream": "level", "doneOn": "1 May", "result": "passed"},
		{"stream": "level", "doneOn": day(-1), "result": "good"}, {"stream": "level", "doneOn": day(-1), "dueOn": day(-1), "result": "passed"},
		{"stream": "", "doneOn": day(-1), "result": "passed"},
	} {
		editor.must(400, "POST", path, x)
	}
	if s := state("level"); s != "overdue" {
		t.Errorf("state %v", s)
	}
	needs := viewer.must(200, "GET", "/api/v1/overview?workspace="+ws, nil)["needs"].([]any)
	if len(needs) != 1 || needs[0].(obj)["kind"] != "calibration" || needs[0].(obj)["count"] != 1.0 {
		t.Errorf("needs %v", needs)
	}

	// The newest one counts, whatever the order they are written down in.
	now := editor.must(201, "POST", path, obj{"stream": "level", "doneOn": day(-2), "dueOn": day(363), "result": "adjusted", "foundError": 1.4, "leftError": 0.1, "certificate": "=C-77"})
	editor.must(201, "POST", path, obj{"stream": "level", "doneOn": day(-800), "result": "failed"})
	editor.must(201, "POST", path, obj{"stream": "flow", "doneOn": day(-100), "dueOn": day(20), "result": "passed"})
	editor.must(201, "POST", path, obj{"stream": "ph", "doneOn": day(-3), "dueOn": day(300), "result": "failed"})
	editor.must(201, "POST", path, obj{"stream": "turbidity", "doneOn": day(-3), "result": "passed"})
	for stream, want := range map[string]string{"level": "ok", "flow": "soon", "ph": "failed", "turbidity": "none"} {
		if s := state(stream); s != want {
			t.Errorf("%s is %v, want %s", stream, s, want)
		}
	}
	if all := items(viewer.must(200, "GET", list, nil)); len(all) != 4 || all[0]["stream"] != "ph" || all[1]["stream"] != "flow" || all[3]["stream"] != "turbidity" {
		t.Errorf("list %v", all)
	}
	if all := items(viewer.must(200, "GET", path, nil)); len(all) != 6 {
		t.Errorf("history has %d", len(all))
	}
	if _, text := viewer.raw("GET", list+".csv", ""); !strings.Contains(text, "Tank 1,level,ok,"+day(-2)) || !strings.Contains(text, "'=C-77") {
		t.Errorf("csv %s", text)
	}
	if log := items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/log?kind=calibration", nil)); len(log) != 6 {
		t.Errorf("log %v", log)
	}

	viewer.must(403, "DELETE", path+"/"+now["id"].(string), nil)
	editor.must(204, "DELETE", path+"/"+now["id"].(string), nil)
	editor.must(404, "DELETE", path+"/"+now["id"].(string), nil)
	editor.must(404, "DELETE", path+"/nonsense", nil)
	if s := state("level"); s != "overdue" || old["id"] == nil {
		t.Errorf("state %v", s)
	}
}
