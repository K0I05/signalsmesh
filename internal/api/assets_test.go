package api

import (
	"strings"
	"testing"
)

func TestAssetsOnMaps(t *testing.T) {
	e := newEnv(t, "api_assets_map")
	ws, other := e.workspace("Roads", "roads"), e.workspace("Other", "other")
	viewer, _ := e.person("viewer@roads", ws, "viewer")
	stranger, _ := e.person("someone@other", other, "admin")
	_, tok := e.device(ws, "station", map[string]string{"kind": "road-weather", "corridor": "102"}, "")
	e.ingest(tok, map[string]any{"hazard_level": 1})
	asset := func(owner, name string, labels map[string]string) string {
		return e.root.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": owner, "name": name, "labels": labels})["id"].(string)
	}
	path := []any{[]any{44.8, -63.6}, []any{44.9, -63.7}}
	road := asset(ws, "East", map[string]string{"kind": "road-segment", "corridor": "102", "owner": "private"})
	asset(ws, "Depot", map[string]string{"kind": "depot"})
	asset(other, "Foreign", map[string]string{"corridor": "102"})
	e.root.must(200, "PUT", "/api/v1/resources/"+road+"/attributes/server", map[string]any{"path": path, "budget": 7})

	names := func(rows []map[string]any) string {
		var out []string
		for _, r := range rows {
			if d, ok := r["device"].(map[string]any); ok {
				r = d
			}
			out = append(out, r["name"].(string))
		}
		return strings.Join(out, ",")
	}
	if got := names(items(viewer.must(200, "GET", "/api/v1/assets", nil))); got != "Depot,East" {
		t.Error("own assets:", got)
	}
	if got := names(items(viewer.must(200, "GET", "/api/v1/assets?label=corridor=102", nil))); got != "East" {
		t.Error("by label:", got)
	}
	if got := names(items(stranger.must(200, "GET", "/api/v1/assets", nil))); got != "Foreign" {
		t.Error("another workspace sees", got)
	}
	q := "/api/v1/latest?label=corridor=102&stream=hazard_level&stream=attr:path"
	if got := names(items(viewer.must(200, "GET", q, nil))); got != "station" {
		t.Error("assets must be asked for:", got)
	}
	rows := items(viewer.must(200, "GET", q+"&assets=true", nil))
	if names(rows) != "East,station" || stringify(rows[0]["streams"].(map[string]any)["attr:path"].(map[string]any)["value"]) != stringify(path) {
		t.Errorf("%v", rows)
	}

	// A public map shows the assets only when its tile does, and of those
	// nothing but where they are and what the tile reads.
	board := func(name string, options map[string]any) string {
		d := e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": name, "spec": map[string]any{
			"variables": []any{map[string]any{"name": "corridor", "labels": map[string]string{"kind": "road-weather"}, "by": "corridor"}},
			"widgets": []any{map[string]any{"id": "m", "type": "map", "x": 0, "y": 0, "w": 6, "h": 4, "streams": []string{"hazard_level"},
				"source": map[string]any{"labels": map[string]string{"corridor": "$corridor"}}, "options": options}}}})["id"].(string)
		g := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": d, "granteeKind": "public", "permissions": []string{"read_data"}})
		return "/api/v1/shared/" + g["linkToken"].(string)
	}
	anon := e.as("")
	plain, both := board("Plain", nil), board("Both", map[string]any{"assets": true, "staleAfter": "15m"})
	lq := "/latest?label=corridor=102&stream=hazard_level&stream=attr:path&stream=attr:budget&assets=true"
	if got := names(items(anon.must(200, "GET", plain+lq, nil))); got != "station" {
		t.Error("a map without assets tells of", got)
	}
	rows = items(anon.must(200, "GET", both+lq, nil))
	if names(rows) != "East,station" || len(rows[0]["streams"].(map[string]any)) != 1 {
		t.Errorf("%v", rows)
	}
	// So does a table.
	d := e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "Table", "spec": map[string]any{"widgets": []any{map[string]any{"id": "t", "type": "table",
		"x": 0, "y": 0, "w": 6, "h": 4, "streams": []string{"hazard_level"}, "source": map[string]any{"labels": map[string]string{"corridor": "102"}}, "options": map[string]any{"assets": true}}}}})["id"].(string)
	g := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": d, "granteeKind": "public", "permissions": []string{"read_data"}})
	if got := names(items(anon.must(200, "GET", "/api/v1/shared/"+g["linkToken"].(string)+lq, nil))); got != "East,station" {
		t.Error("a table with assets tells of", got)
	}
	page := stringify(anon.must(200, "GET", both, nil))
	if !strings.Contains(page, "East") || strings.Contains(page, "private") || strings.Contains(page, "Depot") || strings.Contains(page, "Foreign") {
		t.Error(page)
	}
	e.root.must(400, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": ws, "name": "Bad", "spec": map[string]any{
		"widgets": []any{map[string]any{"id": "m", "type": "map", "x": 0, "y": 0, "w": 6, "h": 4, "source": map[string]any{"labels": map[string]string{"a": "b"}},
			"options": map[string]any{"staleAfter": "soon"}}}}})

	viewer.must(403, "DELETE", "/api/v1/devices/"+road, nil)
	e.root.must(200, "PATCH", "/api/v1/devices/"+road, map[string]any{"name": "East 2"})
	e.root.must(204, "DELETE", "/api/v1/devices/"+road, nil)
}
