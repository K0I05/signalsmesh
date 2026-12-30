package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/phonesim"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestCallLists(t *testing.T) {
	e := newEnvWith(t, "api_call_lists", Options{Sealer: testSealer(t), PublicURL: "https://mesh.example.com"})
	e.eng.Secrets = e.vaultForTest()
	e.eng.PublicURL = e.srv.URL
	sim := phonesim.New()
	phones := httptest.NewServer(sim.Handler())
	t.Cleanup(phones.Close)
	ws := e.workspace("Farm", "farm")
	barn := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Barn 1", "slug": "barn-1", "parentId": ws})["id"].(string)
	other := e.workspace("Neighbour", "neighbour")
	admin, editor, viewer, tenant, neighbour := e.member(ws, "admin"), e.member(ws, "editor"), e.member(ws, "viewer"), e.member(barn, "editor"), e.member(other, "admin")
	lists, service := "/api/v1/workspaces/"+ws+"/call-lists", "/api/v1/workspaces/"+ws+"/phone-service"

	// The account.
	account := map[string]any{"account": "AC" + strings.Repeat("0", 32), "from": "+1 902 555 0100", "url": phones.URL, "reachable": true}
	editor.must(403, "PUT", service, account)
	admin.must(400, "PUT", service, account) // no token
	account["token"] = "very secret"
	r := admin.must(200, "PUT", service, account)
	if v := r["service"].(map[string]any); v["from"] != "+19025550100" || v["own"] != true || v["reachable"] != true || strings.Contains(stringify(r), "very secret") {
		t.Fatal(r)
	}
	delete(account, "token")
	admin.must(200, "PUT", service, account)
	account["url"] = "https://elsewhere.example.com" // where the token would go
	admin.must(400, "PUT", service, account)
	if v := tenant.must(200, "GET", "/api/v1/workspaces/"+barn+"/call-lists", nil)["service"].(map[string]any); v["own"] != false || v["settings"] != nil || v["workspaceName"] != nil {
		t.Fatal(v)
	}

	// Lists.
	early := editor.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", map[string]any{"name": "Early", "spec": map[string]any{"source": map[string]any{"labels": map[string]any{"kind": "none"}, "stream": "x"},
		"condition": map[string]any{"op": "gt", "value": 1}, "severity": "major"}})
	if _, err := e.db.Pool().Exec(t.Context(), `UPDATE alarm_rules SET spec = spec || '{"notify": {"callList": "Barn"}}' WHERE id = $1`, early["id"]); err != nil { // as a starter pack does
		t.Fatal(err)
	}
	if s := stringify(editor.must(200, "GET", lists, nil)["missing"]); s != `{"Barn":["Early"]}` {
		t.Error(s)
	}
	jo, sam := "+19025550101", "+19025550102"
	body := map[string]any{"name": "Barn", "spec": map[string]any{"people": []any{map[string]any{"name": "Jo", "phone": jo, "text": true, "call": true}, map[string]any{"name": "Sam", "phone": sam, "text": true}}}}
	viewer.must(403, "POST", lists, body)
	list := editor.must(201, "POST", lists, body)
	editor.must(409, "POST", lists, body)
	if s := stringify(editor.must(200, "GET", lists, nil)["missing"]); s != "{}" {
		t.Error(s)
	}
	one := "/api/v1/call-lists/" + list["id"].(string)
	if s := stringify(viewer.must(200, "GET", lists, nil)); strings.Contains(s, jo) || !strings.Contains(s, "…0101") {
		t.Error(s)
	}
	neighbour.must(404, "GET", lists, nil)
	neighbour.must(404, "PUT", one, body)
	viewer.must(403, "PUT", one, body)

	// A rule of a workspace inside uses it.
	editor.must(204, "DELETE", "/api/v1/alarm-rules/"+early["id"].(string), nil)
	fan, _ := e.device(barn, "Fan 1", map[string]string{"kind": "fan"}, "")
	tenant.must(201, "POST", "/api/v1/workspaces/"+barn+"/alarm-rules", map[string]any{"name": "Fan stopped", "spec": map[string]any{
		"source": map[string]any{"labels": map[string]any{"kind": "fan"}, "stream": "on"}, "condition": map[string]any{"op": "lt", "value": 1}, "severity": "critical", "notify": map[string]any{"callList": "Barn"}}})
	if l := editor.must(200, "GET", lists, nil)["items"].([]any); stringify(l[0].(map[string]any)["rules"]) != `["Fan stopped"]` {
		t.Error(l)
	}
	body["name"] = "Stable"
	editor.must(409, "PUT", one, body) // the rule would lose it
	body["name"] = "Barn"
	editor.must(200, "PUT", one, body)

	if err := e.db.WriteMany(t.Context(), []store.ResourceValues{{ResourceID: fan, TS: e.eng.Now(), Values: map[string]any{"on": 0.0}}}); err != nil {
		t.Fatal(err)
	}
	step := func() {
		t.Helper()
		if _, err := e.dbExec("UPDATE call_runs SET look_at = now() - interval '1 minute'"); err != nil {
			t.Fatal(err)
		}
		if err := e.eng.Calls(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.eng.RunAlarms(t.Context()); err != nil {
		t.Fatal(err)
	}
	step()
	items := sim.Items()
	if len(items) != 2 || items[1].Way != "call" {
		t.Fatalf("%+v", items)
	}
	runs := "/api/v1/workspaces/" + ws + "/call-runs"
	first := func(c client, path string) map[string]any {
		return c.must(200, "GET", path, nil)["items"].([]any)[0].(map[string]any)
	}
	if x := first(tenant, "/api/v1/workspaces/"+barn+"/call-runs"); x["state"] != "calling" || x["next"] != "Sam" || strings.Contains(stringify(x), jo) || !strings.Contains(stringify(x), "Fan stopped on Fan 1") {
		t.Errorf("%v", x)
	}
	if l := viewer.must(200, "GET", runs, nil)["items"].([]any); len(l) != 0 {
		t.Error(l)
	}

	// Jo picks up and presses a key.
	call := items[1].SID
	for _, do := range []string{"answer", "1"} {
		if err := sim.Act(call, do); err != nil {
			t.Fatal(err)
		}
	}
	if x := sim.Items()[1]; x.Status != "completed" || !strings.Contains(x.Lines[len(x.Lines)-1], "The others know") {
		t.Errorf("%+v", x)
	}
	if x := first(viewer, runs+"?below=true"); x["state"] != "taken" || x["takenBy"] != "Jo" {
		t.Errorf("%v", x)
	}
	alarms := viewer.must(200, "GET", "/api/v1/workspaces/"+barn+"/alarms", nil)["items"].([]any)
	if a := alarms[0].(map[string]any); a["ackedByName"] != "Jo" || a["ackNote"] != "Answered by phone call" {
		t.Errorf("%v", a)
	}
	if s := stringify(viewer.must(200, "GET", "/api/v1/workspaces/"+barn+"/log", nil)); !strings.Contains(s, `"Jo"`) {
		t.Errorf("not in the operator log: %s", s)
	}
	// Nobody else can answer with a made up address.
	res, err := http.PostForm(e.srv.URL+"/api/v1/calls/0123", url.Values{"Digits": {"1"}})
	if err != nil || res.StatusCode != 404 {
		t.Errorf("%v %v", res, err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()

	// A test.
	viewer.must(403, "POST", one+"/test", map[string]any{"phone": sam})
	editor.must(400, "POST", one+"/test", map[string]any{"phone": "+19025550109"})
	editor.must(202, "POST", one+"/test", map[string]any{"phone": sam})
	step()
	sim.Write(sam, "+19025550100", "1")
	step()
	if x := first(editor, one+"/runs"); x["test"] != true || x["state"] != "taken" || x["takenBy"] != "Sam" {
		t.Errorf("%v", x)
	}

	admin.must(200, "DELETE", service, nil)
	editor.must(409, "POST", one+"/test", map[string]any{"phone": sam})
	editor.must(204, "DELETE", one, nil)
}
