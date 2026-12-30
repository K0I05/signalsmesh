package api

import (
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/nexrad"
	"github.com/K0I05/signalsmesh/internal/wxalert/wxalerttest"
)

func weatherSettings(more obj) obj {
	a := obj{"enabled": true, "sources": []string{"eccc"}, "places": obj{"assets": true, "devices": false}, "alarm": obj{"from": 2}, "notify": obj{"from": 2, "emails": []string{"duty@example.com"}}}
	for k, v := range more {
		a[k] = v
	}
	return obj{"alerts": a, "radar": obj{}}
}

func TestWeatherAlerts(t *testing.T) {
	e := newEnvWith(t, "api_weather", Options{LookEvery: -1})
	top, other := e.workspace("Province", "province"), e.workspace("City", "city")
	editor, viewer, stranger, admin := e.member(top, "editor"), e.member(top, "viewer"), e.member(other, "admin"), e.member(top, "admin")
	url := "/api/v1/workspaces/" + top + "/weather"
	if r := viewer.must(200, "GET", url, nil); r["alertsAvailable"] != false || r["own"] != false || r["settings"].(obj)["alerts"].(obj)["enabled"] != false {
		t.Fatal(r)
	}
	service, feed := wxalerttest.New(t)
	e.eng.Alerts = feed
	now := time.Now().UTC().Truncate(time.Second)
	service.Canada(
		wxalerttest.Alert{ID: "a1", Name: "freezing rain warning", Region: "NS", Colour: "orange", Text: "<b>Ice</b> is coming.", Area: [4]float64{-64, 44, -63, 45}, Sent: now, Ends: now.Add(9 * time.Hour)},
		wxalerttest.Alert{ID: "a2", Name: "wind warning", Region: "BC", Area: [4]float64{-124, 48, -123, 49}, Sent: now, Ends: now.Add(9 * time.Hour)})
	road := editor.must(201, "POST", "/api/v1/assets", obj{"workspaceId": top, "name": "Highway", "labels": obj{"kind": "road-segment"}})["id"].(string)
	editor.must(200, "PUT", "/api/v1/resources/"+road+"/attributes/server", obj{"path": []any{[]any{44.6, -63.6}, []any{44.7, -63.5}}})
	run := func() {
		t.Helper()
		if err := e.eng.RunWeatherAlerts(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	viewer.must(403, "PUT", url, weatherSettings(nil))
	stranger.must(404, "GET", url, nil)
	stranger.must(404, "PUT", url, weatherSettings(nil))
	editor.must(400, "PUT", url, weatherSettings(obj{"sources": []string{"x"}}))
	if r := editor.must(200, "POST", url+"/preview", weatherSettings(nil)); len(r["unread"].([]any)) != 1 || r["chosen"] != 1.0 {
		t.Error(r)
	}
	r := editor.must(200, "PUT", url, weatherSettings(nil))
	if r["own"] != true || len(r["settings"].(obj)["alerts"].(obj)["notify"].(obj)["emails"].([]any)) != 1 {
		t.Error(r)
	}
	if r := viewer.must(200, "GET", url, nil); r["settings"].(obj)["alerts"].(obj)["notify"].(obj)["emails"] != nil {
		t.Error("viewers see addresses", r)
	}
	run()

	list := viewer.must(200, "GET", "/api/v1/workspaces/"+top+"/weather-alerts?below=true", nil)
	rows := items(list)
	if list["enabled"] != true || len(rows) != 2 || rows[0]["id"] != "a1" || rows[0]["places"].([]any)[0].(obj)["name"] != "Highway" || rows[1]["places"] != nil {
		t.Fatal(list)
	}
	if n := len(items(stranger.must(200, "GET", "/api/v1/workspaces/"+other+"/weather-alerts", nil))); n != 0 {
		t.Error("another workspace has", n)
	}
	stranger.must(404, "GET", "/api/v1/workspaces/"+top+"/weather-alerts", nil)
	area := func(c client, box string) []obj {
		t.Helper()
		return items(c.must(200, "GET", "/api/v1/workspaces/"+top+"/weather-alerts/map?zoom=8&bbox="+box, nil))
	}
	if got := area(viewer, "43,-65,46,-62"); len(got) != 1 || got[0]["places"] != 1.0 || got[0]["words"].(obj)["text"] != "" || len(got[0]["shape"].([]any)) != 1 {
		t.Error(got)
	}
	viewer.must(400, "GET", "/api/v1/workspaces/"+top+"/weather-alerts/map?bbox=1,2,3,4", nil)
	one := viewer.must(200, "GET", "/api/v1/resources/"+road+"/weather-alerts", nil)
	if len(items(one)) != 1 || one["chosen"] != true {
		t.Error(one)
	}
	stranger.must(404, "GET", "/api/v1/resources/"+road+"/weather-alerts", nil)
	if a := viewer.must(200, "GET", "/api/v1/weather-alerts/eccc/a1", nil); a["words"].(obj)["en"].(obj)["text"] != "<b>Ice</b> is coming." || a["gone"] != nil {
		t.Error(a)
	}
	viewer.must(404, "GET", "/api/v1/weather-alerts/eccc/zz", nil)
	alarm := items(viewer.must(200, "GET", "/api/v1/workspaces/"+top+"/alarms", nil))[0]
	if alarm["about"].(obj)["alertId"] != "a1" || alarm["severity"] != "major" {
		t.Error(alarm)
	}

	// What other settings would do.
	p := editor.must(200, "POST", url+"/preview", weatherSettings(obj{"regions": []string{"CA-BC"}}))
	if p["alerts"] != 1.0 || p["alarms"] != 0.0 || len(p["unread"].([]any)) != 0 {
		t.Error(p)
	}
	if p := editor.must(200, "POST", url+"/preview", weatherSettings(nil)); p["alerts"] != 2.0 || p["alarms"] != 1.0 || p["mails"] != 1.0 {
		t.Error(p)
	}
	viewer.must(403, "POST", url+"/preview", weatherSettings(nil))

	// A public link has them only if its dashboard shows them.
	link := func(name string, options obj) string {
		dash := editor.must(201, "POST", "/api/v1/dashboards", obj{"workspaceId": top, "name": name, "spec": obj{"widgets": []any{
			obj{"id": "m", "type": "map", "x": 0, "y": 0, "w": 4, "h": 3, "source": obj{"labels": obj{"kind": "sign"}}, "options": options}}}})["id"].(string)
		g := admin.must(201, "POST", "/api/v1/grants", obj{"ownerWorkspace": top, "resourceId": dash, "granteeKind": "public", "permissions": []string{"read_data"}})
		return "/api/v1/shared/" + g["linkToken"].(string) + "/weather-alerts/map?zoom=5&bbox=43,-65,46,-62"
	}
	public := e.as("")
	if got := items(public.must(200, "GET", link("With", obj{"alerts": true}), nil)); len(got) != 1 {
		t.Error(got)
	}
	public.must(404, "GET", link("Without", obj{"radar": true}), nil)

	// Once it is over, the alarm still leads to its words.
	service.Canada()
	e.eng.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	run()
	if a := viewer.must(200, "GET", "/api/v1/weather-alerts/eccc/a1", nil); a["gone"] != true {
		t.Error(a)
	}
	if r := editor.must(200, "DELETE", url, nil); r["own"] != false {
		t.Error(r)
	}
}

func TestRadarOfWorkspace(t *testing.T) {
	e := newEnvWith(t, "api_radar_us", Options{LookEvery: -1})
	ws, plain := e.workspace("Maine", "maine"), e.workspace("Plain", "plain")
	editor, stranger := e.member(ws, "editor"), e.member(plain, "viewer")
	newest := time.Now().UTC().Truncate(nexrad.Every)
	tiles := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".json") {
			_, _ = w.Write([]byte(`{"meta": {"valid": "` + newest.Format(time.RFC3339) + `"}}`))
			return
		}
		tiles++
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, image.NewNRGBA(image.Rect(0, 0, 512, 512)))
	}))
	defer srv.Close()
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	e.eng.Weather = &geomet.Client{HTTP: dead.Client(), URL: dead.URL}
	e.eng.Nexrad = &nexrad.Client{HTTP: srv.Client(), URL: srv.URL}
	url := "/api/v1/workspaces/" + ws + "/weather"
	editor.must(200, "PUT", url, obj{"alerts": obj{"places": obj{}}, "radar": obj{"source": "nexrad", "within": 12}})
	r := editor.must(200, "GET", "/api/v1/radar?workspace="+ws, nil)
	frames := r["frames"].([]any)
	if r["source"] != "nexrad" || r["problem"] != nil || len(frames) != 13 || r["pictures"].([]any)[0] != "reflectivity" || !strings.Contains(r["credit"].(string), "Iowa") {
		t.Fatal(r["source"], r["problem"], len(frames), r["credit"])
	}
	id := frames[12].(obj)["id"].(string)
	for range 2 {
		if code, _, _ := editor.send("GET", "/api/v1/radar/reflectivity/"+id+"/8/5/5", "", nil); code != 200 {
			t.Error(code)
		}
	}
	if tiles != 1 {
		t.Error("asked", tiles, "times for one tile")
	}
	for path, want := range map[string]int{"reflectivity/" + id + "/9/5/5": 400, "reflectivity/1/4/5/5": 404} {
		if code, _ := editor.do("GET", "/api/v1/radar/"+path, nil); code != want {
			t.Error(path, code)
		}
	}
	if r := stranger.must(200, "GET", "/api/v1/radar?workspace="+ws, nil); r["source"] != "eccc" {
		t.Error("a stranger learns the choice", r["source"])
	}
	road := editor.must(201, "POST", "/api/v1/assets", obj{"workspaceId": ws, "name": "Route 1"})["id"].(string)
	if r := editor.must(200, "GET", "/api/v1/resources/"+road+"/radar", nil); r["usual"].(obj)["within"] != 12.0 || r["off"] != nil {
		t.Error(r)
	}
	editor.must(200, "PUT", url, obj{"alerts": obj{"places": obj{}}, "radar": obj{"source": "off"}})
	if r := editor.must(200, "GET", "/api/v1/radar?workspace="+ws, nil); r["enabled"] != false || r["source"] != "off" {
		t.Error(r)
	}
	if r := editor.must(200, "GET", "/api/v1/resources/"+road+"/radar", nil); r["off"] != true {
		t.Error(r)
	}
}
