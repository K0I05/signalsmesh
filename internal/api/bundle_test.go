package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// raw sends a text body and returns the status and text answer.
func (c client) raw(method, path, body string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	req.Header.Set("Authorization", c.auth)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestBundleExportApply(t *testing.T) {
	e := newEnv(t, "api_bundle")
	src := e.workspace("Site A", "site-a")
	dst := e.workspace("Site B", "site-b")
	empty := e.workspace("Site C", "site-c")
	devA, _ := e.device(src, "boiler", map[string]string{"kind": "boiler"}, "")
	e.device(dst, "boiler", map[string]string{"kind": "boiler"}, "")

	e.root.must(201, "POST", "/api/v1/workspaces/"+src+"/device-types", map[string]any{
		"name": "Boiler", "spec": map[string]any{"streams": []any{map[string]any{"name": "temp", "type": "number", "unit": "°C"}}},
	})
	e.root.must(201, "POST", "/api/v1/workspaces/"+src+"/flows", map[string]any{"name": "temp hourly", "spec": map[string]any{
		"source": map[string]any{"deviceId": devA, "stream": "temp"}, "aggregate": map[string]any{"fn": "avg", "window": "1h"},
		"output": map[string]any{"stream": "temp_1h"},
	}})
	e.root.must(201, "POST", "/api/v1/workspaces/"+src+"/alarm-rules", map[string]any{"name": "hot", "spec": map[string]any{
		"source": map[string]any{"labels": map[string]string{"kind": "boiler"}, "stream": "temp"}, "condition": map[string]any{"op": "gt", "value": 90},
	}})
	e.root.must(201, "POST", "/api/v1/dashboards", map[string]any{"workspaceId": src, "name": "Boiler room", "spec": map[string]any{
		"widgets": []any{map[string]any{"id": "t", "type": "value", "x": 0, "y": 0, "w": 3, "h": 2, "source": map[string]any{"deviceId": devA}, "streams": []string{"temp"}}},
	}})

	code, yml := e.root.raw("GET", "/api/v1/workspaces/"+src+"/export", "")
	if code != 200 || !strings.Contains(yml, "apiVersion: signalsmesh/v1") || !strings.Contains(yml, "deviceId: '@boiler'") || strings.Contains(yml, devA) {
		t.Fatalf("export %d:\n%s", code, yml)
	}

	// Dry run on another site plans creations and writes nothing.
	code, out := e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply?dryRun=true", yml)
	if code != 200 || strings.Count(out, `"create"`) != 4 {
		t.Fatalf("dry run %d: %s", code, out)
	}
	if items := e.root.must(200, "GET", "/api/v1/workspaces/"+dst+"/flows", nil)["items"].([]any); len(items) != 0 {
		t.Fatal("dry run wrote flows")
	}
	if code, out = e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", yml); code != 200 {
		t.Fatalf("apply %d: %s", code, out)
	}
	if code, out = e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", yml); strings.Count(out, `"unchanged"`) != 4 {
		t.Fatalf("second apply should change nothing: %s", out)
	}
	changed := strings.Replace(yml, "value: 90", "value: 95", 1)
	if code, out = e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", changed); strings.Count(out, `"update"`) != 1 {
		t.Fatalf("edit should update one item: %s", out)
	}
	// The applied flow reads site B's own boiler.
	f := e.root.must(200, "GET", "/api/v1/workspaces/"+dst+"/flows", nil)["items"].([]any)[0].(map[string]any)
	if id := f["spec"].(map[string]any)["source"].(map[string]any)["deviceId"]; id == devA || id == "" {
		t.Fatalf("flow points at %v", id)
	}

	// A site without a boiler gets a clear error and no changes.
	code, out = e.root.raw("POST", "/api/v1/workspaces/"+empty+"/apply", yml)
	if code != 400 || !strings.Contains(out, `no device or asset named \"boiler\"`) {
		t.Fatalf("missing device: %d %s", code, out)
	}
	if items := e.root.must(200, "GET", "/api/v1/workspaces/"+empty+"/device-types", nil)["items"].([]any); len(items) != 0 {
		t.Fatal("failed apply wrote device types")
	}
	if code, _ = e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", "apiVersion: v0\n"); code != 400 {
		t.Fatal("wrong apiVersion accepted")
	}
	if code, _ = e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", "apiVersion: signalsmesh/v1\nwidgets: []\n"); code != 400 {
		t.Fatal("unknown field accepted")
	}
}

// Templates and systems move between workspaces with the rest, and equipment
// picked by hand by its name.
func TestBundleSystems(t *testing.T) {
	e := newEnv(t, "api_bundle_systems")
	src := e.workspace("Site A", "site-a")
	dst := e.workspace("Site B", "site-b")
	fanA, _ := e.device(src, "fan", map[string]string{"kind": "fan"}, "")
	fanB, _ := e.device(dst, "fan", map[string]string{"kind": "fan"}, "")
	design := map[string]any{"type": "Tunnel", "parts": []any{map[string]any{"key": "fans", "name": "Fans", "labels": map[string]string{"kind": "fan"}}}}
	tpl := e.root.must(201, "POST", "/api/v1/workspaces/"+src+"/system-templates", map[string]any{"name": "Tunnel", "design": design})["id"]
	e.root.must(201, "POST", "/api/v1/systems", map[string]any{"workspaceId": src, "name": "North tunnel", "templateId": tpl,
		"spec": map[string]any{"members": map[string]any{"fans": []any{fanA}}}})

	code, yml := e.root.raw("GET", "/api/v1/workspaces/"+src+"/export", "")
	if code != 200 || !strings.Contains(yml, "'@fan'") || strings.Contains(yml, fanA) {
		t.Fatalf("export %d:\n%s", code, yml)
	}
	if code, out := e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", yml); code != 200 || strings.Count(out, `"create"`) != 2 {
		t.Fatalf("apply %d: %s", code, out)
	}
	if code, out := e.root.raw("POST", "/api/v1/workspaces/"+dst+"/apply", yml); code != 200 || strings.Count(out, `"unchanged"`) != 2 {
		t.Fatalf("second apply should change nothing: %d %s", code, out)
	}
	y := e.root.must(200, "GET", "/api/v1/systems?workspace="+dst, nil)["items"].([]any)[0].(map[string]any)
	d := e.root.must(200, "GET", "/api/v1/systems/"+y["id"].(string), nil)
	b, _ := json.Marshal(d)
	if d["templateId"] == tpl || !strings.Contains(string(b), fanB) || strings.Contains(string(b), fanA) {
		t.Fatalf("the copy has the wrong equipment or template: %s", b)
	}
}
