package api

import (
	"fmt"
	"testing"
)

// TestStreamLimitCoversAttributes: a share of some streams shows no
// attributes, but for what the device says of itself to who may command it.
func TestStreamLimitCoversAttributes(t *testing.T) {
	e := newEnv(t, "api_stream_limit")
	ws, client := e.workspace("Site", "site"), e.workspace("Client", "client")
	op, _ := e.person("op@client.example", client, "editor")
	id, tok := e.device(ws, "sign", map[string]string{"kind": "sign"}, "")
	base := "/api/v1/resources/" + id + "/attributes"
	e.root.must(200, "PUT", base+"/server", map[string]any{"gate_code": "1234"})
	e.root.must(200, "PUT", base+"/shared", map[string]any{"mode": "eco"})
	e.as("Device "+tok).must(204, "POST", "/api/v1/device/attributes", map[string]any{"sign": map[string]any{"writable": true}})
	e.ingest(tok, map[string]any{"message": "SLOW", "volts": 12})
	e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "write", "params": map[string]any{"stream": "message", "value": "HI"}})

	share := func(perms, streams []string) func() {
		g := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace",
			"granteeId": client, "permissions": perms, "streams": streams})
		return func() { e.root.must(200, "POST", "/api/v1/grants/"+g["id"].(string)+"/revoke", nil) }
	}
	latest := func() map[string]any {
		t.Helper()
		rows := items(op.must(200, "GET", "/api/v1/latest?device="+id+"&stream=message&stream=volts&stream=attr:gate_code&stream=attr:sign", nil))
		if len(rows) != 1 {
			t.Fatalf("latest: %v", rows)
		}
		return rows[0]["streams"].(map[string]any)
	}

	stop := share([]string{"read_data"}, []string{"message"})
	op.must(403, "GET", base, nil)
	if l := latest(); len(l) != 1 || l["message"] == nil {
		t.Fatalf("latest: %v", l)
	}
	op.must(403, "GET", "/api/v1/devices/"+id+"/commands", nil) // what was sent is not part of it
	stop()

	stop = share([]string{"read_data", "write_attributes"}, []string{"message"})
	if got := items(op.must(200, "PUT", base+"/shared", map[string]any{"mode": "off"})); len(got) != 1 || got[0]["key"] != "mode" {
		t.Fatalf("a write must answer with what was written: %v", got)
	}
	stop()

	stop = share([]string{"read_data", "command"}, []string{"message"})
	if got := items(op.must(200, "GET", base, nil)); len(got) != 1 || got[0]["key"] != "sign" {
		t.Fatalf("attributes for commands: %v", got)
	}
	if l := latest(); len(l) != 2 || l["attr:sign"] == nil {
		t.Fatalf("latest: %v", l)
	}
	if got := items(op.must(200, "GET", "/api/v1/devices/"+id+"/commands", nil)); len(got) != 1 {
		t.Fatalf("commands: %v", got)
	}
	stop()

	share([]string{"read_data"}, nil)
	if got := items(op.must(200, "GET", base, nil)); len(got) != 3 {
		t.Fatalf("a share of everything: %v", got)
	}
}

// TestShareReachesParents: what is shared with a workspace is also for the
// members of the one it is inside of, with the role they have there.
func TestShareReachesParents(t *testing.T) {
	e := newEnv(t, "api_share_parents")
	owner := e.workspace("Owner", "owner")
	region := e.workspace("Region", "region")
	depot := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Depot", "slug": "depot", "parentId": region})["id"].(string)
	other := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Other depot", "slug": "other-depot", "parentId": region})["id"].(string)
	editor, _ := e.person("editor@region", region, "editor")
	viewer, _ := e.person("viewer@region", region, "viewer")
	beside, _ := e.person("editor@other", other, "editor")
	id, tok := e.device(owner, "pump", nil, "")
	e.ingest(tok, map[string]any{"flow": 3})
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": owner, "resourceId": id, "granteeKind": "workspace",
		"granteeId": depot, "permissions": []string{"read_data", "command"}})
	for who, c := range map[string]client{"editor": editor, "viewer": viewer} {
		if got := names(c.must(200, "GET", "/api/v1/devices", nil)); fmt.Sprint(got) != "[pump]" {
			t.Fatalf("%s sees %v", who, got)
		}
		c.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil)
	}
	editor.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "stop"})
	viewer.must(403, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "stop"})
	beside.must(404, "GET", "/api/v1/devices/"+id, nil)
}

func TestSharedAssets(t *testing.T) {
	e := newEnv(t, "api_shared_assets")
	ws, client := e.workspace("Site", "site"), e.workspace("Client", "client")
	op, _ := e.person("op@client.example", client, "viewer")
	e.root.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Bridge", "labels": map[string]string{"road": "102"}})
	e.root.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Depot"})
	e.device(ws, "sensor", map[string]string{"road": "102"}, "")
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "granteeKind": "workspace", "granteeId": client,
		"selector": map[string]any{"kind": "asset", "labels": map[string]string{"road": "102"}}, "permissions": []string{"read_data"}})
	got := items(op.must(200, "GET", "/api/v1/assets", nil))
	if len(got) != 1 || got[0]["name"] != "Bridge" || got[0]["access"] != "shared" {
		t.Fatalf("assets: %v", got)
	}
	if d := names(op.must(200, "GET", "/api/v1/devices", nil)); len(d) != 0 {
		t.Fatalf("devices: %v", d)
	}
}

// TestLatestBeyondTheList: a tile finds its device however many there are.
func TestLatestBeyondTheList(t *testing.T) {
	e := newEnv(t, "api_latest_many")
	ws := e.workspace("Big", "big")
	if _, err := e.dbExec(`INSERT INTO resources (kind, owner_workspace, name, labels)
		SELECT 'device', $1::uuid, 'd' || lpad(n::text, 5, '0'), '{"kind":"many"}' FROM generate_series(1, $2::int) n`, ws, maxListed); err != nil {
		t.Fatal(err)
	}
	id, tok := e.device(ws, "zz-last", nil, "")
	e.ingest(tok, map[string]any{"x": 7})
	rows := items(e.root.must(200, "GET", "/api/v1/latest?device="+id+"&stream=x", nil))
	if len(rows) != 1 || rows[0]["streams"].(map[string]any)["x"].(map[string]any)["value"] != 7.0 {
		t.Fatalf("rows: %v", rows)
	}
	out := e.root.must(200, "GET", "/api/v1/latest?label=kind=many&stream=x", nil)
	if len(items(out)) != maxLatest || out["more"] != true {
		t.Fatalf("%d rows, more %v", len(items(out)), out["more"])
	}
}
