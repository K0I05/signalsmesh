package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/geomet/geomettest"
)

func TestRadar(t *testing.T) {
	e := newEnv(t, "api_radar")
	ws, other := e.workspace("Province", "province"), e.workspace("City", "city")
	editor, viewer, neighbour, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(other, "viewer"), e.member(ws, "admin")
	if r := viewer.must(200, "GET", "/api/v1/radar", nil); r["enabled"] != false {
		t.Fatal(r)
	}
	newest := time.Now().UTC().Truncate(geomet.RadarEvery)
	service := &geomettest.Service{Radar: func() time.Time { return newest }, Echo: func(_, lon float64, at time.Time) geomettest.Echo {
		if lon < -64.5+at.Sub(newest).Hours() {
			return geomettest.Echo{Fall: geomet.RainFall, Rate: 4}
		}
		return geomettest.Echo{}
	}}
	srv := httptest.NewServer(service)
	defer srv.Close()
	e.eng.Weather = &geomet.Client{HTTP: srv.Client(), URL: srv.URL}

	r := viewer.must(200, "GET", "/api/v1/radar", nil)
	frames := r["frames"].([]any)
	if r["enabled"] != true || len(frames) != 11+12 || r["credit"] == "" || len(r["scales"].(map[string]any)["rain"].([]any)) != 14 {
		t.Fatal(r["enabled"], len(frames))
	}
	last := frames[len(frames)-1].(map[string]any)
	if last["ahead"] != true || frames[10].(map[string]any)["ahead"] != nil {
		t.Fatal(last, frames[10])
	}
	get := func(auth, path string) (int, string, string) {
		t.Helper()
		q, _ := http.NewRequestWithContext(t.Context(), "GET", e.srv.URL+path, nil)
		q.Header.Set("Authorization", auth)
		resp, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Error(err)
			return 0, "", ""
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	tile := func(picture, frame any, at string) string {
		return fmt.Sprintf("/api/v1/radar/%s/%v/%s", picture, frame, at)
	}

	// Many who look at the same place make one request.
	before := service.Requests.Load()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if code, kind, b := get(viewer.auth, tile("rain", last["id"], "4/5/5")); code != 200 || kind != "image/png" || !strings.HasPrefix(b, "\x89PNG") {
				t.Error(code, kind)
			}
		})
	}
	wg.Wait()
	if n := service.Requests.Load() - before; n != 1 {
		t.Fatal(n)
	}
	now := newest.Unix()
	for path, want := range map[string]int{
		tile("type", now, "4/5/5"): 200, tile("type", last["id"], "4/5/5"): 404, tile("rain", now-60, "4/5/5"): 404, tile("rain", now+360, "4/5/5"): 404,
		tile("rain", now, "4/16/5"): 400, tile("rain", now, "8/5/5"): 400, tile("wind", now, "4/5/5"): 400, tile("rain", "x", "4/5/5"): 400, tile("rain", now, "-1/0/0"): 400,
	} {
		if code, _, b := get(viewer.auth, path); code != want {
			t.Error(path, code, b)
		}
	}
	if code, _, _ := get("", tile("rain", now, "4/5/5")); code != 401 {
		t.Fatal(code)
	}

	// A public link has it only if its dashboard shows it.
	link := func(options map[string]any) string {
		dash := editor.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": fmt.Sprint("Map ", options), "spec": map[string]any{"widgets": []any{
			map[string]any{"id": "m", "type": "map", "x": 0, "y": 0, "w": 4, "h": 3, "source": map[string]any{"labels": map[string]string{"kind": "sign"}}, "options": options}}}})["id"].(string)
		g := admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": dash, "granteeKind": "public", "permissions": []string{"read_data"}})
		return "/api/v1/shared/" + g["linkToken"].(string) + "/radar"
	}
	with, without := link(map[string]any{"radar": true}), link(map[string]any{"trail": true})
	if code, _, b := get("", with); code != 200 || !strings.Contains(b, `"enabled":true`) {
		t.Fatal(code, b)
	}
	if code, _, _ := get("", with+fmt.Sprintf("/rain/%d/4/5/5", now)); code != 200 {
		t.Fatal(code)
	}
	if _, _, b := get("", without); !strings.Contains(b, `"enabled":false`) {
		t.Fatal(b)
	}
	if code, _, _ := get("", without+fmt.Sprintf("/rain/%d/4/5/5", now)); code != 404 {
		t.Fatal(code)
	}

	// A road that is watched.
	road := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Highway", "labels": map[string]string{"kind": "road-segment"}})["id"].(string)
	path := "/api/v1/resources/" + road + "/radar"
	if r := viewer.must(200, "GET", path, nil); r["available"] != true || r["enabled"] != false {
		t.Fatal(r)
	}
	set := func(v map[string]any) {
		editor.must(200, "PUT", "/api/v1/resources/"+road+"/attributes/server", map[string]any{"path": []any{[]any{44.6, -64.0}, []any{44.7, -64.0}}, "radar_watch": v})
	}
	set(map[string]any{"enabled": true, "within": 500})
	if r := viewer.must(200, "GET", path, nil); r["problem"] == nil {
		t.Fatal(r)
	}
	set(map[string]any{"enabled": true})
	if err := e.eng.RunRadar(t.Context()); err != nil {
		t.Fatal(err)
	}
	r = viewer.must(200, "GET", path, nil)
	if r["soon"] != true || r["problem"] != nil || r["at"] == nil || r["outlook"].(map[string]any)["kind"] != "rain" {
		t.Fatal(r)
	}
	neighbour.must(404, "GET", path, nil)

	// An old picture says nothing about the next hour, also if it had nothing.
	x, err := e.db.RadarWatch(t.Context(), road)
	if err != nil {
		t.Fatal(err)
	}
	x.Soon, x.At = false, x.At.Add(-time.Hour)
	if err := e.db.SetRadarWatch(t.Context(), x); err != nil {
		t.Fatal(err)
	}
	if r = viewer.must(200, "GET", path, nil); r["outlook"] != nil || r["problem"] == nil || r["at"] == nil {
		t.Fatal(r)
	}

	// Without the service, the map says why.
	service.Down.Store(true)
	newest = newest.Add(geomet.RadarEvery)
	if code, _, _ := get(viewer.auth, tile("rain", now, "4/5/6")); code != 502 {
		t.Fatal(code)
	}
}
