package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/engine"
)

func testSealer(t *testing.T) *auth.Sealer {
	s, err := auth.NewSealer(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignupAndQuotas(t *testing.T) {
	e := newEnv(t, "api_signup")
	anon := e.as("")
	body := map[string]any{"email": "new@corp.example", "password": "long enough pass", "workspace": "Acme Farms"}
	anon.must(403, "POST", "/api/v1/auth/signup", body) // closed by default
	if p := anon.must(200, "GET", "/api/v1/auth/providers", nil); p["signup"] != false {
		t.Fatalf("providers: %v", p)
	}

	e.root.must(200, "PUT", "/api/v1/settings/signup", map[string]any{
		"enabled": true, "allowedDomains": []string{"@corp.example"},
		"quota": map[string]any{"maxDevices": 2, "maxDashboards": 1, "maxPointsPerDay": 5},
	})
	anon.must(403, "POST", "/api/v1/auth/signup", map[string]any{"email": "x@other.example", "password": "long enough pass", "workspace": "X"})
	out := anon.must(200, "POST", "/api/v1/auth/signup", body)
	anon.must(409, "POST", "/api/v1/auth/signup", body) // same email again
	me := e.as("Bearer " + out["token"].(string))
	ms := me.must(200, "GET", "/api/v1/me", nil)["memberships"].([]any)
	if len(ms) != 1 || ms[0].(map[string]any)["role"] != "owner" {
		t.Fatalf("memberships %v", ms)
	}
	ws := ms[0].(map[string]any)["workspaceId"].(string)

	// Device quota counts the whole tree, including child workspaces.
	child := me.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Barn", "slug": "barn-1", "parentId": ws})["id"].(string)
	d1 := me.must(201, "POST", "/api/v1/devices", map[string]any{"workspaceId": ws, "name": "a"})
	me.must(201, "POST", "/api/v1/devices", map[string]any{"workspaceId": child, "name": "b"})
	if code, res := me.do("POST", "/api/v1/devices", map[string]any{"workspaceId": child, "name": "c"}); code != 403 || !strings.Contains(res["error"].(string), "quota") {
		t.Fatalf("third device: %d %v", code, res)
	}
	code, imp := me.raw("POST", "/api/v1/devices/import?workspace="+ws, "name\nz1\n")
	if code != 200 || !strings.Contains(imp, "device quota reached") {
		t.Fatalf("import: %d %s", code, imp)
	}

	// Daily data quota: 5 points, then 429 and nothing stored.
	dev := e.as("Device " + d1["token"].(string))
	dev.must(202, "POST", "/api/v1/ingest", map[string]any{"a": 1, "b": 2, "c": 3})
	dev.must(429, "POST", "/api/v1/ingest", map[string]any{"a": 1, "b": 2, "c": 3})
	dev.must(202, "POST", "/api/v1/ingest", map[string]any{"a": 1, "b": 2})
	q := me.must(200, "GET", "/api/v1/workspaces/"+child+"/quota", nil)
	usage := q["usage"].([]any)
	if q["topWorkspaceId"] != ws || len(usage) != 1 || usage[0].(map[string]any)["pointsIn"] != float64(5) {
		t.Fatalf("quota view: %v", q)
	}
	if used := q["used"].(map[string]any); used["devices"] != float64(2) {
		t.Fatalf("used: %v", used)
	}

	// Only install admins set quotas, and only on top-level workspaces.
	me.must(403, "PUT", "/api/v1/workspaces/"+ws+"/quota", map[string]any{"maxDevices": 100})
	e.root.must(400, "PUT", "/api/v1/workspaces/"+child+"/quota", map[string]any{"maxDevices": 100})
	e.root.must(200, "PUT", "/api/v1/workspaces/"+ws+"/quota", map[string]any{"maxDevices": 3})
	me.must(201, "POST", "/api/v1/devices", map[string]any{"workspaceId": child, "name": "c"})

	// Dashboards and bundles respect the dashboard quota.
	me.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "one", "spec": map[string]any{"widgets": []any{}}})
}

func TestBranding(t *testing.T) {
	e := newEnv(t, "api_brand")
	if b := e.as("").must(200, "GET", "/api/v1/branding", nil); b["name"] != "SignalsMesh" {
		t.Fatal(b)
	}
	e.root.must(400, "PUT", "/api/v1/settings/branding", map[string]any{"primaryColor": "red"})
	e.root.must(400, "PUT", "/api/v1/settings/branding", map[string]any{"logoUrl": "javascript:alert(1)"})
	host := strings.TrimPrefix(e.srv.URL, "http://")
	hostname := host[:strings.LastIndexByte(host, ':')]
	e.root.must(200, "PUT", "/api/v1/settings/branding", map[string]any{
		"name": "GridWatch", "primaryColor": "#0a7d4f",
		"hosts": map[string]any{hostname: map[string]any{"name": "Client Portal"}},
	})
	b := e.as("").must(200, "GET", "/api/v1/branding", nil)
	if b["name"] != "Client Portal" || b["primaryColor"] != "#0a7d4f" || b["hosts"] != nil {
		t.Fatal(b)
	}
	// The installable app's manifest carries the host's brand too.
	m := e.as("").must(200, "GET", "/manifest.webmanifest", nil)
	if m["name"] != "Client Portal" || m["theme_color"] != "#0a7d4f" || m["display"] != "standalone" || len(m["icons"].([]any)) != 3 {
		t.Fatal(m)
	}
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "b@x.example"})
	tok := e.as("Bearer " + u["token"].(string))
	tok.must(403, "PUT", "/api/v1/settings/branding", map[string]any{"name": "mine"})
	if url := tok.must(200, "POST", "/api/v1/me/totp/setup", nil)["url"].(string); !strings.Contains(url, "issuer=Client") {
		t.Fatal(url)
	}
}

func TestSecretsAndIntegrations(t *testing.T) {
	// Without a server key, secrets are refused.
	plain := newEnv(t, "api_nokey")
	pws := plain.workspace("P", "p")
	plain.root.must(409, "PUT", "/api/v1/workspaces/"+pws+"/secrets/x", map[string]any{"value": "v"})

	e := newEnvWith(t, "api_integr", Options{Sealer: testSealer(t)})
	parent := e.workspace("Org", "org")
	ws := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Farm", "slug": "farm", "parentId": parent})["id"].(string)
	e.root.must(400, "PUT", "/api/v1/workspaces/"+ws+"/secrets/9bad", map[string]any{"value": "v"})
	// A secret on the parent is usable by the child.
	e.root.must(204, "PUT", "/api/v1/workspaces/"+parent+"/secrets/ttn-hook", map[string]any{"value": "s3cret"})
	list := e.root.must(200, "GET", "/api/v1/workspaces/"+parent+"/secrets", nil)
	if items := items(list); len(items) != 1 || items[0]["value"] != nil || items[0]["sealed"] != nil {
		t.Fatalf("secrets list leaks: %v", list)
	}
	var stored string
	if err := e.dbQueryRow(`SELECT sealed FROM workspace_secrets`, &stored); err != nil || strings.Contains(stored, "s3cret") || !strings.HasPrefix(stored, "v1:") {
		t.Fatalf("secret stored as %q (%v)", stored, err)
	}

	// Bad converters are refused.
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "x", "spec": map[string]any{"preset": "nope"}})
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "x", "spec": map[string]any{"device": "id", "bogus": 1}})

	out := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "TTN", "spec": map[string]any{
		"preset": "ttn", "createDevices": true, "labels": map[string]string{"kind": "environment"},
		"verify": map[string]any{"header": "X-Hook-Secret", "secret": "ttn-hook"},
	}})
	hookURL := out["url"].(string)
	id := out["integration"].(map[string]any)["id"].(string)
	if !strings.HasPrefix(hookURL, e.srv.URL+"/api/v1/hooks/smi_") {
		t.Fatal(hookURL)
	}
	post := func(secret, body string, query string) (int, string) {
		req, _ := http.NewRequest("POST", hookURL+query, strings.NewReader(body))
		if secret != "" {
			req.Header.Set("X-Hook-Secret", secret)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b strings.Builder
		buf := make([]byte, 4096)
		n, _ := res.Body.Read(buf)
		b.Write(buf[:n])
		return res.StatusCode, b.String()
	}
	uplink := `{"end_device_ids":{"device_id":"room-12"},"received_at":"2026-12-20T10:00:00Z",
		"uplink_message":{"decoded_payload":{"temperature":21.5},"rx_metadata":[{"rssi":-90,"snr":5}]}}`
	if code, _ := post("", uplink, ""); code != 401 {
		t.Fatal("missing secret accepted")
	}
	if code, _ := post("wrong", uplink, ""); code != 401 {
		t.Fatal("wrong secret accepted")
	}
	if code, body := post("s3cret", uplink, ""); code != 202 || !strings.Contains(body, `"accepted":3`) {
		t.Fatalf("hook: %d %s", code, body)
	}
	devs := items(e.root.must(200, "GET", "/api/v1/devices?workspace="+ws, nil))
	if len(devs) != 1 || devs[0]["name"] != "room-12" || devs[0]["labels"].(map[string]any)["kind"] != "environment" {
		t.Fatalf("devices: %v", devs)
	}
	latest := e.root.must(200, "GET", "/api/v1/devices/"+devs[0]["id"].(string)+"/latest", nil)
	if !strings.Contains(stringify(latest), "21.5") {
		t.Fatalf("latest: %v", latest)
	}
	if code, body := post("s3cret", `{"end_device_ids":{"device_id":"room-12"}}`, ""); code != 202 || !strings.Contains(body, `"skipped":1`) {
		t.Fatalf("join message: %d %s", code, body)
	}
	if code, _ := post("s3cret", `not json`, ""); code != 400 {
		t.Fatal("bad body accepted")
	}
	x := e.root.must(200, "GET", "/api/v1/integrations/"+id, nil)
	if x["received"] != float64(1) || !strings.Contains(x["lastError"].(string), "JSON") {
		t.Fatalf("integration status: %v", x)
	}

	// Test a converter without storing.
	code, res := e.root.raw("POST", "/api/v1/integrations/"+id+"/test", uplink)
	if code != 200 || !strings.Contains(res, `"device":"room-12"`) {
		t.Fatalf("test: %d %s", code, res)
	}
	// Rotating the URL retires the old one; turning it off refuses posts.
	newURL := e.root.must(200, "POST", "/api/v1/integrations/"+id+"/token", nil)["url"].(string)
	if code, _ := post("s3cret", uplink, ""); code != 404 {
		t.Fatal("old URL still works")
	}
	hookURL = newURL
	e.root.must(200, "PUT", "/api/v1/integrations/"+id, map[string]any{"name": "TTN", "enabled": false, "spec": map[string]any{"preset": "ttn"}})
	if code, _ := post("", uplink, ""); code != 503 {
		t.Fatal("disabled integration accepted data")
	}

	// ChirpStack: non-"up" events are ignored; unknown devices are refused without createDevices.
	cs := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "CS", "spec": map[string]any{"preset": "chirpstack"}})
	hookURL = cs["url"].(string)
	up := `{"deviceInfo":{"deviceName":"room-12"},"time":"2026-12-20T11:00:00Z","object":{"temperature":22}}`
	if code, _ := post("", up, "?event=join"); code != 204 {
		t.Fatal("join event not ignored")
	}
	if code, _ := post("", up, "?event=up"); code != 202 {
		t.Fatal("up event refused")
	}
	if code, body := post("", strings.Replace(up, "room-12", "ghost", 1), "?event=up"); code != 422 || !strings.Contains(body, "createDevices") {
		t.Fatalf("unknown device: %d %s", code, body)
	}

	// Alarm webhooks can use secrets in the URL and headers.
	var mu sync.Mutex
	var gotAuth string
	sink := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization") + "|" + r.URL.Query().Get("k")
		mu.Unlock()
	})
	srv := newHTTPServer(t, sink)
	e.root.must(204, "PUT", "/api/v1/workspaces/"+ws+"/secrets/hook-token", map[string]any{"value": "abc"})
	e.eng.Secrets = e.vaultForTest()
	e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", map[string]any{"name": "warm", "spec": map[string]any{
		"source": map[string]any{"labels": map[string]string{"kind": "environment"}, "stream": "temperature"}, "condition": map[string]any{"op": "gt", "value": 20},
		"notify": map[string]any{"webhook": srv + "/?k=${secret:hook-token}", "headers": map[string]string{"Authorization": "Bearer ${secret:ttn-hook}"}},
	}})
	if err := e.eng.RunAlarms(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotAuth != "Bearer s3cret|abc" {
		t.Fatalf("webhook got %q", gotAuth)
	}
}

type fakeMailer struct {
	mu   sync.Mutex
	sent []engine.Mail
}

func (f *fakeMailer) Send(m engine.Mail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

func TestReportsAndPacks(t *testing.T) {
	e := newEnv(t, "api_reports")
	mail := &fakeMailer{}
	e.eng.Mail = mail
	ws := e.workspace("Site", "site")

	// Packs: list, dry run, install, install again changes nothing.
	ps := items(e.root.must(200, "GET", "/api/v1/packs", nil))
	if len(ps) != 13 {
		t.Fatal(ps)
	}
	for _, p := range ps {
		name := p["name"].(string)
		code, out := e.root.raw("POST", "/api/v1/workspaces/"+ws+"/packs/"+name+"?dryRun=true", "")
		if code != 200 || strings.Contains(out, `"update"`) {
			t.Fatalf("%s dry run: %d %s", name, code, out)
		}
		if code, out = e.root.raw("POST", "/api/v1/workspaces/"+ws+"/packs/"+name, ""); code != 200 {
			t.Fatalf("%s install: %d %s", name, code, out)
		}
		if _, out = e.root.raw("POST", "/api/v1/workspaces/"+ws+"/packs/"+name, ""); strings.Contains(out, `"create"`) || strings.Contains(out, `"update"`) {
			t.Fatalf("%s reinstall changed things: %s", name, out)
		}
	}
	// Installing over the older cold chain pack changes the Frozen
	// rule and adds the freezer one.
	if _, err := e.dbExec(`UPDATE alarm_rules SET spec = spec - 'except' WHERE name = 'Frozen'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.dbExec(`DELETE FROM alarm_rules WHERE name = 'Freezer too warm'`); err != nil {
		t.Fatal(err)
	}
	if _, out := e.root.raw("POST", "/api/v1/workspaces/"+ws+"/packs/cold-chain", ""); strings.Count(out, `"update"`) != 1 || strings.Count(out, `"create"`) != 1 {
		t.Fatalf("cold chain upgrade: %s", out)
	}
	e.root.must(404, "POST", "/api/v1/workspaces/"+ws+"/packs/nope", nil)
	// Packs write a bare "y:", which YAML 1.1 reads as true; rows must survive.
	var stacked int
	if err := e.dbQueryRow(`SELECT count(*) FROM resources r, jsonb_path_query(to_jsonb(r), '$.**.widgets[*]') w
		WHERE r.kind = 'dashboard' AND (w->>'y')::int > 0`, &stacked); err != nil || stacked < len(ps) {
		t.Fatalf("%d widgets below the first row (%v)", stacked, err)
	}

	_, tok := e.device(ws, "fridge-1", map[string]string{"kind": "cold-storage"}, "")
	e.device(ws, "fridge-2", map[string]string{"kind": "cold-storage"}, "")
	dev := e.as("Device " + tok)
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Truncate(24 * time.Hour)
	for i, v := range []float64{4, 6, 5} {
		dev.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": yesterday.Add(time.Duration(i+1) * time.Hour).Format(time.RFC3339), "values": map[string]any{"temperature": v}})
	}

	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "r", "spec": map[string]any{"period": "hourly", "recipients": []string{"a@example.com"}}})
	rep := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Daily cold chain", "spec": map[string]any{
		"labels": map[string]string{"kind": "cold-storage"}, "streams": []string{"temperature"}, "period": "day", "at": "06:00",
		"recipients": []string{"ops@example.com"},
	}})
	id := rep["id"].(string)
	pv := e.root.must(200, "GET", "/api/v1/reports/"+id+"/preview", nil)
	csv := pv["csv"].(string)
	if !strings.Contains(csv, "fridge-1,temperature,3,4,5,6,5") || !strings.Contains(pv["text"].(string), "No data from: fridge-2") {
		t.Fatalf("preview: %v", pv)
	}
	e.root.must(204, "POST", "/api/v1/reports/"+id+"/send", nil)
	mail.mu.Lock()
	if len(mail.sent) != 1 || mail.sent[0].To[0] != "ops@example.com" || len(mail.sent[0].Attachments) != 1 {
		t.Fatalf("mail: %+v", mail.sent)
	}
	mail.mu.Unlock()

	// The engine sends due reports and schedules the next run.
	if _, err := e.dbExec(`UPDATE reports SET next_run_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.RunReports(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := e.root.must(200, "GET", "/api/v1/reports/"+id, nil)
	next, _ := time.Parse(time.RFC3339, r["nextRunAt"].(string))
	if r["lastRunAt"] == nil || !next.After(time.Now()) || r["lastError"] != "" {
		t.Fatalf("after run: %v", r)
	}
	mail.mu.Lock()
	defer mail.mu.Unlock()
	if len(mail.sent) != 2 {
		t.Fatalf("engine did not send: %d", len(mail.sent))
	}
}

func TestEditorsCannotUseSecrets(t *testing.T) {
	e := newEnvWith(t, "api_secret_roles", Options{Sealer: testSealer(t)})
	ws := e.workspace("W", "w")
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ed@x.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "ed@x.example", "role": "editor"})
	ed := e.as("Bearer " + u["token"].(string))
	ed.must(403, "GET", "/api/v1/workspaces/"+ws+"/secrets", nil)
	ed.must(403, "PUT", "/api/v1/workspaces/"+ws+"/secrets/k", map[string]any{"value": "v"})
	rule := map[string]any{"name": "r", "spec": map[string]any{
		"source": map[string]any{"labels": map[string]string{"a": "b"}, "stream": "t"}, "condition": map[string]any{"op": "gt", "value": 1},
		"notify": map[string]any{"webhook": "https://example.com/?k=${secret:k}"},
	}}
	ed.must(403, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", rule)
	code, out := ed.raw("POST", "/api/v1/workspaces/"+ws+"/apply", "apiVersion: signalsmesh/v1\nalarmRules:\n- name: r\n  spec:\n    source: {labels: {a: b}, stream: t}\n    condition: {op: gt, value: 1}\n    notify: {webhook: 'https://example.com/?k=${secret:k}'}\n")
	if code != 400 || !strings.Contains(out, "only workspace admins") {
		t.Fatalf("bundle: %d %s", code, out)
	}
	e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", rule)
}
