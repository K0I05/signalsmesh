package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

type client struct {
	t    *testing.T
	base string
	auth string
}

func (c client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if c.auth != "" {
		req.Header.Set("Authorization", c.auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c client) must(want int, method, path string, body any) map[string]any {
	c.t.Helper()
	code, out := c.do(method, path, body)
	if code != want {
		c.t.Fatalf("%s %s: got %d want %d: %v", method, path, code, want, out)
	}
	return out
}

func items(m map[string]any) []map[string]any {
	var out []map[string]any
	for _, v := range m["items"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func names(m map[string]any) []string {
	var out []string
	for _, it := range items(m) {
		out = append(out, it["name"].(string))
	}
	return out
}

// TestSharingScenario walks the core promise: an installer shares one site's
// devices with a client workspace, scoped to one stream and a data window,
// new devices join automatically, and revoking ends access.
func TestSharingScenario(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "api"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ := db.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	adminToken, _ := db.CreateAPIToken(ctx, admin.ID, "t")

	srv := httptest.NewServer(New(db, engine.New(db), nil))
	defer srv.Close()
	anon := client{t: t, base: srv.URL}
	root := client{t: t, base: srv.URL, auth: "Bearer " + adminToken}

	anon.must(401, "GET", "/api/v1/devices", nil)
	anon.must(200, "GET", "/healthz", nil)

	installer := root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Installer", "slug": "installer"})["id"].(string)
	acmeWS := root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Acme", "slug": "acme"})["id"].(string)
	site := root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Hangar 7", "slug": "hangar-7", "parentId": installer})["id"].(string)

	newUser := func(email, ws, role string) client {
		out := root.must(201, "POST", "/api/v1/users", map[string]any{"email": email})
		root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": email, "role": role})
		return client{t: t, base: srv.URL, auth: "Bearer " + out["token"].(string)}
	}
	tech := newUser("tech@installer", installer, "admin")
	acme := newUser("ops@acme", acmeWS, "viewer")
	acmeAdmin := newUser("boss@acme", acmeWS, "admin")
	betaWS := root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Beta Services", "slug": "beta"})["id"].(string)
	beta := newUser("ops@beta", betaWS, "viewer")

	// Workspace picker: find a workspace by slug without listing them all.
	if got := tech.must(200, "GET", "/api/v1/workspaces/lookup?slug=acme", nil); got["id"] != acmeWS || got["name"] != "Acme" {
		t.Fatalf("lookup: %v", got)
	}
	tech.must(404, "GET", "/api/v1/workspaces/lookup?slug=nope", nil)

	// Parent-workspace members see and manage the child site.
	dev := func(name, label string) (string, string) {
		out := tech.must(201, "POST", "/api/v1/devices", map[string]any{"workspaceId": site, "name": name, "labels": map[string]string{"site": label, "model": "th-200"}})
		return out["device"].(map[string]any)["id"].(string), out["token"].(string)
	}
	th1, th1Token := dev("th-1", "hangar-7")
	dev("th-2", "dock-2")
	acme.must(403, "POST", "/api/v1/devices", map[string]any{"workspaceId": acmeWS, "name": "x"})
	acme.must(403, "POST", "/api/v1/devices", map[string]any{"workspaceId": site, "name": "x"})

	// Ingest: one old point, one recent point with two streams.
	devc := client{t: t, base: srv.URL, auth: "Device " + th1Token}
	old := time.Now().Add(-48 * time.Hour).UTC()
	devc.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": old.Format(time.RFC3339), "values": map[string]any{"temperature": 15.0}})
	devc.must(202, "POST", "/api/v1/ingest", map[string]any{"temperature": 21.5, "door_code": "1234"})
	client{t: t, base: srv.URL, auth: "Device smd_wrong"}.must(401, "POST", "/api/v1/ingest", map[string]any{"a": 1})
	devc.must(400, "POST", "/api/v1/ingest", map[string]any{"bad name": 1})

	// Nothing is shared yet.
	if got := names(acme.must(200, "GET", "/api/v1/devices", nil)); len(got) != 0 {
		t.Fatalf("acme should see nothing, sees %v", got)
	}
	acme.must(404, "GET", "/api/v1/devices/"+th1, nil)

	// Share hangar-7 temperature from 24h ago, for a year.
	from := time.Now().Add(-24 * time.Hour).UTC()
	grant := tech.must(201, "POST", "/api/v1/grants", map[string]any{
		"ownerWorkspace": site, "selector": map[string]any{"kind": "device", "labels": map[string]string{"site": "hangar-7"}},
		"granteeKind": "workspace", "granteeId": acmeWS, "permissions": []string{"read_data"},
		"streams": []string{"temperature"}, "dataFrom": from, "expiresAt": time.Now().AddDate(1, 0, 0), "reshare": true,
	})
	gid := grant["id"].(string)
	acme.must(403, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": site, "resourceId": th1, "granteeKind": "public", "permissions": []string{"view"}})

	list := acme.must(200, "GET", "/api/v1/devices", nil)
	if got := names(list); fmt.Sprint(got) != "[th-1]" || items(list)[0]["access"] != "shared" {
		t.Fatalf("acme should see th-1 shared, got %v", list)
	}
	latest := acme.must(200, "GET", "/api/v1/devices/"+th1+"/latest", nil)["streams"].(map[string]any)
	if _, ok := latest["door_code"]; ok || latest["temperature"] == nil {
		t.Fatalf("latest should show temperature only: %v", latest)
	}
	pts := acme.must(200, "GET", "/api/v1/devices/"+th1+"/streams/temperature?from="+old.Add(-time.Hour).Format(time.RFC3339), nil)
	if pts["clamped"] != true || len(pts["points"].([]any)) != 1 {
		t.Fatalf("history must be clamped to the data window: %v", pts)
	}
	acme.must(403, "GET", "/api/v1/devices/"+th1+"/streams/door_code", nil)
	acme.must(403, "PATCH", "/api/v1/devices/"+th1, map[string]any{"name": "mine"})
	acme.must(403, "DELETE", "/api/v1/devices/"+th1, nil)
	if n := len(tech.must(200, "GET", "/api/v1/devices/"+th1+"/streams/temperature?from="+old.Add(-time.Hour).Format(time.RFC3339), nil)["points"].([]any)); n != 2 {
		t.Fatalf("owner should see full history, got %d points", n)
	}
	if got := items(acme.must(200, "GET", "/api/v1/grants/received", nil)); len(got) != 1 {
		t.Fatalf("acme should have one received grant: %v", got)
	}

	// Acme passes the share on to Beta, but only narrower than it received.
	reshare := map[string]any{
		"parentGrantId": gid, "selector": map[string]any{"kind": "device", "labels": map[string]string{"site": "hangar-7"}},
		"granteeKind": "workspace", "granteeId": betaWS, "permissions": []string{"read_data"},
		"streams": []string{"temperature"}, "dataFrom": from, "expiresAt": time.Now().AddDate(0, 6, 0),
	}
	acme.must(403, "POST", "/api/v1/grants", reshare) // viewers cannot share
	wider := map[string]any{}
	for k, v := range reshare {
		wider[k] = v
	}
	wider["permissions"] = []string{"command"}
	acmeAdmin.must(400, "POST", "/api/v1/grants", wider)
	wider["permissions"], wider["streams"] = []string{"read_data"}, []string{"door_code"}
	acmeAdmin.must(400, "POST", "/api/v1/grants", wider)
	child := acmeAdmin.must(201, "POST", "/api/v1/grants", reshare)
	if child["grantedBy"] != acmeWS || child["ownerWorkspace"] != site {
		t.Fatalf("re-share should keep the owner and record who passed it on: %v", child)
	}
	if got := names(beta.must(200, "GET", "/api/v1/devices", nil)); fmt.Sprint(got) != "[th-1]" {
		t.Fatalf("beta should see th-1 through the re-share: %v", got)
	}
	if got := items(acmeAdmin.must(200, "GET", "/api/v1/workspaces/"+acmeWS+"/grants", nil)); len(got) != 1 {
		t.Fatalf("acme should list the share it passed on: %v", got)
	}

	// A new device with the label joins the share on its own.
	dev("th-3", "hangar-7")
	if got := names(beta.must(200, "GET", "/api/v1/devices", nil)); fmt.Sprint(got) != "[th-1 th-3]" {
		t.Fatalf("new matching device should reach the re-share too: %v", got)
	}
	if got := names(acme.must(200, "GET", "/api/v1/devices", nil)); fmt.Sprint(got) != "[th-1 th-3]" {
		t.Fatalf("new matching device should be shared: %v", got)
	}

	// Smart group computes members live.
	g := tech.must(201, "POST", "/api/v1/workspaces/"+site+"/groups", map[string]any{"name": "hangar", "selector": map[string]any{"labels": map[string]string{"site": "hangar-7"}}})
	if got := names(tech.must(200, "GET", "/api/v1/groups/"+g["id"].(string)+"/devices", nil)); len(got) != 2 {
		t.Fatalf("group should have 2 devices: %v", got)
	}

	// Revoke ends access immediately.
	tech.must(200, "POST", "/api/v1/grants/"+gid+"/revoke", nil)
	if got := names(acme.must(200, "GET", "/api/v1/devices", nil)); len(got) != 0 {
		t.Fatalf("after revoke acme should see nothing: %v", got)
	}
	acme.must(404, "GET", "/api/v1/devices/"+th1+"/latest", nil)
	if got := names(beta.must(200, "GET", "/api/v1/devices", nil)); len(got) != 0 {
		t.Fatalf("revoking the original share must end the re-share too: %v", got)
	}

	// Audit trail has the share, the re-share, the reads and the revoke.
	audit := map[string]int{}
	for _, e := range items(tech.must(200, "GET", "/api/v1/workspaces/"+site+"/audit", nil)) {
		audit[e["action"].(string)]++
	}
	acme.must(403, "GET", "/api/v1/workspaces/"+site+"/audit", nil)
	if audit["grant.create"] != 2 || audit["grant.revoke"] != 1 || audit["data.read"] < 1 {
		t.Fatalf("audit log incomplete: %v", audit)
	}
}
