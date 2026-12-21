package api

import "testing"

func TestAttributes(t *testing.T) {
	e := newEnv(t, "api_attributes")
	ws := e.workspace("Site", "site")
	client := e.workspace("Client", "client")
	id, tok := e.device(ws, "thermostat", nil, "")
	dev := e.as("Device " + tok)
	base := "/api/v1/resources/" + id + "/attributes"

	e.root.must(400, "PUT", base+"/client", map[string]any{"x": 1})
	e.root.must(400, "PUT", base+"/bogus", map[string]any{"x": 1})
	e.root.must(400, "PUT", base+"/server", map[string]any{"bad key!": 1})
	e.root.must(400, "PUT", base+"/server", map[string]any{"gone": nil})
	e.root.must(400, "PUT", base+"/server", []int{1})
	e.root.must(200, "PUT", base+"/server", map[string]any{"location": map[string]any{"lat": 45.1, "lon": -64.3}, "serial": "TX-9"})
	e.root.must(200, "PUT", base+"/shared", map[string]any{"setpoint": 21, "mode": "eco"})

	// The device sees shared attributes (not server ones) and reports its own.
	got := dev.must(200, "GET", "/api/v1/device/attributes", nil)
	shared := got["shared"].(map[string]any)
	if shared["setpoint"] != 21.0 || shared["mode"] != "eco" || len(shared) != 2 {
		t.Fatalf("device view %v", got)
	}
	dev.must(204, "POST", "/api/v1/device/attributes", map[string]any{"firmware": "2.1.0"})
	dev.must(400, "POST", "/api/v1/device/attributes", "nope")

	all := items(e.root.must(200, "GET", base, nil))
	if len(all) != 5 {
		t.Fatalf("all: %v", all)
	}
	if c := items(e.root.must(200, "GET", base+"?scope=client", nil)); len(c) != 1 || c[0]["value"] != "2.1.0" {
		t.Fatalf("client: %v", c)
	}
	e.root.must(204, "DELETE", base+"/shared/mode", nil)
	e.root.must(404, "DELETE", base+"/shared/mode", nil)

	// Sharing: read_data shows attributes, write_attributes changes shared
	// ones, and server attributes need manage.
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "op@client.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+client+"/members", map[string]any{"email": "op@client.example", "role": "editor"})
	op := e.as("Bearer " + u["token"].(string))
	op.must(404, "GET", base, nil)
	g := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": client, "permissions": []string{"view"}})
	op.must(403, "GET", base, nil)
	e.root.must(200, "POST", "/api/v1/grants/"+g["id"].(string)+"/revoke", nil)
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": client, "permissions": []string{"read_data", "write_attributes"}})
	if len(items(op.must(200, "GET", base, nil))) != 4 {
		t.Fatal("grantee cannot read attributes")
	}
	op.must(200, "PUT", base+"/shared", map[string]any{"setpoint": 19})
	op.must(403, "PUT", base+"/server", map[string]any{"serial": "hacked"})
	op.must(403, "DELETE", base+"/server/serial", nil)

	// Viewers of the owner workspace cannot change attributes.
	v := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@site.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "viewer@site.example", "role": "viewer"})
	viewer := e.as("Bearer " + v["token"].(string))
	viewer.must(200, "GET", base, nil)
	viewer.must(403, "PUT", base+"/shared", map[string]any{"setpoint": 30})

	// Assets have server attributes but no shared ones.
	asset := e.root.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Building A"})["id"].(string)
	e.root.must(200, "PUT", "/api/v1/resources/"+asset+"/attributes/server", map[string]any{"floors": 4})
	e.root.must(400, "PUT", "/api/v1/resources/"+asset+"/attributes/shared", map[string]any{"floors": 4})
}
