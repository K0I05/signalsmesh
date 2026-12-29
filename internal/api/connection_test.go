package api

import (
	"context"
	"net"
	"testing"

	"github.com/K0I05/signalsmesh/internal/store"
)

// TestDeviceConnection checks what is said of how each kind of device sends,
// and who is told.
func TestDeviceConnection(t *testing.T) {
	e := newEnvWith(t, "api_connection", Options{Sealer: testSealer(t), LoRaWAN: &LoRaWANInfo{Region: "US915", Addr: ":1700"},
		MQTT: &MQTTInfo{Addr: ":1883"}})
	ws, other := e.workspace("Farm", "farm"), e.workspace("Harbour", "harbour")
	id, token := e.device(ws, "board", nil, "")
	path := "/api/v1/devices/" + id + "/connection"
	get := func(want string) map[string]any {
		t.Helper()
		got := e.root.must(200, "GET", path, nil)
		if got["how"] != want {
			t.Fatalf("how = %v, want %s", got["how"], want)
		}
		return got
	}

	got := get("itself")
	if got["via"] != nil || got["tokenAt"] == nil || got["mqtt"].(map[string]any)["addr"] != ":1883" {
		t.Fatalf("before anything came: %v", got)
	}
	e.as("Device "+token).must(202, "POST", "/api/v1/ingest", map[string]any{"values": map[string]any{"temperature": 20}})
	if got = get("itself"); got["via"] != "http" || got["viaAt"] == nil {
		t.Fatalf("after a reading over HTTP: %v", got)
	}
	e.db.CameBy(context.Background(), id, store.ViaMQTT)
	if got = get("itself"); got["via"] != "mqtt" {
		t.Fatalf("after a reading over MQTT: %v", got)
	}

	// Which edge nodes could read it: only those the caller is an admin of.
	made := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/edge-nodes", map[string]any{"name": "Barn"})
	e.root.must(201, "POST", "/api/v1/workspaces/"+other+"/edge-nodes", map[string]any{"name": "Quay"})
	node := made["node"].(map[string]any)["id"].(string)
	if l := items(e.root.must(200, "GET", "/api/v1/devices/"+id+"/edge-nodes", nil)); len(l) != 1 || l[0]["id"] != node {
		t.Fatalf("edge nodes: %v", l)
	}
	viewer, stranger := e.member(ws, "viewer"), e.member(other, "admin")
	viewer.must(200, "GET", path, nil)
	viewer.must(403, "GET", "/api/v1/devices/"+id+"/edge-nodes", nil)
	stranger.must(404, "GET", path, nil)

	e.root.must(200, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530", "appKey": "2B7E151628AED2A6ABF7158809CF4F3C"})
	if got = get("lorawan"); got["lorawan"].(map[string]any)["region"] != "US915" {
		t.Fatalf("LoRaWAN: %v", got)
	}
	e.root.must(204, "DELETE", "/api/v1/devices/"+id+"/lorawan", nil)

	x := e.root.must(201, "POST", "/api/v1/edge-nodes/"+node+"/devices", map[string]any{"section": "cameras", "deviceId": id,
		"spec": map[string]any{"url": "http://10.0.0.9/a.jpg"}})
	_ = x
	get("edge")
	path = "/api/v1/devices/" + node + "/connection"
	get("node")
}

func TestNetworkAddress(t *testing.T) {
	for _, server := range []string{"https://iot.example.com", "http://192.168.2.5:8090", "http://localhost.example.com"} {
		if a := networkAddress(server); a != "" {
			t.Errorf("%s: %s, though devices can use the address itself", server, a)
		}
	}
	if a := networkAddress("http://localhost:8090"); a != "" && net.ParseIP(a).IsLoopback() {
		t.Errorf("a device can't use %s", a)
	}
}
