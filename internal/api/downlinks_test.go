package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/K0I05/signalsmesh/internal/outbound"
)

type captured struct {
	mu   sync.Mutex
	reqs []capturedReq
	code int
}
type capturedReq struct {
	Path, Auth, GRPCAuth string
	Body                 map[string]any
}

func (c *captured) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	c.mu.Lock()
	c.reqs = append(c.reqs, capturedReq{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), GRPCAuth: r.Header.Get("Grpc-Metadata-Authorization"), Body: m})
	code := c.code
	c.mu.Unlock()
	if code == 0 {
		code = 200
	}
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{}`))
}

func TestIntegrationDownlinks(t *testing.T) {
	e := newEnvWith(t, "api_downlinks", Options{Sealer: testSealer(t)})
	ws := e.workspace("Farm", "farm")
	e.root.must(204, "PUT", "/api/v1/workspaces/"+ws+"/secrets/ttn-key", map[string]any{"value": "NNSXS.KEY"})
	e.root.must(204, "PUT", "/api/v1/workspaces/"+ws+"/secrets/cs-key", map[string]any{"value": "cs-token"})
	ttn, cs := &captured{}, &captured{}
	ttnURL, csURL := newHTTPServer(t, ttn), newHTTPServer(t, cs)

	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "bad", "spec": map[string]any{
		"preset": "ttn", "downlink": map[string]any{"kind": "ttn", "url": ttnURL, "secret": "ttn-key"}}}) // no webhook ID
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "bad", "spec": map[string]any{
		"preset": "ttn", "downlink": map[string]any{"kind": "ttn", "url": "ftp://x", "secret": "ttn-key", "webhook": "w"}}})
	hookTTN := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "TTN", "spec": map[string]any{
		"preset": "ttn", "createDevices": true,
		"downlink": map[string]any{"kind": "ttn", "url": ttnURL + "/", "secret": "ttn-key", "webhook": "sm-hook"}}})["url"].(string)
	hookCS := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/integrations", map[string]any{"name": "ChirpStack", "spec": map[string]any{
		"preset": "chirpstack", "createDevices": true,
		"downlink": map[string]any{"kind": "chirpstack", "url": csURL, "secret": "cs-key"}}})["url"].(string)
	post := func(url, body string) {
		t.Helper()
		res, err := http.Post(url, "application/json", strings.NewReader(body))
		if err != nil || res.StatusCode != 202 {
			t.Fatalf("hook: %v %v", res.StatusCode, err)
		}
		res.Body.Close()
	}
	post(hookTTN, `{"end_device_ids":{"device_id":"valve-7","application_ids":{"application_id":"farm-app"}},
		"uplink_message":{"decoded_payload":{"open":0}}}`)
	post(hookCS+"?event=up", `{"deviceInfo":{"deviceName":"pump-2","devEui":"0004a30b001c0530","applicationId":"app-uuid"},"object":{"on":1}}`)
	ids := map[string]string{}
	for _, d := range items(e.root.must(200, "GET", "/api/v1/devices", nil)) {
		ids[d["name"].(string)] = d["id"].(string)
	}
	valve, pump := ids["valve-7"], ids["pump-2"]
	c1 := e.root.must(201, "POST", "/api/v1/devices/"+valve+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 3, "data": "01ff", "confirmed": true}})
	c2 := e.root.must(201, "POST", "/api/v1/devices/"+pump+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 10, "data": "AQ==", "encoding": "base64"}})

	d := &outbound.Dispatcher{DB: e.db, Secrets: e.vaultForTest()}
	if err := d.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ttn.reqs) != 1 || len(cs.reqs) != 1 {
		t.Fatalf("requests: ttn %d, chirpstack %d", len(ttn.reqs), len(cs.reqs))
	}
	tr := ttn.reqs[0]
	if tr.Path != "/api/v3/as/applications/farm-app/webhooks/sm-hook/devices/valve-7/down/push" || tr.Auth != "Bearer NNSXS.KEY" {
		t.Fatalf("ttn request %+v", tr)
	}
	dl := tr.Body["downlinks"].([]any)[0].(map[string]any)
	if dl["frm_payload"] != "Af8=" || dl["f_port"] != 3.0 || dl["confirmed"] != true {
		t.Fatalf("ttn body %v", tr.Body)
	}
	cr := cs.reqs[0]
	qi, _ := cr.Body["queueItem"].(map[string]any)
	if cr.Path != "/api/devices/0004a30b001c0530/queue" || cr.GRPCAuth != "Bearer cs-token" || qi["data"] != "AQ==" || qi["f_port"] != 10.0 {
		t.Fatalf("chirpstack request %+v", cr)
	}
	for _, c := range []map[string]any{c1, c2} {
		got := e.root.must(200, "GET", "/api/v1/devices/"+c["deviceId"].(string)+"/commands", nil)
		if s := items(got)[0]["status"]; s != "succeeded" {
			t.Fatalf("command status %v", s)
		}
	}

	// A refusal fails the command with the reason, and nothing is sent twice.
	ttn.code = 403
	e.root.must(201, "POST", "/api/v1/devices/"+valve+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 3, "data": "00"}})
	_ = d.RunOnce(context.Background())
	_ = d.RunOnce(context.Background())
	if len(ttn.reqs) != 2 {
		t.Fatalf("ttn requests %d", len(ttn.reqs))
	}
	last := items(e.root.must(200, "GET", "/api/v1/devices/"+valve+"/commands", nil))[0]
	if last["status"] != "failed" || !strings.Contains(last["error"].(string), "403") {
		t.Fatalf("failed command %v", last)
	}
}
