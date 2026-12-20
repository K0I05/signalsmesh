package api

import "testing"

func TestDeviceTypes(t *testing.T) {
	e := newEnv(t, "api_types")
	installer := e.workspace("Installer", "installer")
	site := e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Site", "slug": "site", "parentId": installer})["id"].(string)
	other := e.workspace("Other", "other")

	spec := map[string]any{"strict": true, "streams": []map[string]any{
		{"name": "temperature", "type": "number", "unit": "°C"},
		{"name": "mode", "type": "string"},
	}, "commands": []map[string]any{{"name": "reboot"}}}
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+installer+"/device-types", map[string]any{"name": "TH-200", "spec": spec})
	typeID := typ["id"].(string)
	e.root.must(400, "POST", "/api/v1/workspaces/"+installer+"/device-types", map[string]any{"name": "bad", "spec": map[string]any{"streams": []map[string]any{{"name": "x", "type": "float"}}}})

	// A parent's type serves child workspaces, but not unrelated ones.
	dev, token := e.device(site, "th-1", nil, typeID)
	e.root.must(400, "POST", "/api/v1/devices", map[string]any{"workspaceId": other, "name": "x", "deviceTypeId": typeID})

	got := e.root.must(200, "GET", "/api/v1/devices/"+dev, nil)
	if got["deviceType"].(map[string]any)["name"] != "TH-200" {
		t.Fatalf("device should include its type: %v", got)
	}

	// Strict types reject undeclared streams and wrong value types.
	d := e.as("Device " + token)
	d.must(202, "POST", "/api/v1/ingest", map[string]any{"temperature": 20.0, "mode": "eco"})
	d.must(400, "POST", "/api/v1/ingest", map[string]any{"humidity": 40.0})
	d.must(400, "POST", "/api/v1/ingest", map[string]any{"temperature": "warm"})

	// Changing the type changes every device of the type at once.
	spec["streams"] = append(spec["streams"].([]map[string]any), map[string]any{"name": "humidity", "type": "number", "unit": "%"})
	e.root.must(200, "PUT", "/api/v1/device-types/"+typeID, map[string]any{"name": "TH-200", "spec": spec})
	d.must(202, "POST", "/api/v1/ingest", map[string]any{"humidity": 40.0})

	// A type in use cannot be deleted; unassign first.
	e.root.must(409, "DELETE", "/api/v1/device-types/"+typeID, nil)
	e.root.must(200, "PATCH", "/api/v1/devices/"+dev, map[string]any{"deviceTypeId": ""})
	e.root.must(204, "DELETE", "/api/v1/device-types/"+typeID, nil)
}
