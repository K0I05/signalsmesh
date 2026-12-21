package lorawan

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// abpSetup starts a server with one ABP device and one gateway.
func abpSetup(t *testing.T, region *Region, class string) (*Server, *memBackend, *SimGateway, *SimDevice, EUI) {
	t.Helper()
	m := newMem()
	gwEUI, _ := ParseEUI("AA555A0000000001")
	m.gateways[gwEUI] = true
	devEUI, _ := ParseEUI("0004A30B001C0540")
	addr, _ := ParseDevAddr("26011BDB")
	nwk, _ := ParseKey("000102030405060708090A0B0C0D0E0F")
	app, _ := ParseKey("0F0E0D0C0B0A09080706050403020100")
	m.sessions[devEUI] = &Session{DevEUI: devEUI, DevAddr: addr, NwkSKey: nwk, AppSKey: app, Active: true,
		FCntUp: -1, Class: class}
	srv := &Server{Region: region, Backend: m, Dedup: 30 * time.Millisecond, ADRHistory: 3,
		ClassCEvery: 50 * time.Millisecond}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	gw, err := DialGateway(gwEUI, srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gw.Close)
	time.Sleep(100 * time.Millisecond)
	return srv, m, gw, &SimDevice{DevAddr: addr, NwkSKey: nwk, AppSKey: app}, devEUI
}

func TestADR(t *testing.T) {
	_, m, gw, dev, devEUI := abpSetup(t, EU868, "")
	dev.ADR = true
	// Two strong uplinks at SF12: not enough history yet.
	for i := 0; i < 2; i++ {
		gw.Send(dev.Uplink(1, []byte{1}, false, nil), 868.1, "SF12BW125", -40, 10)
		waitUp(t, m)
	}
	noTX(t, gw)
	// The third: 10 dB SNR at SF12 leaves 20 dB over the floor and the
	// 10 dB margin: six 3 dB steps, five to DR5 and one to less power.
	gw.Send(dev.Uplink(1, []byte{1}, false, nil), 868.1, "SF12BW125", -40, 10)
	waitUp(t, m)
	r, err := dev.Downlink(waitTX(t, gw).Decode())
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{cidLinkADR, 5<<4 | 1, 0x07, 0x00, 0x01}; !bytes.Equal(r.FOpts, want) {
		t.Fatalf("LinkADRReq = % x, want % x", r.FOpts, want)
	}
	s, _ := m.ByDevEUI(context.Background(), devEUI)
	if s.ADR.Pending == nil || s.ADR.Pending.DR != 5 {
		t.Fatalf("pending: %+v", s.ADR)
	}
	// The device accepts, now at SF7.
	gw.Send(dev.Uplink(1, []byte{2}, false, []byte{cidLinkADR, 0x07}), 868.1, "SF7BW125", -40, 8)
	waitUp(t, m)
	noTX(t, gw)
	s, _ = m.ByDevEUI(context.Background(), devEUI)
	if s.ADR.Pending != nil || s.ADR.DR != 5 || s.ADR.TxPower != 1 {
		t.Fatalf("after LinkADRAns: %+v", s.ADR)
	}

	// ADRACKReq gets an (empty) answer.
	up := dev.Uplink(1, []byte{3}, false, nil)
	up[5] |= 0x40
	gw.Send(resign(dev, up), 868.1, "SF7BW125", -40, 8)
	waitUp(t, m)
	if r, err := dev.Downlink(waitTX(t, gw).Decode()); err != nil || r.FPort != 0 {
		t.Fatalf("ADRACKReq answer: %+v %v", r, err)
	}

	// US915 keeps the device on the sub-band it was heard on.
	if got := US915.chMask(903.9, 3); len(got) != 2 || got[0] != (chBlock{0x0002, 7}) || got[1] != (chBlock{0xFF00, 0}) {
		t.Fatalf("US915 sub-band 2 mask: %+v", got)
	}
	if got := US915.chMask(902.3, 0); got[0] != (chBlock{0x0001, 7}) || got[1] != (chBlock{0x00FF, 0}) {
		t.Fatalf("US915 sub-band 1 mask: %+v", got)
	}
}

func TestClassC(t *testing.T) {
	_, m, gw, dev, _ := abpSetup(t, EU868, "C")
	// No gateway has heard the device yet: nothing to send through.
	m.enqueue(&Queued{ID: "c0", FPort: 5, Payload: []byte{0xAA}})
	noTX(t, gw)
	// After an uplink, the queued downlink goes out at once, in RX2.
	gw.Send(dev.Uplink(1, []byte{1}, false, nil), 868.1, "SF7BW125", -40, 8)
	waitUp(t, m)
	var pk TXPK
	select {
	case pk = <-gw.TX:
	case <-time.After(3 * time.Second):
		t.Fatal("no downlink")
	}
	r, err := dev.Downlink(pk.Decode())
	if err != nil || r.FPort != 5 || !bytes.Equal(r.Payload, []byte{0xAA}) {
		t.Fatalf("downlink: %+v %v", r, err)
	}
	// It went out either in RX1 after the uplink or immediately in RX2.
	if !(pk.Imme && pk.Freq == 869.525 && pk.Datr == "SF12BW125") && pk.Tmst == 0 {
		t.Fatalf("window: %+v", pk)
	}
	if d := <-m.done; d != "c0:ok" {
		t.Fatalf("done: %s", d)
	}
	// With the device idle, a new downlink is sent immediately.
	m.enqueue(&Queued{ID: "c1", FPort: 6, Payload: []byte{1, 2}})
	pk = waitTX(t, gw)
	if !pk.Imme || pk.Freq != 869.525 || pk.Datr != "SF12BW125" {
		t.Fatalf("class C window: %+v", pk)
	}
	if r, err := dev.Downlink(pk.Decode()); err != nil || r.FPort != 6 {
		t.Fatalf("class C downlink: %+v %v", r, err)
	}
	if d := <-m.done; d != "c1:ok" {
		t.Fatalf("done: %s", d)
	}
}

func TestDedupAcrossServers(t *testing.T) {
	m := newMem()
	gwA, _ := ParseEUI("AA555A0000000001")
	gwB, _ := ParseEUI("AA555A0000000002")
	m.gateways[gwA], m.gateways[gwB] = true, true
	devEUI, _ := ParseEUI("0004A30B001C0541")
	addr, _ := ParseDevAddr("26011BDC")
	nwk, _ := ParseKey("000102030405060708090A0B0C0D0E0F")
	app, _ := ParseKey("0F0E0D0C0B0A09080706050403020100")
	m.sessions[devEUI] = &Session{DevEUI: devEUI, DevAddr: addr, NwkSKey: nwk, AppSKey: app, Active: true, FCntUp: -1}
	var gws []*SimGateway
	for _, eui := range []EUI{gwA, gwB} {
		srv := &Server{Region: EU868, Backend: m, Dedup: 30 * time.Millisecond}
		if err := srv.Listen("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		gw, _ := DialGateway(eui, srv.Addr())
		defer gw.Close()
		gws = append(gws, gw)
	}
	dev := &SimDevice{DevAddr: addr, NwkSKey: nwk, AppSKey: app}
	for i := 0; i < 3; i++ {
		up := dev.Uplink(1, []byte{byte(i)}, false, nil)
		gws[0].Send(up, 868.1, "SF7BW125", -40, 8)
		gws[1].Send(up, 868.1, "SF7BW125", -60, 2)
		if u := waitUp(t, m); u.Payload[0] != byte(i) {
			t.Fatalf("uplink %d: %+v", i, u)
		}
		select {
		case u := <-m.uplinks:
			t.Fatalf("delivered by both servers: %+v", u)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// stationFields turns a frame into Basic Station's jreq/updf message.
func stationFields(phy []byte, dr int, freq int) map[string]any {
	up := map[string]any{"rctx": 0, "xtime": 123456789, "gpstime": 0, "rssi": -50, "snr": 9}
	mic := int32(binary.LittleEndian.Uint32(phy[len(phy)-4:]))
	if phy[0]>>5 == JoinRequest {
		var join, dev EUI
		copy(join[:], reversed(phy[1:9]))
		copy(dev[:], reversed(phy[9:17]))
		return map[string]any{"msgtype": "jreq", "MHdr": phy[0], "JoinEui": stationEUI(join), "DevEui": stationEUI(dev),
			"DevNonce": binary.LittleEndian.Uint16(phy[17:19]), "MIC": mic, "DR": dr, "Freq": freq, "upinfo": up}
	}
	n := int(phy[5] & 0x0F)
	body := phy[8+n : len(phy)-4]
	port, payload := -1, []byte{}
	if len(body) > 0 {
		port, payload = int(body[0]), body[1:]
	}
	return map[string]any{"msgtype": "updf", "MHdr": phy[0], "DevAddr": int32(binary.LittleEndian.Uint32(phy[1:5])),
		"FCtrl": phy[5], "FCnt": binary.LittleEndian.Uint16(phy[6:8]), "FOpts": hex.EncodeToString(phy[8 : 8+n]),
		"FPort": port, "FRMPayload": hex.EncodeToString(payload), "MIC": mic, "DR": dr, "Freq": freq, "upinfo": up}
}

func TestBasicStation(t *testing.T) {
	m := newMem()
	gwEUI, _ := ParseEUI("B827EBFFFE6151C0")
	m.gateways[gwEUI] = true
	devEUI, _ := ParseEUI("0004A30B001C0550")
	joinEUI, _ := ParseEUI("70B3D57ED0000000")
	appKey, _ := ParseKey("2B7E151628AED2A6ABF7158809CF4F3C")
	m.sessions[devEUI] = &Session{Ref: "dev-s", DevEUI: devEUI, JoinEUI: joinEUI, AppKey: &appKey, FCntUp: -1}
	srv := &Server{Region: US915, NetID: [3]byte{0, 0, 0x13}, Backend: m, Dedup: 30 * time.Millisecond}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	hs := httptest.NewServer(srv.StationHandler("/lns"))
	defer hs.Close()
	base := "ws" + strings.TrimPrefix(hs.URL, "http") + "/lns"

	// router-info: an unknown gateway is refused, a registered one sent on.
	ri, _, err := websocket.DefaultDialer.Dial(base+"/router-info", nil)
	if err != nil {
		t.Fatal(err)
	}
	ri.WriteJSON(map[string]any{"router": "b827:ebff:fe61:51c0"})
	var info map[string]any
	if err := ri.ReadJSON(&info); err != nil || info["uri"] != base+"/traffic/B827EBFFFE6151C0" {
		t.Fatalf("router-info: %v %v", info, err)
	}
	ri.Close()
	ri, _, _ = websocket.DefaultDialer.Dial(base+"/router-info", nil)
	ri.WriteJSON(map[string]any{"router": "1:2:3:4"})
	info = nil
	ri.ReadJSON(&info)
	if info["error"] == nil {
		t.Fatalf("unknown gateway accepted: %v", info)
	}
	ri.Close()
	if _, _, err := websocket.DefaultDialer.Dial(base+"/traffic/0102030405060708", nil); err == nil {
		t.Fatal("traffic from an unknown gateway accepted")
	}

	ws, _, err := websocket.DefaultDialer.Dial(info0(base), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	read := func() map[string]any {
		t.Helper()
		ws.SetReadDeadline(time.Now().Add(7 * time.Second))
		var v map[string]any
		if err := ws.ReadJSON(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	ws.WriteJSON(map[string]any{"msgtype": "version", "station": "2.0.6", "protocol": 2})
	rc := read()
	drs, _ := json.Marshal(rc["DRs"])
	if rc["msgtype"] != "router_config" || rc["region"] != "US902" || !strings.HasPrefix(string(drs), "[[10,125,0],[9,125,0]") ||
		!strings.Contains(string(drs), "[12,500,1]") {
		t.Fatalf("router_config: %v %s", rc, drs)
	}
	conf := rc["sx1301_conf"].([]any)[0].(map[string]any)
	if conf["radio_0"].(map[string]any)["freq"].(float64) != 904300000 {
		t.Fatalf("sub-band 2 radio: %v", conf["radio_0"])
	}

	ws.WriteJSON(map[string]any{"msgtype": "timesync", "txtime": 42.5})
	if ts := read(); ts["msgtype"] != "timesync" || ts["txtime"] != 42.5 || ts["gpstime"].(float64) < 1e15 {
		t.Fatalf("timesync: %v", ts)
	}

	// Join through the station.
	dev := &SimDevice{DevEUI: devEUI, JoinEUI: joinEUI, AppKey: appKey}
	ws.WriteJSON(stationFields(dev.JoinRequest(), 3, 903900000))
	dn := read()
	if dn["msgtype"] != "dnmsg" || dn["RxDelay"].(float64) != 5 || dn["RX1Freq"].(float64) != 923300000 ||
		dn["RX1DR"].(float64) != 13 || dn["xtime"].(float64) != 123456789 || dn["DevEui"] != stationEUI(devEUI) {
		t.Fatalf("join accept: %v", dn)
	}
	pdu, _ := hex.DecodeString(dn["pdu"].(string))
	if err := dev.AcceptJoin(pdu); err != nil {
		t.Fatal(err)
	}
	ws.WriteJSON(map[string]any{"msgtype": "dntxed", "diid": dn["diid"], "DevEui": dn["DevEui"]})

	// A confirmed uplink with a downlink queued.
	m.enqueue(&Queued{ID: "s1", FPort: 9, Payload: []byte("hi")})
	ws.WriteJSON(stationFields(dev.Uplink(4, []byte{7, 8}, true, nil), 3, 904100000))
	if u := waitUp(t, m); u.FPort != 4 || !bytes.Equal(u.Payload, []byte{7, 8}) || u.Gateway != gwEUI || u.SNR != 9 {
		t.Fatalf("uplink: %+v", u)
	}
	dn = read()
	if dn["RxDelay"].(float64) != 1 || dn["RX2Freq"].(float64) != 923300000 || dn["RX2DR"].(float64) != 8 {
		t.Fatalf("downlink: %v", dn)
	}
	pdu, _ = hex.DecodeString(dn["pdu"].(string))
	r, err := dev.Downlink(pdu)
	if err != nil || !r.ACK || r.FPort != 9 || string(r.Payload) != "hi" {
		t.Fatalf("downlink frame: %+v %v", r, err)
	}
	select {
	case d := <-m.done:
		t.Fatalf("done before dntxed: %s", d)
	case <-time.After(100 * time.Millisecond):
	}
	ws.WriteJSON(map[string]any{"msgtype": "dntxed", "diid": dn["diid"]})
	if d := <-m.done; d != "s1:ok" {
		t.Fatalf("done: %s", d)
	}
}

func info0(base string) string { return base + "/traffic/B827EBFFFE6151C0" }

func TestParseRouter(t *testing.T) {
	want, _ := ParseEUI("B827EBFFFE6151C0")
	for _, raw := range []string{`"b827:ebff:fe61:51c0"`, `"B8-27-EB-FF-FE-61-51-C0"`, `"b827ebfffe6151c0"`,
		`13269834311787434432`} {
		got, err := parseRouter(json.RawMessage(raw))
		if err != nil || got != want {
			t.Errorf("%s: %v %v", raw, got, err)
		}
	}
	if got, err := parseRouter(json.RawMessage(`"::1"`)); err != nil || got.String() != "0000000000000001" {
		t.Errorf("::1 = %v %v", got, err)
	}
	if _, err := parseRouter(json.RawMessage(`"zz"`)); err == nil {
		t.Error("bad id accepted")
	}
}
