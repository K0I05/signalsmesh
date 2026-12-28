package api

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDeviceQuality(t *testing.T) {
	e := newEnv(t, "api_quality")
	ws, other := e.workspace("Road", "road"), e.workspace("Other", "other")
	viewer, editor, partner := e.member(ws, "viewer"), e.member(ws, "editor"), e.member(other, "admin")
	id, token := e.device(ws, "Station 1", map[string]string{"kind": "station"}, "")
	path := "/api/v1/devices/" + id + "/quality"
	air := path + "/holds/air"

	// Nothing checks it yet.
	if v := viewer.must(200, "GET", path, nil); v["quality"].(obj)["calculation"] != nil || v["canEdit"] != false {
		t.Errorf("%v", v)
	}
	editor.must(409, "PUT", air, obj{"mark": "bad", "note": "Broken"})
	spec := obj{"kind": "quality", "source": obj{"labels": obj{"kind": "station"}}, "quality": obj{"streams": obj{"air": obj{"min": -60, "max": 57}, "road": obj{"min": -60, "max": 80}}}}
	e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/calculations", obj{"name": "Checks", "spec": spec})
	// The store looks at the calculations again after 10 seconds, or when a
	// limit changes.
	editor.must(204, "PUT", path+"/limits", obj{"limits": obj{}})
	e.ingest(token, obj{"air": 727.9, "road": 3})

	stream := func(c client, name string) obj {
		t.Helper()
		list := c.must(200, "GET", path, nil)["quality"].(obj)["streams"].([]any)
		i := slices.IndexFunc(list, func(x any) bool { return x.(obj)["stream"] == name })
		if i < 0 {
			return nil
		}
		return list[i].(obj)
	}
	if x := stream(viewer, "air"); x["mark"] != "bad" || x["checks"].([]any)[0] != "range" || x["limits"].(obj)["max"] != 57.0 || x["day"].(obj)["bad"] != 1.0 {
		t.Errorf("%v", x)
	}
	if x := e.root.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil)["streams"].(obj)["air"].(obj); x["mark"] != "bad" {
		t.Errorf("the latest reading should tell: %v", x)
	}

	// Limits of its own.
	viewer.must(403, "PUT", path+"/limits", obj{"limits": obj{"road": obj{"max": 2}}})
	partner.must(404, "PUT", path+"/limits", obj{"limits": obj{"road": obj{"max": 2}}})
	editor.must(400, "PUT", path+"/limits", obj{"limits": obj{"road": obj{"max": -70}}})
	editor.must(204, "PUT", path+"/limits", obj{"limits": obj{"road": obj{"max": 2}}})
	e.ingest(token, obj{"road": 3})
	if x := stream(viewer, "road"); x["mark"] != "bad" {
		t.Errorf("its own limit should count: %v", x)
	}
	editor.must(204, "PUT", path+"/limits", obj{"limits": obj{}})
	if v := viewer.must(200, "GET", path, nil)["quality"].(obj); v["changes"] != nil {
		t.Errorf("%v", v["changes"])
	}

	// Decisions by people.
	viewer.must(403, "PUT", air, obj{"mark": "good", "note": "It is a test"})
	partner.must(404, "PUT", air, obj{"mark": "good", "note": "It is a test"})
	for _, bad := range []obj{{"mark": "good"}, {"note": "x"}, {"mark": "suspect", "note": "x"}, {"mark": "good", "note": "x", "until": time.Now().Add(-time.Hour)}} {
		editor.must(400, "PUT", air, bad)
	}
	editor.must(400, "PUT", path+"/holds/"+url.PathEscape("quality.bad"), obj{"mark": "good", "note": "x"})
	editor.must(200, "PUT", air, obj{"mark": "bad", "note": "Sensor sent for repair", "until": time.Now().Add(time.Hour)})
	e.ingest(token, obj{"air": 5})
	if x := stream(viewer, "air"); x["mark"] != "bad" || x["checks"].([]any)[0] != "operator" {
		t.Errorf("%v", x)
	}

	// A share shows its own streams and not what was written.
	grant := obj{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"read_data"}, "streams": []string{"air"}}
	e.root.must(201, "POST", "/api/v1/grants", grant)
	v := partner.must(200, "GET", path, nil)["quality"].(obj)
	if list := v["streams"].([]any); len(list) != 1 || list[0].(obj)["mark"] != "bad" || list[0].(obj)["limits"] != nil || v["spec"] != nil {
		t.Errorf("%v", v)
	}
	if h := v["holds"].([]any)[0].(obj); h["note"] != "" || h["setBy"] != "" {
		t.Errorf("%v", h)
	}
	partner.must(403, "PUT", air, obj{"mark": "good", "note": "x"})
	partner.must(403, "DELETE", air, nil)
	partner.must(403, "PUT", path+"/limits", obj{"limits": obj{}})

	viewer.must(403, "DELETE", air, nil)
	editor.must(204, "DELETE", air+"?undo=true", nil)
	editor.must(404, "DELETE", air, nil)
	if x := stream(viewer, "air"); x["mark"] == "bad" {
		t.Errorf("undone: %v", x)
	}
	log := items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/log?kind=quality", nil))
	if len(log) != 2 || !strings.Contains(log[1]["text"].(string), "Sensor sent for repair") {
		t.Errorf("%v", log)
	}
}
