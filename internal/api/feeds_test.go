package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/feeds/feedstest"
	"github.com/K0I05/signalsmesh/internal/secrets"
)

func TestFeeds(t *testing.T) {
	e := newEnv(t, "api_feeds")
	ws := e.workspace("Province", "province")
	editor, viewer, stranger := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(e.workspace("City", "city"), "viewer")
	const area = "44,-64,45,-63"
	list, add := "/api/v1/feeds/airports/stations?area=", "/api/v1/workspaces/"+ws+"/feeds/airports"
	// Switched off, there are none.
	if n := len(items(viewer.must(200, "GET", "/api/v1/feeds", nil))); n != 0 {
		t.Fatal(n)
	}
	viewer.must(404, "GET", list+area, nil)

	net := &feedstest.Net{}
	net.Set("stationinfo", `[{"icaoId":"CYAA","site":"Bay","lat":44.6,"lon":-63.5,"siteType":["METAR"]},{"icaoId":"CYBB","site":"Hill","lat":44.7,"lon":-63.5,"siteType":["METAR"]}]`)
	net.Set("data/metar", fmt.Sprintf(`[{"icaoId":"CYAA","obsTime":%d,"temp":3}]`, time.Now().Unix()))
	e.eng.Feeds = &feeds.Client{HTTP: net.Client()}
	if n := len(items(viewer.must(200, "GET", "/api/v1/feeds", nil))); n != len(feeds.Sources) {
		t.Error(n)
	}
	if n := len(items(viewer.must(200, "GET", list+area, nil))); n != 2 {
		t.Error(n)
	}
	for _, bad := range []string{"", "1,2,3", "a,b,c,d", "10,-64,45,-63", "45,-64,44,-63", "NaN,-64,45,-63"} {
		viewer.must(400, "GET", list+bad, nil)
	}
	viewer.must(404, "GET", "/api/v1/feeds/moon/stations?area="+area, nil)

	body := func(area string, ids ...string) map[string]any { return map[string]any{"area": area, "stations": ids} }
	viewer.must(403, "POST", add, body(area, "CYAA"))
	editor.must(400, "POST", add, body(area))
	editor.must(400, "POST", add, body(area, "CYZZ")) // not there
	editor.must(400, "POST", add, map[string]any{"area": area, "stations": []string{"CYAA"}, "labels": map[string]string{"a b": "x"}})
	made := items(editor.must(201, "POST", add, map[string]any{"area": area, "stations": []string{"CYAA"}, "labels": map[string]string{"region": "north"}}))
	if len(made) != 1 {
		t.Fatal(made)
	}
	labels := made[0]["labels"].(map[string]any)
	if made[0]["name"] != "Bay" || labels["kind"] != "weather-station" || labels["feed"] != "airports" || labels["region"] != "north" {
		t.Error(made[0])
	}
	again := editor.must(201, "POST", add, body(area, "CYAA", "CYBB"))
	if again["had"] != 1.0 || len(items(again)) != 1 {
		t.Error(again)
	}
	id := made[0]["id"].(string)
	if at := editor.must(200, "GET", "/api/v1/resources/"+id+"/attributes", nil); !strings.Contains(fmt.Sprint(at), "44.6") {
		t.Error("no position", at)
	}
	if err := e.eng.RunFeeds(t.Context()); err != nil {
		t.Fatal(err)
	}
	info := viewer.must(200, "GET", "/api/v1/devices/"+id+"/feed", nil)
	if x := info["feed"].(map[string]any); x["station"] != "CYAA" || x["checkedAt"] == nil || x["problem"] != nil || info["from"].(map[string]any)["credit"] == "" {
		t.Error(info)
	}
	stranger.must(404, "GET", "/api/v1/devices/"+id+"/feed", nil)
	own, _ := e.device(ws, "Ours", nil, "")
	if info := viewer.must(200, "GET", "/api/v1/devices/"+own+"/feed", nil); info["feed"] != nil {
		t.Error(info)
	}
	// It is someone else's station: no commands, no token.
	editor.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "reboot"})
	editor.must(409, "POST", "/api/v1/devices/"+id+"/token", nil)

	net.Down("aviationweather.gov", 503)
	if r := viewer.must(502, "GET", list+area, nil); !strings.Contains(fmt.Sprint(r), "503") {
		t.Error(r)
	}
}

func TestFetchingIntegration(t *testing.T) {
	e := newEnvWith(t, "api_fetching", Options{Sealer: testSealer(t)})
	e.eng.Secrets = &secrets.Vault{DB: e.db, Sealer: testSealer(t)}
	ws := e.workspace("Farm", "farm")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "s3cret" {
			w.WriteHeader(403)
			return
		}
		_, _ = fmt.Fprint(w, `{"list": [{"id": "A", "data": {"temperature": 4}}]}`)
	}))
	defer srv.Close()
	path := "/api/v1/workspaces/" + ws + "/integrations"
	in := func(fetch map[string]any, more ...string) map[string]any {
		spec := map[string]any{"items": "list", "device": "id", "values": "data", "createDevices": true, "fetch": fetch}
		for _, k := range more {
			spec[k] = map[string]any{"header": "X", "secret": "y"}
		}
		return map[string]any{"name": "Weather", "spec": spec}
	}
	address := srv.URL + "/?token=${secret:key}"
	e.root.must(400, "POST", path, in(map[string]any{"url": "ftp://x/", "every": 60}))
	e.root.must(400, "POST", path, in(map[string]any{"url": address, "every": 10}))
	e.root.must(400, "POST", path, in(map[string]any{"url": address, "every": 60, "headers": map[string]any{"a\nb": "c"}}))
	e.root.must(400, "POST", path, in(map[string]any{"url": address, "every": 60}, "verify"))
	out := e.root.must(201, "POST", path, in(map[string]any{"url": address, "every": 60}))
	if out["url"] != nil {
		t.Error("an address to post to", out)
	}
	test := "/api/v1/integrations/" + out["integration"].(map[string]any)["id"].(string) + "/test"
	// Without the secret it does not work, and says so without the address.
	if code, msg := e.root.raw("POST", test, ""); code != 502 || strings.Contains(msg, srv.URL) {
		t.Error(code, msg)
	}
	e.root.must(204, "PUT", "/api/v1/workspaces/"+ws+"/secrets/key", map[string]any{"value": "s3cret"})
	if code, msg := e.root.raw("POST", test, ""); code != 200 || !strings.Contains(msg, `"temperature":4`) {
		t.Error(code, msg)
	}
	if err := e.eng.RunFetches(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := items(e.root.must(200, "GET", path, nil))[0]; x["received"] != 1.0 || x["lastError"] != "" {
		t.Error(x)
	}
}
