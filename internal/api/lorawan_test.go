package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/lns"
	"github.com/K0I05/signalsmesh/internal/lorawan"
)

// TestLoRaWAN registers a gateway and a device through the API, then runs
// a simulated gateway and device against the network server: the device
// joins, its Cayenne payload becomes streams, and a downlink command
// reaches it in the window after its next uplink.
func TestLoRaWAN(t *testing.T) {
	sealer := testSealer(t)
	e := newEnvWith(t, "api_lorawan", Options{Sealer: sealer, LoRaWAN: &LoRaWANInfo{Region: "US915", Addr: ":1700"}})
	ws := e.workspace("Farm", "farm")
	id, _ := e.device(ws, "soil-1", nil, "")

	if info := e.root.must(200, "GET", "/api/v1/lorawan", nil); info["enabled"] != true || info["region"] != "US915" {
		t.Fatalf("info: %v", info)
	}

	// Gateway registration (admins only).
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ed@farm.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "ed@farm.example", "role": "editor"})
	ed := e.as("Bearer " + u["token"].(string))
	ed.must(403, "POST", "/api/v1/workspaces/"+ws+"/gateways", map[string]any{"eui": "AA555A0000000001"})
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/gateways", map[string]any{"eui": "nope"})
	e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/gateways", map[string]any{"eui": "aa-55-5a-00-00-00-00-01", "name": "Barn"})
	e.root.must(409, "POST", "/api/v1/workspaces/"+ws+"/gateways", map[string]any{"eui": "AA555A0000000001"})
	if gws := items(e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/gateways", nil)); len(gws) != 1 || gws[0]["eui"] != "AA555A0000000001" {
		t.Fatalf("gateways: %v", gws)
	}

	// Device settings: validation, then OTAA with Cayenne decoding.
	appKey := "2B7E151628AED2A6ABF7158809CF4F3C"
	e.root.must(400, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530"})
	e.root.must(400, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530", "appKey": appKey, "codec": map[string]any{"format": "xml"}})
	// Viewers can't set keys.
	v := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "vi@farm.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "vi@farm.example", "role": "viewer"})
	viewer := e.as("Bearer " + v["token"].(string))
	viewer.must(403, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530", "appKey": appKey})
	put := e.root.must(200, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530",
		"joinEui": "70B3D57ED0000000", "appKey": appKey, "codec": map[string]any{"format": "cayenne"}})
	if put["mode"] != "otaa" || put["joined"] != false || strings.Contains(stringify(put), appKey) {
		t.Fatalf("put: %v", put)
	}
	var sealedKey string
	e.dbQueryRow(`SELECT app_key FROM lorawan_devices`, &sealedKey)
	if !strings.HasPrefix(sealedKey, "v1:") || strings.Contains(sealedKey, appKey) {
		t.Fatalf("app key stored as %q", sealedKey)
	}
	// A second device can't take the same DevEUI.
	other, _ := e.device(ws, "soil-2", nil, "")
	e.root.must(409, "PUT", "/api/v1/devices/"+other+"/lorawan", map[string]any{"devEui": "0004A30B001C0530", "appKey": appKey})

	// Network server with the database backend.
	srv := &lorawan.Server{Region: lorawan.US915, NetID: [3]byte{0, 0, 0}, Dedup: 50 * time.Millisecond,
		Backend: &lns.Backend{DB: e.db, Sealer: sealer, Log: slog.Default()}}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	gwEUI, _ := lorawan.ParseEUI("AA555A0000000001")
	gw, err := lorawan.DialGateway(gwEUI, srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	time.Sleep(100 * time.Millisecond)

	devEUI, _ := lorawan.ParseEUI("0004A30B001C0530")
	joinEUI, _ := lorawan.ParseEUI("70B3D57ED0000000")
	key, _ := lorawan.ParseKey(appKey)
	dev := &lorawan.SimDevice{DevEUI: devEUI, JoinEUI: joinEUI, AppKey: key}
	gw.Send(dev.JoinRequest(), 902.3, "SF10BW125", -80, 6)
	if err := dev.AcceptJoin(next(t, gw).Decode()); err != nil {
		t.Fatal(err)
	}
	got := e.root.must(200, "GET", "/api/v1/devices/"+id+"/lorawan", nil)
	if got["joined"] != true || got["devAddr"] != dev.DevAddr.String() {
		t.Fatalf("after join: %v", got)
	}

	// Uplink: temperature 27.2 on channel 3, humidity 50% on channel 5.
	gw.Send(dev.Uplink(1, []byte{0x03, 0x67, 0x01, 0x10, 0x05, 0x68, 0x64}, false, nil), 902.3, "SF7BW125", -71, 8.5)
	latest := waitLatest(t, e, id, "temperature_3")
	if v := latest["temperature_3"].(map[string]any)["value"]; fmt.Sprint(v) != "27.2" {
		t.Errorf("temperature_3 = %v", v)
	}
	if v := latest["lora.rssi"].(map[string]any)["value"]; fmt.Sprint(v) != "-71" {
		t.Errorf("lora.rssi = %v", v)
	}
	if v := latest["humidity_5"].(map[string]any)["value"]; fmt.Sprint(v) != "50" {
		t.Errorf("humidity_5 = %v", v)
	}

	// Downlink commands: bad params are refused up front; a good one goes
	// out after the next uplink and is marked succeeded.
	e.root.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 0, "data": "01"}})
	e.root.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 5, "data": "zz"}})
	cmd := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 5, "data": "0a0b"}})
	gw.Send(dev.Uplink(1, []byte{0x03, 0x67, 0x01, 0x00}, false, nil), 902.3, "SF7BW125", -71, 8.5)
	r, err := dev.Downlink(next(t, gw).Decode())
	if err != nil || r.FPort != 5 || fmt.Sprintf("%x", r.Payload) != "0a0b" {
		t.Fatalf("downlink: %+v %v", r, err)
	}
	waitFor(t, func() bool {
		cs := items(e.root.must(200, "GET", "/api/v1/devices/"+id+"/commands", nil))
		return cs[0]["id"] == cmd["id"] && cs[0]["status"] == "succeeded"
	})
	got = e.root.must(200, "GET", "/api/v1/devices/"+id+"/lorawan", nil)
	if fmt.Sprint(got["fcntUp"]) != "1" || fmt.Sprint(got["fcntDown"]) != "1" || got["lastGateway"] != "AA555A0000000001" {
		t.Errorf("counters: %v", got)
	}

	// Rejoin drops the session.
	if got := e.root.must(200, "POST", "/api/v1/devices/"+id+"/lorawan/rejoin", nil); got["joined"] != false {
		t.Errorf("rejoin: %v", got)
	}

	// The next join gets a higher JoinNonce (AcceptJoin checks), also after
	// the session was dropped and the settings were saved again.
	e.root.must(200, "PUT", "/api/v1/devices/"+id+"/lorawan", map[string]any{"devEui": "0004A30B001C0530",
		"joinEui": "70B3D57ED0000000", "appKey": appKey, "codec": map[string]any{"format": "cayenne"}})
	gw.Send(dev.JoinRequest(), 902.3, "SF10BW125", -80, 6)
	if err := dev.AcceptJoin(next(t, gw).Decode()); err != nil || dev.JoinNonce != 2 {
		t.Fatalf("second join: JoinNonce %d, %v", dev.JoinNonce, err)
	}

	// An update from before JoinNonces were kept: a device that had joined
	// holds a random one, and the next join is above (nearly) all of them.
	for _, q := range []string{`ALTER TABLE lorawan_devices DROP COLUMN join_nonce`,
		`DELETE FROM schema_migrations WHERE name = '0036_lorawan_join_nonce.sql'`} {
		if _, err := e.dbExec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.db.Pool().Reset() // forget statements prepared for the old table
	dev.JoinNonce = 0xFE1234
	gw.Send(dev.JoinRequest(), 902.3, "SF10BW125", -80, 6)
	if err := dev.AcceptJoin(next(t, gw).Decode()); err != nil || dev.JoinNonce != 0xFF0001 {
		t.Fatalf("join after an update: JoinNonce %#x, %v", dev.JoinNonce, err)
	}

	// ABP device: keys from the form, uplinks accepted at once.
	abpID, _ := e.device(ws, "meter-1", nil, "")
	nwk, app := "000102030405060708090A0B0C0D0E0F", "0F0E0D0C0B0A09080706050403020100"
	e.root.must(400, "PUT", "/api/v1/devices/"+abpID+"/lorawan", map[string]any{"devEui": "0004A30B001C0531", "devAddr": "26011BDA"})
	abp := e.root.must(200, "PUT", "/api/v1/devices/"+abpID+"/lorawan", map[string]any{"devEui": "0004A30B001C0531",
		"devAddr": "26011BDA", "nwkSKey": nwk, "appSKey": app,
		"codec": map[string]any{"format": "fields", "fields": []map[string]any{{"stream": "kwh", "offset": 0, "type": "uint32", "scale": 0.01}}}})
	if abp["mode"] != "abp" || abp["joined"] != true {
		t.Fatalf("abp: %v", abp)
	}
	addr, _ := lorawan.ParseDevAddr("26011BDA")
	nk, _ := lorawan.ParseKey(nwk)
	ak, _ := lorawan.ParseKey(app)
	meter := &lorawan.SimDevice{DevAddr: addr, NwkSKey: nk, AppSKey: ak}
	gw.Send(meter.Uplink(2, []byte{0x00, 0x01, 0xE2, 0x40}, false, nil), 903.1, "SF9BW125", -90, 2)
	if v := waitLatest(t, e, abpID, "kwh")["kwh"].(map[string]any)["value"]; fmt.Sprint(v) != "1234.56" {
		t.Errorf("kwh = %v", v)
	}

	// Class C: a queued downlink goes out right away, through the gateway
	// that heard the device last.
	e.root.must(400, "PUT", "/api/v1/devices/"+abpID+"/lorawan", map[string]any{"devEui": "0004A30B001C0531",
		"devAddr": "26011BDA", "nwkSKey": nwk, "appSKey": app, "class": "B"})
	cc := e.root.must(200, "PUT", "/api/v1/devices/"+abpID+"/lorawan", map[string]any{"devEui": "0004A30B001C0531",
		"devAddr": "26011BDA", "nwkSKey": nwk, "appSKey": app, "class": "c"})
	if cc["class"] != "C" {
		t.Fatalf("class: %v", cc)
	}
	meter.FCntDown = 0
	e.root.must(201, "POST", "/api/v1/devices/"+abpID+"/commands", map[string]any{"name": "downlink", "params": map[string]any{"fPort": 7, "data": "ff"}})
	pk := next(t, gw)
	if !pk.Imme || pk.Freq != lorawan.US915.RX2Freq {
		t.Fatalf("class C TXPK: %+v", pk)
	}
	if r, err := meter.Downlink(pk.Decode()); err != nil || r.FPort != 7 {
		t.Fatalf("class C downlink: %+v %v", r, err)
	}

	// Frames are claimed once across servers sharing the database.
	hash := make([]byte, 32)
	hash[0] = 1
	if won, err := e.db.ClaimFrame(context.Background(), hash); !won || err != nil {
		t.Fatalf("first claim: %v %v", won, err)
	}
	if won, _ := e.db.ClaimFrame(context.Background(), hash); won {
		t.Fatal("second claim won")
	}

	// Removing the gateway stops traffic from it.
	e.root.must(204, "DELETE", "/api/v1/gateways/AA555A0000000001", nil)
	e.root.must(404, "DELETE", "/api/v1/gateways/AA555A0000000001", nil)
}

func next(t *testing.T, g *lorawan.SimGateway) lorawan.TXPK {
	t.Helper()
	select {
	case pk := <-g.TX:
		return pk
	case <-time.After(3 * time.Second):
		t.Fatal("no downlink from the network server")
	}
	return lorawan.TXPK{}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 60; i++ {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func waitLatest(t *testing.T, e *env, id, stream string) map[string]any {
	t.Helper()
	var latest map[string]any
	waitFor(t, func() bool {
		latest = e.root.must(200, "GET", "/api/v1/devices/"+id+"/latest", nil)["streams"].(map[string]any)
		_, ok := latest[stream]
		return ok
	})
	return latest
}
