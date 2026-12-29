package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/wzdx"
)

func workSpec(more obj) obj {
	now := time.Now().UTC().Truncate(time.Second)
	out := obj{"roads": []any{"Highway 102"}, "direction": "northbound", "path": []any{[]any{44.8, -63.6}, []any{44.9, -63.5}},
		"starts": now.Add(-time.Hour), "ends": now.Add(5 * time.Hour), "lanes": []any{obj{"type": "general", "status": "closed"}, obj{"type": "general", "status": "open"}}}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func TestWorkZones(t *testing.T) {
	e := newEnv(t, "api_work_zones")
	ws, other := e.workspace("Roads", "roads"), e.workspace("City", "city")
	crew := e.root.must(201, "POST", "/api/v1/workspaces", obj{"name": "Crew", "slug": "crew", "parentId": ws})["id"].(string)
	sign, _ := e.device(ws, "Sign 12", nil, "")
	theirs, _ := e.device(other, "Theirs", nil, "")
	admin, editor, viewer, city := e.member(ws, "admin"), e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer")
	base := "/api/v1/workspaces/" + ws
	put := func(name string, spec obj) obj {
		return obj{"name": name, "labels": obj{"corridor": "102"}, "spec": spec}
	}

	viewer.must(403, "POST", base+"/work-zones", put("x", workSpec(nil)))
	city.must(404, "GET", base+"/work-zones", nil)
	for why, bad := range map[string]obj{
		"no name": put(" ", workSpec(nil)), "one corner": put("x", workSpec(obj{"path": []any{[]any{44, -63}}})), "off the earth": put("x", workSpec(obj{"path": []any{[]any{144, -63}, []any{44, -63}}})),
		"backwards": put("x", workSpec(obj{"ends": time.Now().Add(-24 * time.Hour)})), "lane": put("x", workSpec(obj{"lanes": []any{obj{"type": "general", "status": "maybe"}}})),
		"device of others": put("x", workSpec(obj{"devices": []any{theirs}})),
	} {
		if code, out := editor.do("POST", base+"/work-zones", bad); code != 400 {
			t.Errorf("%s: %d %v", why, code, out)
		}
	}
	z := editor.must(201, "POST", base+"/work-zones", put("Bridge", workSpec(obj{"devices": []any{sign, sign}, "publish": true, "cancelled": true})))
	if z["state"] != "active" || z["effect"] != "some-lanes-closed" || len(z["spec"].(obj)["devices"].([]any)) != 1 {
		t.Errorf("%v", z)
	}
	editor.must(409, "POST", base+"/work-zones", put("Bridge", workSpec(nil)))
	path := "/api/v1/work-zones/" + z["id"].(string)
	city.must(404, "GET", path, nil)
	if v := viewer.must(200, "GET", path, nil); v["canEdit"] != false || v["devices"].([]any)[0].(obj)["name"] != "Sign 12" {
		t.Errorf("%v", v)
	}

	// Progress is noted on its own, and an old form does not undo it.
	viewer.must(403, "PATCH", path, obj{"workers": true})
	editor.must(400, "PATCH", path, obj{"beganAt": time.Now().Add(time.Hour)})
	editor.must(400, "PATCH", path, obj{"beganAt": "soon"})
	editor.must(400, "PATCH", path, obj{"workers": "many"})
	editor.must(200, "PATCH", path, obj{"beganAt": time.Now().Add(-time.Minute), "workers": true})
	v := editor.must(200, "PUT", path, put("Bridge deck", workSpec(obj{"publish": true, "devices": []any{sign}})))
	if v["spec"].(obj)["workers"] != true || v["spec"].(obj)["beganAt"] == nil || v["name"] != "Bridge deck" {
		t.Errorf("%v", v)
	}

	// The map.
	onMap := func(c client, ws, q string) []obj {
		t.Helper()
		var out []obj
		for _, i := range items(c.must(200, "GET", "/api/v1/workspaces/"+ws+"/work-zones/map?bbox="+q, nil)) {
			out = append(out, i)
		}
		return out
	}
	viewer.must(400, "GET", base+"/work-zones/map", nil)
	viewer.must(400, "GET", base+"/work-zones/map?bbox=1,2,NaN,4", nil)
	if n := onMap(viewer, ws, "44,-64,45,-63"); len(n) != 1 || n[0]["name"] != "Bridge deck" {
		t.Errorf("%v", n)
	}
	if n := onMap(viewer, ws, "10,10,11,11"); len(n) != 0 {
		t.Errorf("%v", n)
	}
	editor.must(201, "POST", base+"/work-zones", put("Next month", workSpec(obj{"starts": time.Now().Add(30 * 24 * time.Hour), "ends": time.Now().Add(31 * 24 * time.Hour)})))
	if n := onMap(viewer, ws, "44,-64,45,-63"); len(n) != 1 {
		t.Errorf("%v", n)
	}
	if n := names(viewer.must(200, "GET", base+"/work-zones", nil)); len(n) != 2 || n[1] != "Next month" {
		t.Errorf("%v", n)
	}

	// Shared like a device, without the devices and labels, and taken back.
	g := admin.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": ws, "selector": obj{"kind": "work_zone", "labels": obj{"corridor": "102"}}, "granteeKind": "workspace", "granteeId": other, "permissions": []any{"view"}})["id"].(string)
	got := items(city.must(200, "GET", "/api/v1/workspaces/"+other+"/work-zones", nil))
	if len(got) != 2 || got[0]["sharedBy"] != "Roads" || got[0]["spec"].(obj)["devices"] != nil {
		t.Errorf("%v", got)
	}
	if v := city.must(200, "GET", path, nil); len(v["devices"].([]any)) != 0 || len(v["labels"].(obj)) != 0 || v["sharedBy"] != "Roads" {
		t.Errorf("%v", v)
	}
	city.must(403, "PATCH", path, obj{"workers": true})
	if n := onMap(city, other, "44,-64,45,-63"); len(n) != 1 || n[0]["from"] != "Roads" {
		t.Errorf("%v", n)
	}
	admin.must(200, "POST", "/api/v1/grants/"+g+"/revoke", nil)
	city.must(404, "GET", path, nil)

	// The feed for others.
	feed := base + "/work-zone-feed"
	if v := viewer.must(200, "GET", feed, nil); v["feed"] != nil {
		t.Errorf("%v", v)
	}
	editor.must(403, "PUT", feed, obj{"publisher": "Roads"})
	admin.must(400, "PUT", feed, obj{"publisher": ""})
	admin.must(400, "PUT", feed, obj{"publisher": "Roads", "contactEmail": "nope"})
	token := admin.must(200, "PUT", feed, obj{"publisher": "Roads Dept", "publicDomain": true})["feed"].(obj)["token"].(string)
	if v := viewer.must(200, "GET", feed, nil)["feed"].(obj); v["token"] != "" {
		t.Errorf("%v", v)
	}
	read := func(token string, want int) []byte {
		t.Helper()
		res, err := http.Get(e.srv.URL + "/api/v1/feeds/work-zones/" + token)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%d %s", res.StatusCode, b)
		}
		return b
	}
	raw := read(token, 200)
	if f, err := wzdx.Decode(raw, time.Now()); err != nil || len(f.Zones) != 1 || f.Zones[0].Name != "Bridge deck" || f.Publisher != "Roads Dept" {
		t.Errorf("%v %s", err, raw)
	}
	if strings.Contains(string(raw), sign) || strings.Contains(string(raw), "corridor") {
		t.Errorf("%s", raw)
	}
	renewed := admin.must(200, "PUT", feed, obj{"publisher": "Roads Dept", "renew": true})["feed"].(obj)["token"].(string)
	read(token, 404)
	read(renewed, 200)

	// The city reads it, with the key in the address kept from others.
	answer, status := raw, 200
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); _, _ = w.Write(answer) }))
	defer src.Close()
	sources := "/api/v1/workspaces/" + other + "/work-zone-sources"
	city.must(403, "POST", sources, obj{"name": "Roads", "url": src.URL})
	e.root.must(400, "POST", sources, obj{"name": "Roads", "url": "file:///etc/passwd"})
	e.root.must(400, "POST", sources, obj{"name": "Roads", "url": src.URL, "area": []any{50, 0, 40, 1}})
	f := e.root.must(201, "POST", sources, obj{"name": "Roads", "url": src.URL + "/?key=TOPSECRET"})["id"].(string)
	one := "/api/v1/work-zone-sources/" + f
	if v := e.root.must(200, "POST", one+"/read", nil); v["zones"] != 1.0 || v["problem"] != nil || v["publisher"] != "Roads Dept" {
		t.Errorf("%v", v)
	}
	if v := items(city.must(200, "GET", sources, nil))[0]; v["url"] != nil {
		t.Errorf("%v", v)
	}
	if n := onMap(city, other, "44,-64,45,-63"); len(n) != 1 || n[0]["from"] != "Roads" || n[0]["id"] != nil {
		t.Errorf("%v", n)
	}
	// What was read stays when the feed breaks, and the problem is said.
	for want, broken := range map[string]func(){
		"not JSON": func() { answer = []byte("<html>") }, "503": func() { status = 503 },
	} {
		broken()
		if v := e.root.must(200, "POST", one+"/read", nil); !strings.Contains(v["problem"].(string), want) || v["zones"] != 1.0 {
			t.Errorf("%v", v)
		}
		status = 200
	}
	src.Close()
	if v := e.root.must(200, "POST", one+"/read", nil); v["problem"] == nil || strings.Contains(v["problem"].(string), "TOPSECRET") {
		t.Errorf("%v", v)
	}
	city.must(403, "DELETE", one, nil)
	viewer.must(404, "DELETE", one, nil)
	e.root.must(204, "DELETE", one, nil)
	if n := onMap(city, other, "44,-64,45,-63"); len(n) != 0 {
		t.Errorf("%v", n)
	}

	// Over: off the map, off the feed, on the list of those that are over.
	editor.must(200, "PATCH", path, obj{"endedAt": time.Now()})
	if f, err := wzdx.Decode(read(renewed, 200), time.Now()); err != nil || len(f.Zones) != 0 {
		t.Errorf("%v %v", err, f)
	}
	if n := names(viewer.must(200, "GET", base+"/work-zones?over=true", nil)); len(n) != 1 || n[0] != "Bridge deck" {
		t.Errorf("%v", n)
	}
	admin.must(204, "DELETE", feed, nil)
	read(renewed, 404)
	viewer.must(403, "DELETE", path, nil)
	editor.must(204, "DELETE", path, nil)
	editor.must(404, "GET", path, nil)

	// What is inside a workspace is on its list when asked for.
	e.root.must(201, "POST", "/api/v1/workspaces/"+crew+"/work-zones", put("Crew's", workSpec(nil)))
	if n := names(viewer.must(200, "GET", base+"/work-zones?below=true", nil)); len(n) != 2 {
		t.Errorf("%v", n)
	}
}
