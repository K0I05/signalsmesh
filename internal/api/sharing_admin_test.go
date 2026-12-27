package api

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// person creates a user with a role on a workspace.
func (e *env) person(email, ws, role string) (client, string) {
	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": email})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": email, "role": role})
	return e.as("Bearer " + out["token"].(string)), out["user"].(map[string]any)["id"].(string)
}

func (e *env) ingest(token string, body map[string]any) {
	e.as("Device "+token).must(202, "POST", "/api/v1/ingest", body)
}

func TestPublicLink(t *testing.T) {
	e := newEnv(t, "api_public_link")
	ws := e.workspace("Farm", "farm")
	admin, _ := e.person("admin@farm", ws, "admin")
	viewer, _ := e.person("viewer@farm", ws, "viewer")
	d1, tok1 := e.device(ws, "th-1", map[string]string{"site": "a", "secret": "x"}, "")
	d2, tok2 := e.device(ws, "th-2", map[string]string{"site": "b"}, "")
	old := time.Now().Add(-48 * time.Hour).UTC()
	e.ingest(tok1, map[string]any{"ts": old.Format(time.RFC3339), "values": map[string]any{"temperature": 10, "stale": 1}})
	e.ingest(tok1, map[string]any{"temperature": 21.5, "door_code": "1234"})
	e.ingest(tok2, map[string]any{"temperature": 5})

	share := func(extra map[string]any) map[string]any {
		b := map[string]any{"ownerWorkspace": ws, "granteeKind": "public", "permissions": []string{"read_data"},
			"selector": map[string]any{"labels": map[string]string{"site": "a"}}, "linkToken": "chosen"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	g := admin.must(201, "POST", "/api/v1/grants", share(map[string]any{"streams": []string{"temperature", "stale"}, "dataFrom": time.Now().Add(-time.Hour)}))
	link, _ := g["linkToken"].(string)
	if !strings.HasPrefix(link, "sml_") {
		t.Fatalf("link token: %v", g)
	}
	anon := e.as("")
	page := anon.must(200, "GET", "/api/v1/shared/"+link, nil)
	list := items(page)
	if page["workspace"] != "Farm" || len(list) != 1 || list[0]["name"] != "th-1" || list[0]["labels"] != nil {
		t.Fatalf("page: %v", page)
	}
	if st := list[0]["streams"].(map[string]any); len(st) != 1 || st["temperature"] == nil {
		t.Fatalf("only shared, recent streams may show: %v", st)
	}
	base := "/api/v1/shared/" + link + "/devices/"
	pts := anon.must(200, "GET", base+d1+"/streams/temperature?from="+url.QueryEscape(old.Add(-time.Hour).Format(time.RFC3339)), nil)
	if pts["clamped"] != true || len(pts["points"].([]any)) != 1 {
		t.Fatalf("history must stay inside the window: %v", pts)
	}
	anon.must(403, "GET", base+d1+"/streams/door_code", nil)
	anon.must(404, "GET", base+d2+"/streams/temperature", nil)
	anon.must(404, "GET", "/api/v1/shared/sml_wrong", nil)
	// The link opens nothing else, and only admins see it.
	anon.must(401, "GET", "/api/v1/devices/"+d1, nil)
	e.as("Bearer "+link).must(401, "GET", "/api/v1/devices", nil)
	viewer.must(403, "GET", "/api/v1/workspaces/"+ws+"/grants", nil)
	if log := stringify(admin.must(200, "GET", "/api/v1/workspaces/"+ws+"/audit", nil)); strings.Contains(log, link) {
		t.Fatal("the audit log must not hold the link")
	}

	admin.must(200, "POST", "/api/v1/grants/"+g["id"].(string)+"/revoke", nil)
	anon.must(404, "GET", "/api/v1/shared/"+link, nil)
	anon.must(404, "GET", base+d1+"/streams/temperature", nil)

	// A view-only link names devices without values; dashboards are refused.
	g = admin.must(201, "POST", "/api/v1/grants", share(map[string]any{"permissions": []string{"view"}}))
	list = items(anon.must(200, "GET", "/api/v1/shared/"+g["linkToken"].(string), nil))
	if len(list) != 1 || len(list[0]["streams"].(map[string]any)) != 0 {
		t.Fatalf("view only: %v", list)
	}
	admin.must(400, "POST", "/api/v1/grants", share(map[string]any{"selector": map[string]any{"kind": "dashboard", "labels": map[string]string{"site": "a"}}}))
}

func TestGranteeViewersOnlyRead(t *testing.T) {
	e := newEnv(t, "api_grantee_viewer")
	own, client := e.workspace("Owner", "owner"), e.workspace("Client", "client")
	viewer, uid := e.person("viewer@client", client, "viewer")
	editor, _ := e.person("editor@client", client, "editor")
	d, _ := e.device(own, "pump", nil, "")
	grant := func(kind, id string) {
		e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": own, "resourceId": d, "granteeKind": kind, "granteeId": id,
			"permissions": []string{"read_data", "command", "manage", "write_attributes"}})
	}
	grant("workspace", client)
	cmd := map[string]any{"name": "stop"}
	viewer.must(200, "GET", "/api/v1/devices/"+d+"/latest", nil)
	viewer.must(403, "POST", "/api/v1/devices/"+d+"/commands", cmd)
	viewer.must(403, "PATCH", "/api/v1/devices/"+d, map[string]any{"name": "mine"})
	viewer.must(403, "PUT", "/api/v1/resources/"+d+"/attributes/shared", map[string]any{"a": 1})
	viewer.must(403, "DELETE", "/api/v1/devices/"+d, nil)
	editor.must(201, "POST", "/api/v1/devices/"+d+"/commands", cmd)
	// A share made to the person directly does not depend on a role.
	grant("user", uid)
	viewer.must(201, "POST", "/api/v1/devices/"+d+"/commands", cmd)
}

func TestMembers(t *testing.T) {
	e := newEnv(t, "api_members")
	ws := e.workspace("Acme", "acme")
	owner, ownerID := e.person("owner@acme", ws, "owner")
	admin, adminID := e.person("admin@acme", ws, "admin")
	viewer, viewerID := e.person("viewer@acme", ws, "viewer")
	_, otherID := e.person("other@acme", ws, "viewer")
	path := "/api/v1/workspaces/" + ws + "/members"

	viewer.must(403, "DELETE", path+"/"+otherID, nil)
	admin.must(204, "DELETE", path+"/"+otherID, nil)
	admin.must(404, "DELETE", path+"/"+otherID, nil)
	// Admins cannot remove or demote owners.
	admin.must(403, "DELETE", path+"/"+ownerID, nil)
	admin.must(403, "POST", path, map[string]any{"email": "owner@acme", "role": "viewer"})
	admin.must(403, "POST", "/api/v1/workspaces/"+ws+"/invites", map[string]any{"email": "owner@acme", "role": "viewer"})
	// The install admin who made the workspace owns it too; then one is left.
	for _, m := range items(owner.must(200, "GET", path, nil)) {
		if m["email"] == "admin@test" {
			owner.must(204, "DELETE", path+"/"+m["userId"].(string), nil)
		}
	}
	owner.must(409, "DELETE", path+"/"+ownerID, nil)
	owner.must(409, "POST", path, map[string]any{"email": "owner@acme", "role": "admin"})
	owner.must(200, "POST", path, map[string]any{"email": "admin@acme", "role": "owner"})
	owner.must(204, "DELETE", path+"/"+ownerID, nil)
	owner.must(404, "GET", "/api/v1/workspaces/"+ws, nil)
	_ = adminID
	// Anyone can leave.
	viewer.must(204, "DELETE", path+"/"+viewerID, nil)
	viewer.must(404, "GET", path, nil)
}

func TestInvites(t *testing.T) {
	e := newEnvWith(t, "api_invites", Options{PublicURL: "https://iot.example.com"})
	mail := &fakeMailer{}
	e.eng.Mail = mail
	ws := e.workspace("Acme", "acme")
	admin, _ := e.person("admin@acme", ws, "admin")
	viewer, _ := e.person("viewer@acme", ws, "viewer")
	path := "/api/v1/workspaces/" + ws + "/invites"
	anon := e.as("")

	viewer.must(403, "POST", path, map[string]any{"email": "new@acme", "role": "viewer"})
	admin.must(403, "POST", path, map[string]any{"email": "new@acme", "role": "owner"})
	out := admin.must(201, "POST", path, map[string]any{"email": "New@Acme", "role": "editor"})
	if out["emailed"] != true || out["token"] != nil || len(mail.sent) != 1 || mail.sent[0].To[0] != "new@acme" {
		t.Fatalf("invite: %v %v", out, mail.sent)
	}
	admin.must(429, "POST", path, map[string]any{"email": "new@acme", "role": "viewer"})
	m := regexp.MustCompile(`https://iot\.example\.com/invite/(\S+)`).FindStringSubmatch(mail.sent[0].Text)
	if m == nil {
		t.Fatalf("no link in %q", mail.sent[0].Text)
	}
	accept := "/api/v1/auth/invites/" + m[1]
	if got := anon.must(200, "GET", accept, nil); got["workspace"] != "Acme" || got["email"] != "new@acme" || got["hasAccount"] != false {
		t.Fatalf("show: %v", got)
	}
	anon.must(400, "POST", accept, map[string]any{"password": "short"})
	in := anon.must(200, "POST", accept, map[string]any{"name": "New", "password": "long enough pass"})
	joined := e.as("Bearer " + in["token"].(string))
	if ws := items(joined.must(200, "GET", "/api/v1/workspaces", nil)); len(ws) != 1 || ws[0]["role"] != "editor" {
		t.Fatalf("workspaces: %v", ws)
	}
	anon.must(404, "POST", accept, map[string]any{"password": "long enough pass"})
	anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "new@acme", "password": "long enough pass"})

	// Someone with an account joins at once; a withdrawn invite is dead.
	e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "known@acme"})
	if out := admin.must(200, "POST", path, map[string]any{"email": "known@acme", "role": "viewer"}); out["member"] == nil {
		t.Fatalf("known: %v", out)
	}
	inv := admin.must(201, "POST", path, map[string]any{"email": "gone@acme", "role": "viewer"})["invite"].(map[string]any)
	token := regexp.MustCompile(`/invite/(\S+)`).FindStringSubmatch(mail.sent[1].Text)[1]
	admin.must(204, "DELETE", path+"/"+inv["id"].(string), nil)
	anon.must(404, "GET", "/api/v1/auth/invites/"+token, nil)

	// The account appeared after the invite: joining makes no session and
	// changes no password.
	admin.must(201, "POST", path, map[string]any{"email": "late@acme", "role": "viewer"})
	token = regexp.MustCompile(`/invite/(\S+)`).FindStringSubmatch(mail.sent[2].Text)[1]
	e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "late@acme", "password": "their own password"})
	if out := anon.must(200, "POST", "/api/v1/auth/invites/"+token, map[string]any{"password": "attacker password"}); out["token"] != nil || out["joined"] != true {
		t.Fatalf("late: %v", out)
	}
	anon.must(401, "POST", "/api/v1/auth/login", map[string]any{"email": "late@acme", "password": "attacker password"})
}

// Without email only an install admin may hand out links, since a link lets
// its holder register the address.
func TestInviteWithoutMail(t *testing.T) {
	t.Setenv("SIGNALSMESH_SMTP_URL", "")
	e := newEnv(t, "api_invites_nomail")
	ws := e.workspace("Acme", "acme")
	admin, _ := e.person("admin@acme", ws, "admin")
	path := "/api/v1/workspaces/" + ws + "/invites"
	admin.must(409, "POST", path, map[string]any{"email": "boss@corp", "role": "viewer"})
	out := e.root.must(201, "POST", path, map[string]any{"email": "boss@corp", "role": "viewer"})
	if out["emailed"] != false || out["token"] == nil {
		t.Fatalf("invite: %v", out)
	}
	if got := stringify(admin.must(200, "GET", path, nil)); strings.Contains(got, out["token"].(string)) {
		t.Fatal("listing must not show the link")
	}
}

func TestDeleteWorkspace(t *testing.T) {
	e := newEnv(t, "api_delete_ws")
	ws := e.workspace("Acme", "acme")
	owner, _ := e.person("owner@acme", ws, "owner")
	admin, _ := e.person("admin@acme", ws, "admin")
	child := owner.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Site", "slug": "site", "parentId": ws})["id"].(string)
	typ := owner.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", map[string]any{"name": "th", "spec": map[string]any{}})["id"].(string)
	d, tok := e.device(ws, "th-1", map[string]string{"site": "a"}, typ)
	e.ingest(tok, map[string]any{"temperature": 1})
	keep := e.workspace("Keep", "keep")
	k, ktok := e.device(keep, "k-1", nil, "")
	e.ingest(ktok, map[string]any{"temperature": 1})

	admin.must(403, "DELETE", "/api/v1/workspaces/"+ws+"?confirm=acme", nil)
	owner.must(404, "DELETE", "/api/v1/workspaces/"+keep+"?confirm=keep", nil)
	owner.must(400, "DELETE", "/api/v1/workspaces/"+ws, nil)
	owner.must(409, "DELETE", "/api/v1/workspaces/"+ws+"?confirm=acme", nil)
	owner.must(204, "DELETE", "/api/v1/workspaces/"+child+"?confirm=site", nil)
	owner.must(204, "DELETE", "/api/v1/workspaces/"+ws+"?confirm=acme", nil)
	e.root.must(404, "GET", "/api/v1/workspaces/"+ws, nil)
	e.root.must(404, "GET", "/api/v1/devices/"+d, nil)
	e.as("Device "+tok).must(401, "POST", "/api/v1/ingest", map[string]any{"temperature": 1})
	var gone, kept int
	if err := e.dbQueryRow(`SELECT count(*) FILTER (WHERE resource_id = '`+d+`'), count(*) FILTER (WHERE resource_id = '`+k+`') FROM stream_points`, &gone, &kept); err != nil || gone != 0 || kept != 1 {
		t.Fatalf("points left: deleted %d kept %d %v", gone, kept, err)
	}
}

func TestMoveDevice(t *testing.T) {
	e := newEnv(t, "api_move_device")
	a, b, client := e.workspace("A", "a"), e.workspace("B", "b"), e.workspace("Client", "client")
	both, _ := e.person("both@x", a, "admin")
	e.root.must(200, "POST", "/api/v1/workspaces/"+b+"/members", map[string]any{"email": "both@x", "role": "admin"})
	onlyA, _ := e.person("a@x", a, "owner")
	inB, _ := e.person("b@x", b, "viewer")
	guest, _ := e.person("guest@x", client, "viewer")
	typ := both.must(201, "POST", "/api/v1/workspaces/"+a+"/device-types", map[string]any{"name": "th", "spec": map[string]any{}})["id"].(string)
	d, tok := e.device(a, "th-1", map[string]string{"site": "x"}, typ)
	e.ingest(tok, map[string]any{"temperature": 1})
	for _, target := range []map[string]any{{"resourceId": d}, {"selector": map[string]any{"kind": "device", "labels": map[string]string{"site": "x"}}}} {
		target["ownerWorkspace"], target["granteeKind"], target["granteeId"], target["permissions"] = a, "workspace", client, []string{"read_data"}
		both.must(201, "POST", "/api/v1/grants", target)
	}
	guest.must(200, "GET", "/api/v1/devices/"+d, nil)

	move := "/api/v1/devices/" + d + "/move"
	onlyA.must(403, "POST", move, map[string]any{"workspaceId": b})
	inB.must(404, "POST", move, map[string]any{"workspaceId": b})
	both.must(400, "POST", move, map[string]any{"workspaceId": a})
	clash, _ := e.device(b, "th-1", nil, "")
	both.must(409, "POST", move, map[string]any{"workspaceId": b})
	e.root.must(204, "DELETE", "/api/v1/devices/"+clash, nil)
	e.root.must(200, "PUT", "/api/v1/workspaces/"+b+"/quota", map[string]any{"maxDevices": 0})
	both.must(403, "POST", move, map[string]any{"workspaceId": b})
	e.root.must(200, "PUT", "/api/v1/workspaces/"+b+"/quota", map[string]any{})

	out := both.must(200, "POST", move, map[string]any{"workspaceId": b})
	if out["typeCleared"] != true || out["device"].(map[string]any)["ownerWorkspace"] != b {
		t.Fatalf("move: %v", out)
	}
	onlyA.must(404, "GET", "/api/v1/devices/"+d, nil)
	guest.must(404, "GET", "/api/v1/devices/"+d, nil)
	if st := inB.must(200, "GET", "/api/v1/devices/"+d+"/latest", nil)["streams"].(map[string]any); st["temperature"] == nil {
		t.Fatalf("history should move along: %v", st)
	}
	e.ingest(tok, map[string]any{"temperature": 2}) // the token still works
	out = both.must(200, "POST", move, map[string]any{"workspaceId": a, "newToken": true})
	e.as("Device "+tok).must(401, "POST", "/api/v1/ingest", map[string]any{"temperature": 3})
	e.ingest(out["token"].(string), map[string]any{"temperature": 3})
}

// A share with one person can name them by email, and says whether they may
// send commands.
func TestShareByEmail(t *testing.T) {
	e := newEnv(t, "api_share_email")
	a, b := e.workspace("A", "a"), e.workspace("B", "b")
	d, _ := e.device(a, "pump", map[string]string{"site": "x"}, "")
	admin, _ := e.person("admin@x", a, "admin")
	friend, uid := e.person("friend@x", b, "viewer")
	share := func(email, perm string) map[string]any {
		return map[string]any{"ownerWorkspace": a, "resourceId": d, "granteeKind": "user", "granteeEmail": email, "permissions": []string{"view", perm}}
	}
	admin.must(400, "POST", "/api/v1/grants", share("nobody@x", "read_data"))
	g := admin.must(201, "POST", "/api/v1/grants", share(" Friend@x ", "read_data"))
	if g["granteeId"] != uid {
		t.Fatalf("%v", g)
	}
	if got := items(admin.must(200, "GET", "/api/v1/workspaces/"+a+"/grants", nil)); len(got) != 1 || got[0]["granteeEmail"] != "friend@x" {
		t.Errorf("%v", got)
	}
	may := func(c client) any { return c.must(200, "GET", "/api/v1/devices/"+d, nil)["canCommand"] }
	if may(friend) != false || may(admin) != true {
		t.Errorf("%v %v", may(friend), may(admin))
	}
	admin.must(201, "POST", "/api/v1/grants", share("friend@x", "command"))
	if may(friend) != true {
		t.Error("the share includes commands")
	}
}
