package lorawan

import (
	"bytes"
	"context"
	"encoding/hex"
	"sync"
	"testing"
	"time"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestCMAC(t *testing.T) { // RFC 4493 section 4
	key, _ := ParseKey("2b7e151628aed2a6abf7158809cf4f3c")
	for msg, want := range map[string]string{
		"":                                 "bb1d6929e95937287fa37d129b756746",
		"6bc1bee22e409f96e93d7e117393172a": "070a16b46b4d4144f79bdd9dd04a287c",
		"6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411": "dfa66747de9ae63030ca32611497c827",
	} {
		got := cmac(key, unhex(msg))
		if hex.EncodeToString(got[:]) != want {
			t.Errorf("cmac(%s) = %x, want %s", msg, got, want)
		}
	}
}

func TestKnownUplink(t *testing.T) {
	// A published example frame: DevAddr 49BE7DF1, FCnt 2, port 1, "test".
	phy := unhex("40F17DBE4900020001954378762B11FF0D")
	nwk, _ := ParseKey("44024241ed4ce9a68c6a8bc055233fd3")
	app, _ := ParseKey("ec925802ae430ca77fd3dd73cb2cc588")
	d, err := ParseData(phy)
	if err != nil {
		t.Fatal(err)
	}
	if d.DevAddr.String() != "49BE7DF1" || d.FCnt16 != 2 || *d.FPort != 1 {
		t.Fatalf("header: %+v", d)
	}
	if !d.Check(nwk, 2) {
		t.Fatal("MIC did not verify")
	}
	if got := d.Decrypt(nwk, app, 2); string(got) != "test" {
		t.Fatalf("payload %q", got)
	}
}

func TestFullFCnt(t *testing.T) {
	cases := []struct {
		wire uint16
		last int64
		want uint32
	}{{0, -1, 0}, {5, 4, 5}, {2, 0xFFFE, 0x10002}, {0x10, 0x1000F, 0x10010}}
	for _, c := range cases {
		if got := FullFCnt(c.wire, c.last); got != c.want {
			t.Errorf("FullFCnt(%d, %d) = %d, want %d", c.wire, c.last, got, c.want)
		}
	}
}

func TestRegions(t *testing.T) {
	if f, dr := US915.RX1(902.3, 0); f != 923.3 || dr != 10 {
		t.Errorf("US915 ch0 DR0: %v %v", f, dr)
	}
	if f, dr := US915.RX1(903.9, 3); f != 923.3 || dr != 13 { // channel 8 answers on downlink channel 0
		t.Errorf("US915 ch8 DR3: %v %v", f, dr)
	}
	if f, dr := US915.RX1(904.6, 4); f != 923.9 || dr != 13 { // channel 65
		t.Errorf("US915 ch65 DR4: %v %v", f, dr)
	}
	if f, dr := EU868.RX1(868.3, 5); f != 868.3 || dr != 5 {
		t.Errorf("EU868: %v %v", f, dr)
	}
	if dr, ok := EU868.UplinkDR("sf9bw125"); !ok || dr != 3 {
		t.Error("EU868 SF9BW125 should be DR3")
	}
}

// memBackend keeps everything in memory.
type memBackend struct {
	mu       sync.Mutex
	sessions map[EUI]*Session
	gateways map[EUI]bool
	uplinks  chan *Uplink
	queue    []*Queued
	done     chan string // "id:ok" or "id:error"
	claimed  map[[32]byte]bool
}

func (m *memBackend) Claim(_ context.Context, h [32]byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimed[h] {
		return false, nil
	}
	m.claimed[h] = true
	return true, nil
}

func (m *memBackend) ClassCPending(context.Context) ([]EUI, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queue) == 0 {
		return nil, nil
	}
	var out []EUI
	for e, s := range m.sessions {
		if s.Class == "C" {
			out = append(out, e)
		}
	}
	return out, nil
}

func newMem() *memBackend {
	return &memBackend{sessions: map[EUI]*Session{}, gateways: map[EUI]bool{}, uplinks: make(chan *Uplink, 16),
		done: make(chan string, 16), claimed: map[[32]byte]bool{}}
}

func copySession(s *Session) *Session {
	c := *s
	c.DevNonces = append([]uint16(nil), s.DevNonces...)
	c.ADR.SNR = append([]float64(nil), s.ADR.SNR...)
	if s.ADR.Pending != nil {
		p := *s.ADR.Pending
		c.ADR.Pending = &p
	}
	return &c
}

func (m *memBackend) ByDevEUI(_ context.Context, eui EUI) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[eui]; ok {
		return copySession(s), nil
	}
	return nil, nil
}

func (m *memBackend) ByDevAddr(_ context.Context, addr DevAddr) ([]*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Session
	for _, s := range m.sessions {
		if s.DevAddr == addr {
			out = append(out, copySession(s))
		}
	}
	return out, nil
}

func (m *memBackend) Save(_ context.Context, s *Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[s.DevEUI] = copySession(s)
	return nil
}

func (m *memBackend) GatewayKnown(_ context.Context, eui EUI) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gateways[eui], nil
}
func (m *memBackend) GatewaySeen(context.Context, EUI, string)        {}
func (m *memBackend) Joined(context.Context, *Session)                {}
func (m *memBackend) Uplink(_ context.Context, _ *Session, u *Uplink) { m.uplinks <- u }

func (m *memBackend) NextDownlink(context.Context, *Session) (*Queued, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queue) == 0 {
		return nil, nil
	}
	q := m.queue[0]
	m.queue = m.queue[1:]
	return q, nil
}

func (m *memBackend) DownlinkDone(_ context.Context, _ *Session, id string, err error) {
	if err != nil {
		m.done <- id + ":" + err.Error()
		return
	}
	m.done <- id + ":ok"
}

func (m *memBackend) enqueue(q *Queued) {
	m.mu.Lock()
	m.queue = append(m.queue, q)
	m.mu.Unlock()
}

func (m *memBackend) addGateway(eui EUI) {
	m.mu.Lock()
	m.gateways[eui] = true
	m.mu.Unlock()
}

func waitTX(t *testing.T, g *SimGateway) TXPK {
	t.Helper()
	select {
	case pk := <-g.TX:
		return pk
	case <-time.After(3 * time.Second):
		t.Fatal("no downlink")
	}
	return TXPK{}
}

func waitUp(t *testing.T, m *memBackend) *Uplink {
	t.Helper()
	select {
	case u := <-m.uplinks:
		return u
	case <-time.After(3 * time.Second):
		t.Fatal("no uplink delivered")
	}
	return nil
}

func noTX(t *testing.T, g *SimGateway) {
	t.Helper()
	select {
	case pk := <-g.TX:
		t.Fatalf("unexpected downlink %+v", pk)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestServer(t *testing.T) {
	m := newMem()
	gwEUI, _ := ParseEUI("AA555A0000000001")
	m.gateways[gwEUI] = true
	devEUI, _ := ParseEUI("0004A30B001C0530")
	joinEUI, _ := ParseEUI("70B3D57ED0000000")
	appKey, _ := ParseKey("2B7E151628AED2A6ABF7158809CF4F3C")
	m.sessions[devEUI] = &Session{Ref: "dev-1", DevEUI: devEUI, JoinEUI: joinEUI, AppKey: &appKey, FCntUp: -1}

	srv := &Server{Region: US915, NetID: [3]byte{0, 0, 0x13}, Backend: m, Dedup: 50 * time.Millisecond}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	gw, err := DialGateway(gwEUI, srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	time.Sleep(100 * time.Millisecond) // let PULL_DATA open the downlink path

	// Join.
	dev := &SimDevice{DevEUI: devEUI, JoinEUI: joinEUI, AppKey: appKey}
	jr := dev.JoinRequest()
	tmst := gw.Send(jr, 902.3, "SF10BW125", -60, 9)
	acc := waitTX(t, gw)
	if acc.Tmst != tmst+5_000_000 || acc.Freq != 923.3 || acc.Datr != "SF10BW500" || !acc.IPol {
		t.Fatalf("join accept window: %+v (uplink tmst %d)", acc, tmst)
	}
	if err := dev.AcceptJoin(acc.Decode()); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.ByDevEUI(context.Background(), devEUI); s.DevAddr != dev.DevAddr || s.NwkSKey != dev.NwkSKey || s.DevAddr[0]>>1 != 0x13 {
		t.Fatalf("session mismatch: server %v/%v device %v", s.DevAddr, s.NwkSKey, dev.DevAddr)
	}
	// A replayed join request is ignored.
	gw.Send(jr, 902.3, "SF10BW125", -60, 9)
	noTX(t, gw)

	// Unconfirmed uplink, heard by two gateways: delivered once, no downlink.
	up := dev.Uplink(2, []byte{0x01, 0x02}, false, nil)
	gw2EUI, _ := ParseEUI("AA555A0000000002")
	m.addGateway(gw2EUI)
	gw2, _ := DialGateway(gw2EUI, srv.Addr())
	defer gw2.Close()
	gw2.Send(up, 904.1, "SF7BW125", -100, -5)
	gw.Send(up, 904.1, "SF7BW125", -70, 7)
	u := waitUp(t, m)
	if u.FPort != 2 || !bytes.Equal(u.Payload, []byte{1, 2}) || u.FCnt != 0 || u.Gateways != 2 || u.Gateway != gwEUI {
		t.Fatalf("uplink: %+v", u)
	}
	noTX(t, gw)
	select {
	case extra := <-m.uplinks:
		t.Fatalf("delivered twice: %+v", extra)
	default:
	}

	// The same frame again is a replay.
	gw.Send(up, 904.1, "SF7BW125", -70, 7)
	select {
	case u := <-m.uplinks:
		t.Fatalf("replay delivered: %+v", u)
	case <-time.After(300 * time.Millisecond):
	}

	// Confirmed uplink with a queued downlink and a LinkCheckReq: one
	// answer carries the ACK, the MAC answer and the data.
	m.enqueue(&Queued{ID: "q1", FPort: 10, Payload: []byte("hello")})
	up = dev.Uplink(3, []byte{0xFF}, true, []byte{cidLinkCheck})
	tmst = gw.Send(up, 904.1, "SF7BW125", -70, 7)
	waitUp(t, m)
	pk := waitTX(t, gw)
	if pk.Tmst != tmst+1_000_000 || pk.Freq != 923.9 || pk.Datr != "SF7BW500" {
		t.Fatalf("RX1 params: %+v", pk)
	}
	r, err := dev.Downlink(pk.Decode())
	if err != nil {
		t.Fatal(err)
	}
	if !r.ACK || r.FPort != 10 || string(r.Payload) != "hello" || len(r.FOpts) != 3 || r.FOpts[0] != cidLinkCheck || r.FOpts[2] != 1 {
		t.Fatalf("downlink: %+v", r)
	}
	if d := <-m.done; d != "q1:ok" {
		t.Fatalf("done: %s", d)
	}

	// The gateway refuses RX1: the same frame goes out in RX2.
	m.enqueue(&Queued{ID: "q2", FPort: 11, Payload: []byte{9}})
	gw.SetRefuse(func(p TXPK) string {
		if p.Datr != US915.Datr(US915.RX2DR) {
			return "TOO_LATE"
		}
		return ""
	})
	tmst = gw.Send(dev.Uplink(3, []byte{1}, false, nil), 904.1, "SF7BW125", -70, 7)
	waitUp(t, m)
	pk = waitTX(t, gw)
	if pk.Freq != 923.3 || pk.Datr != "SF12BW500" || pk.Tmst != tmst+2_000_000 {
		t.Fatalf("RX2 params: %+v", pk)
	}
	if r, err := dev.Downlink(pk.Decode()); err != nil || r.FPort != 11 {
		t.Fatalf("RX2 downlink: %+v %v", r, err)
	}
	<-m.done
	gw.SetRefuse(nil)

	// Confirmed downlink: settled by the device's next uplink.
	m.enqueue(&Queued{ID: "q3", FPort: 12, Payload: []byte{7}, Confirmed: true})
	gw.Send(dev.Uplink(3, []byte{1}, false, nil), 904.1, "SF7BW125", -70, 7)
	waitUp(t, m)
	if r, err := dev.Downlink(waitTX(t, gw).Decode()); err != nil || !r.Confirmed {
		t.Fatalf("confirmed downlink: %+v %v", r, err)
	}
	select {
	case d := <-m.done:
		t.Fatalf("settled before the device answered: %s", d)
	case <-time.After(200 * time.Millisecond):
	}
	ack := dev.Uplink(3, nil, false, nil)
	ack[5] |= 0x20 // ACK bit; recompute the MIC
	ack = resign(dev, ack)
	gw.Send(ack, 904.1, "SF7BW125", -70, 7)
	waitUp(t, m)
	if d := <-m.done; d != "q3:ok" {
		t.Fatalf("confirmed done: %s", d)
	}

	// Too long for the data rate: refused, not sent.
	m.enqueue(&Queued{ID: "q4", FPort: 1, Payload: make([]byte, 100)})
	gw.Send(dev.Uplink(3, []byte{1}, false, nil), 902.3, "SF10BW125", -70, 7)
	waitUp(t, m)
	if d := <-m.done; d[:3] != "q4:" || d == "q4:ok" {
		t.Fatalf("oversized: %s", d)
	}

	// An unregistered gateway is ignored.
	strangerEUI, _ := ParseEUI("BB00000000000009")
	stranger, _ := DialGateway(strangerEUI, srv.Addr())
	defer stranger.Close()
	stranger.Send(dev.Uplink(3, []byte{1}, false, nil), 904.1, "SF7BW125", -70, 7)
	select {
	case u := <-m.uplinks:
		t.Fatalf("stranger's uplink delivered: %+v", u)
	case <-time.After(300 * time.Millisecond):
	}
}

// resign recomputes an uplink's MIC after a header change (FCnt was
// already advanced by Uplink).
func resign(d *SimDevice, phy []byte) []byte {
	fcnt := d.FCntUp - 1
	mic := dataMIC(d.NwkSKey, dirUp, d.DevAddr, fcnt, phy[:len(phy)-4])
	copy(phy[len(phy)-4:], mic[:])
	return phy
}

func TestABPRelaxedCounter(t *testing.T) {
	m := newMem()
	gwEUI, _ := ParseEUI("AA555A0000000001")
	m.gateways[gwEUI] = true
	devEUI, _ := ParseEUI("0004A30B001C0531")
	addr, _ := ParseDevAddr("26011BDA")
	nwk, _ := ParseKey("000102030405060708090A0B0C0D0E0F")
	app, _ := ParseKey("0F0E0D0C0B0A09080706050403020100")
	m.sessions[devEUI] = &Session{DevEUI: devEUI, DevAddr: addr, NwkSKey: nwk, AppSKey: app, Active: true,
		FCntUp: 500, RelaxFCnt: true}
	srv := &Server{Region: EU868, Backend: m, Dedup: 30 * time.Millisecond}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	gw, _ := DialGateway(gwEUI, srv.Addr())
	defer gw.Close()
	dev := &SimDevice{DevAddr: addr, NwkSKey: nwk, AppSKey: app}
	gw.Send(dev.Uplink(1, []byte("after reboot"), false, nil), 868.1, "SF7BW125", -50, 10)
	if u := waitUp(t, m); string(u.Payload) != "after reboot" || u.FCnt != 0 {
		t.Fatalf("relaxed: %+v", u)
	}
}

func TestCayenne(t *testing.T) {
	// temperature 27.2 C on channel 3, humidity 50% on 5, GPS on 1, accelerometer on 6
	b := unhex("03670110" + "056864" + "018806765ff2960a0003e8" + "067104D2FB2E0000")
	got, err := decodeCayenne(b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"temperature_3": 27.2, "humidity_5": 50.0, "gps_1_lat": 42.3519, "gps_1_lon": -87.9094,
		"gps_1_alt": 10.0, "accelerometer_6_x": 1.234, "accelerometer_6_y": -1.234, "accelerometer_6_z": 0.0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, err := decodeCayenne([]byte{1, 250, 0}); err == nil {
		t.Error("unknown type should fail")
	}
}

func TestFieldsCodec(t *testing.T) {
	c := Codec{Format: "fields", Fields: []Field{
		{Stream: "temp", Offset: 0, Type: "int16", Scale: 0.01},
		{Stream: "battery", Offset: 2, Type: "uint16le", Scale: 0.001},
		{Stream: "door", Offset: 4, Type: "bool", Bit: 1},
		{Stream: "count", Offset: 5, Type: "uint24"},
		{Stream: "missing", Offset: 20, Type: "uint8"},
	}}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Decode(1, unhex("F830"+"B80B"+"02"+"000102"))
	want := map[string]any{"temp": -20.0, "battery": 3.0, "door": true, "count": 258.0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["missing"]; ok {
		t.Error("a field past the payload should be skipped")
	}
	c.Ports = []int{2}
	if got, _ := c.Decode(1, []byte{0xAB}); got["payload"] != "ab" {
		t.Errorf("other port: %v", got)
	}
	for _, bad := range []Codec{{Format: "xml"}, {Format: "fields"}, {Format: "fields", Fields: []Field{{Stream: "a", Type: "uint64"}}},
		{Format: "cayenne", Fields: []Field{{Stream: "a", Type: "uint8"}}}} {
		if bad.Check() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// A strict LoRaWAN 1.0.4 device refuses a JoinNonce that is not higher
// than the last one it accepted (SimDevice.AcceptJoin does so).
func TestJoinNonceCountsUp(t *testing.T) {
	m := newMem()
	gwEUI, _ := ParseEUI("AA555A0000000001")
	m.gateways[gwEUI] = true
	devEUI, _ := ParseEUI("0004A30B001C0530")
	appKey, _ := ParseKey("2B7E151628AED2A6ABF7158809CF4F3C")
	srv := &Server{Region: US915, Backend: m, Dedup: 20 * time.Millisecond}
	if err := srv.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	gw, err := DialGateway(gwEUI, srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	time.Sleep(100 * time.Millisecond)

	dev := &SimDevice{DevEUI: devEUI, AppKey: appKey}
	join := func(want uint32) {
		t.Helper()
		gw.Send(dev.JoinRequest(), 902.3, "SF10BW125", -60, 9)
		if err := dev.AcceptJoin(waitTX(t, gw).Decode()); err != nil {
			t.Fatal(err)
		}
		if dev.JoinNonce != want {
			t.Fatalf("JoinNonce %d, want %d", dev.JoinNonce, want)
		}
		if s, _ := m.ByDevEUI(context.Background(), devEUI); s.NwkSKey != dev.NwkSKey || s.AppSKey != dev.AppSKey {
			t.Fatal("session keys differ")
		}
	}
	start := func(last uint32) {
		m.Save(context.Background(), &Session{Ref: "dev-1", DevEUI: devEUI, AppKey: &appKey, FCntUp: -1, JoinNonce: last})
	}
	start(0)
	join(1)
	join(2)
	start(0x00FFFE) // past each byte
	join(0x00FFFF)
	join(0x010000)
	start(maxJoinNonce - 1)
	join(maxJoinNonce)
	// Used up: it starts over, which only devices that don't check accept.
	dev.JoinNonce = 0
	join(1)
}
