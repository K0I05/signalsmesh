package dmssim

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

const root = "1.3.6.1.4.1.1206.4.2.3"

// rig is a sign on a local port with an SNMP manager that shares no code
// with the sign or with SignalsMesh's client, and a clock moved by hand.
type rig struct {
	t *testing.T
	*Sign
	addr string
	snmp *gosnmp.GoSNMP

	clockMu sync.Mutex
	ahead   time.Duration
}

func start(t *testing.T, cfg Config) *rig {
	t.Helper()
	if cfg.ValidateTime == 0 {
		cfg.ValidateTime = -1
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, Sign: s}
	s.now = func() time.Time {
		r.clockMu.Lock()
		defer r.clockMu.Unlock()
		return time.Now().Add(r.ahead)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Serve(ctx, conn) }()
	t.Cleanup(func() { cancel(); <-done })
	r.addr = conn.LocalAddr().String()
	r.snmp = r.manager(gosnmp.Version1, "public")
	return r
}

func (r *rig) manager(v gosnmp.SnmpVersion, community string) *gosnmp.GoSNMP {
	r.t.Helper()
	a, _ := net.ResolveUDPAddr("udp", r.addr)
	g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(a.Port), Version: v, Community: community, Timeout: 300 * time.Millisecond, MaxOids: 60}
	if err := g.Connect(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { g.Conn.Close() })
	return g
}

func (r *rig) pass(d time.Duration) {
	r.clockMu.Lock()
	r.ahead += d
	r.clockMu.Unlock()
}

func (r *rig) try(oid string) (any, gosnmp.SNMPError) {
	r.t.Helper()
	p, err := r.snmp.Get([]string{root + oid})
	if err != nil {
		r.t.Fatalf("get %s: %v", oid, err)
	}
	return p.Variables[0].Value, p.Error
}

func (r *rig) num(oid string) int {
	r.t.Helper()
	v, e := r.try(oid)
	if e != gosnmp.NoError {
		r.t.Fatalf("get %s: %v", oid, e)
	}
	return int(gosnmp.ToBigInt(v).Int64())
}

func (r *rig) str(oid string) string {
	r.t.Helper()
	v, e := r.try(oid)
	b, ok := v.([]byte)
	if e != gosnmp.NoError || !ok {
		r.t.Fatalf("get %s: %v %v", oid, e, v)
	}
	return string(b)
}

func (r *rig) wantNum(oid string, want int) {
	r.t.Helper()
	if n := r.num(oid); n != want {
		r.t.Errorf("%s is %d, want %d", oid, n, want)
	}
}

func (r *rig) wantStr(oid, want string) {
	r.t.Helper()
	if s := r.str(oid); s != want {
		r.t.Errorf("%s is %q, want %q", oid, s, want)
	}
}

func pdu(oid string, v any) gosnmp.SnmpPDU {
	p := gosnmp.SnmpPDU{Name: root + oid, Type: gosnmp.Integer, Value: v}
	switch v := v.(type) {
	case string:
		p.Type, p.Value = gosnmp.OctetString, []byte(v)
	case []byte:
		p.Type = gosnmp.OctetString
	}
	return p
}

// set writes objects in one request, given as pairs of object and value.
func (r *rig) set(pairs ...any) gosnmp.SNMPError {
	r.t.Helper()
	var vars []gosnmp.SnmpPDU
	for i := 0; i < len(pairs); i += 2 {
		vars = append(vars, pdu(pairs[i].(string), pairs[i+1]))
	}
	p, err := r.snmp.Set(vars)
	if err != nil {
		r.t.Fatalf("set %v: %v", pairs, err)
	}
	return p.Error
}

func (r *rig) must(pairs ...any) {
	r.t.Helper()
	if e := r.set(pairs...); e != gosnmp.NoError {
		r.t.Fatalf("set %v: %v", pairs, e)
	}
}

func (r *rig) refuses(want gosnmp.SNMPError, pairs ...any) {
	r.t.Helper()
	if e := r.set(pairs...); e != want {
		r.t.Errorf("set %v: %v, want %v", pairs, e, want)
	}
}

func (r *rig) do(a Action) {
	r.t.Helper()
	if err := r.Do(a); err != nil {
		r.t.Fatalf("%+v: %v", a, err)
	}
}

// store writes a changeable message and returns its code.
func (r *rig) store(n int, multi string, priority int) []byte {
	r.t.Helper()
	row := func(col int) string { return fmt.Sprintf(".5.8.1.%d.3.%d", col, n) }
	r.must(row(9), 6)
	r.must(row(3), multi, row(4), "test", row(6), 0, row(7), 0, row(8), priority)
	r.must(row(9), 7)
	r.wantNum(row(9), 4)
	return messageID(3, n, r.num(row(5)))
}

func messageID(memory, number, crc int) []byte {
	return []byte{byte(memory), byte(number >> 8), byte(number), byte(crc >> 8), byte(crc)}
}

func activation(minutes, priority int, id []byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, uint16(minutes))
	return append(append(append(b, byte(priority)), id...), 10, 0, 0, 7)
}

// The example of the standard: this text without beacons or pixel service
// has the checksum 95F9.
func TestChecksumOfTheStandard(t *testing.T) {
	r := start(t, Config{})
	id := r.store(1, "[jp3]TEST [fl]Flashing[/fl]", 128)
	if want := []byte{3, 0, 1, 0x95, 0xf9}; !bytes.Equal(id, want) {
		t.Fatalf("the message code is %x, want %x", id, want)
	}
	r.must(".6.3.0", activation(90, 128, id))
	r.wantStr(".5.8.1.3.5.1", "[jp3]TEST [fl]Flashing[/fl]")
	r.wantStr(".6.5.0", string(id))
	r.wantNum(".6.4.0", 90)
	r.wantNum(".6.7.0", 8)
	r.wantStr(".6.3.0", string([]byte{0, 90, 128, 3, 0, 1, 0x95, 0xf9, 10, 0, 0, 7}))
	r.pass(time.Minute)
	r.wantNum(".6.4.0", 89)
}

func TestVersion1Only(t *testing.T) {
	r := start(t, Config{})
	// Objects of later versions, and the blank message type.
	for _, oid := range []string{".6.24.0", ".6.25.0", ".6.26.0", ".4.11.0", ".5.10.0", ".5.8.1.3.7.1", ".3.4.0", ".3.2.1.8.1", ".9.7.12.0", ".10.1.0"} {
		if _, e := r.try(oid); e != gosnmp.NoSuchName {
			t.Errorf("%s: %v, want noSuchName", oid, e)
		}
	}
	r.refuses(gosnmp.NoSuchName, ".5.8.1.9.3.51", 6)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(65535, 255, messageID(7, 1, 0)))
	r.wantNum(".6.17.0", 5)
}

func TestMessageStates(t *testing.T) {
	r := start(t, Config{ValidateTime: 200 * time.Millisecond})
	const status, multi = ".5.8.1.9.3.1", ".5.8.1.3.3.1"
	r.wantNum(status, 1)
	r.refuses(gosnmp.GenErr, status, 7) // not in use yet
	r.refuses(gosnmp.GenErr, multi, "X")
	for n := 1; n <= 5; n++ {
		r.refuses(gosnmp.GenErr, status, n)
	}
	r.must(status, 6)
	r.wantNum(status, 2)
	r.refuses(gosnmp.GenErr, status, 6)
	r.must(multi, "ONE")
	r.must(status, 7)
	r.wantNum(status, 3)
	r.refuses(gosnmp.GenErr, multi, "TWO")
	r.pass(time.Second)
	r.wantNum(status, 4)
	r.wantNum(".5.9.0", 2)
	r.wantNum(".5.2.0", 1)
	r.refuses(gosnmp.GenErr, multi, "TWO")
	r.must(status, 6)
	r.must(multi, "[bogus]X")
	r.must(status, 7)
	r.pass(time.Second)
	r.wantNum(status, 5)
	r.wantNum(".5.9.0", 5)
	r.wantNum(".6.18.0", 3)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 200, messageID(3, 1, r.num(".5.8.1.5.3.1"))))
	r.must(status, 8)
	r.wantNum(status, 1)
	r.wantNum(".5.2.0", 0)
	// Permanent messages and what is showing can't be written.
	if e := r.set(".5.8.1.3.2.1", "X"); e == gosnmp.NoError {
		t.Error("a permanent message was overwritten")
	}
	if e := r.set(".5.8.1.3.5.1", "X"); e == gosnmp.NoError {
		t.Error("the message showing was overwritten")
	}
}

func TestSetsAreAllOrNothing(t *testing.T) {
	r := start(t, Config{})
	r.must(".5.8.1.9.3.1", 6)
	r.refuses(gosnmp.BadValue, ".5.8.1.3.3.1", "NEW", ".5.8.1.8.3.1", 256)
	r.wantStr(".5.8.1.3.3.1", "")
	r.refuses(gosnmp.BadValue, ".5.8.1.3.3.1", 12)
	r.refuses(gosnmp.NoSuchName, ".5.8.1.3.3.1", "NEW", ".6.25.0", 1)
	r.wantStr(".5.8.1.3.3.1", "")
	// Reading several, one of which is missing, gives none of them.
	p, err := r.snmp.Get([]string{root + ".1.1.0", root + ".6.25.0"})
	if err != nil || p.Error != gosnmp.NoSuchName || p.ErrorIndex != 2 {
		t.Errorf("got %v at %d, %v", p.Error, p.ErrorIndex, err)
	}
}

func TestActivation(t *testing.T) {
	r := start(t, Config{})
	low, high := r.store(1, "LOW", 50), r.store(2, "HIGH", 200)
	bad := append([]byte{}, low...)
	bad[4]++
	for _, c := range []struct {
		id   []byte
		want int
	}{{messageID(9, 1, 0), 5}, {messageID(3, 99, 0), 6}, {messageID(3, 3, 0), 4}, {bad, 7}} {
		r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 255, c.id))
		r.wantNum(".6.17.0", c.want)
	}
	r.must(".6.3.0", activation(10, 100, high))
	r.wantNum(".6.17.0", 2)
	// The message keeps its own priority once it shows.
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 199, low))
	r.wantNum(".6.17.0", 3)
	r.wantStr(".5.8.1.3.5.1", "HIGH")
	r.must(".6.3.0", activation(10, 200, low))
	r.wantStr(".5.8.1.3.5.1", "LOW")
	// Then the end of its time, and the message set up for that.
	r.must(".6.15.0", high)
	r.pass(9 * time.Minute)
	r.wantNum(".6.4.0", 1)
	r.pass(time.Minute + time.Second)
	r.wantStr(".5.8.1.3.5.1", "HIGH")
	r.wantNum(".6.7.0", 14)
	r.wantNum(".6.4.0", 65535)
	r.refuses(gosnmp.BadValue, ".6.3.0", []byte{1, 2, 3})
}

func TestLocalControl(t *testing.T) {
	r := start(t, Config{})
	id := r.store(1, "CENTRAL", 128)
	if err := r.Do(Action{Do: "message", Text: "LOCAL"}); err == nil {
		t.Error("a local message showed under central control")
	}
	r.do(Action{Do: "local", On: true})
	r.wantNum(".6.1.0", 2)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 255, id))
	r.wantNum(".6.17.0", 9)
	if err := r.Do(Action{Do: "message", Text: "[fo99]X"}); err == nil || !strings.Contains(err.Error(), "character 1") {
		t.Errorf("a wrong message: %v", err)
	}
	r.do(Action{Do: "message", Text: "LOCAL"})
	r.wantStr(".5.8.1.3.5.1", "LOCAL")
	r.wantNum(".6.7.0", 2)
	r.do(Action{Do: "local"})
	r.must(".6.3.0", activation(10, 255, id))
	r.wantStr(".5.8.1.3.5.1", "CENTRAL")
}

func TestLostCommunications(t *testing.T) {
	r := start(t, Config{})
	normal, lost := r.store(1, "NORMAL", 255), r.store(2, "CALL 511", 100)
	r.must(".6.3.0", activation(65535, 255, normal))
	r.must(".6.12.0", lost)
	r.must(".6.13.0", 5)
	r.pass(4 * time.Minute)
	r.wantStr(".5.8.1.3.5.1", "NORMAL")
	r.pass(4 * time.Minute) // the last request counts
	r.wantStr(".5.8.1.3.5.1", "NORMAL")
	r.do(Action{Do: "communications"})
	if _, err := r.snmp.Get([]string{root + ".1.1.0"}); err == nil {
		t.Error("the sign answered with its communications cut")
	}
	r.pass(6 * time.Minute)
	if st := r.State(); st.Multi != "CALL 511" {
		t.Errorf("the sign shows %q", st.Multi)
	}
	r.do(Action{Do: "communications", On: true})
	r.wantNum(".6.7.0", 12)
}

func TestPowerLossAndReset(t *testing.T) {
	r := start(t, Config{BootTime: time.Second})
	normal, short, long, reset := r.store(1, "NORMAL", 128), r.store(2, "SHORT", 1), r.store(3, "LONG", 1), r.store(4, "RESET", 1)
	r.must(".5.8.1.9.4.1", 6)
	r.must(".5.8.1.3.4.1", "VOLATILE")
	r.must(".6.8.0", short, ".6.9.0", long, ".6.10.0", 60, ".6.11.0", reset)
	outage := func(d time.Duration) {
		t.Helper()
		r.must(".6.3.0", activation(65535, 255, normal))
		r.do(Action{Do: "power"})
		for _, p := range r.Picture() {
			if p != 0 {
				t.Fatal("a pixel is lit without power")
			}
		}
		r.pass(d)
		r.do(Action{Do: "power", On: true})
		r.pass(2 * time.Second)
	}
	r.must(".6.2.0", 1)
	r.pass(300 * time.Millisecond)
	r.State() // off for its restart
	r.pass(2 * time.Second)
	r.wantStr(".5.8.1.3.5.1", "RESET")
	r.wantNum(".6.7.0", 11)
	r.wantStr(".5.8.1.3.4.1", "VOLATILE")
	outage(30 * time.Second)
	r.wantStr(".5.8.1.3.5.1", "SHORT")
	r.wantNum(".6.7.0", 10)
	r.wantStr(".5.8.1.3.4.1", "")
	outage(90 * time.Second)
	r.wantStr(".5.8.1.3.5.1", "LONG")
	r.wantStr(".5.8.1.3.3.1", "NORMAL") // changeable messages stay
}

func TestCommunities(t *testing.T) {
	r := start(t, Config{Community: "look", WriteCommunity: "touch"})
	silent := func(g *gosnmp.GoSNMP, v gosnmp.SnmpPDU, set bool) {
		t.Helper()
		var err error
		if set {
			_, err = g.Set([]gosnmp.SnmpPDU{v})
		} else {
			_, err = g.Get([]string{v.Name})
		}
		if err == nil {
			t.Error("the sign answered")
		}
	}
	silent(r.snmp, pdu(".1.1.0", 0), false)
	silent(r.manager(gosnmp.Version2c, "look"), pdu(".1.1.0", 0), false)
	r.snmp = r.manager(gosnmp.Version1, "look")
	r.wantNum(".1.2.0", 6)
	if p, err := r.snmp.Set([]gosnmp.SnmpPDU{pdu(".5.8.1.9.3.1", 6)}); err == nil && p.Error == gosnmp.NoError {
		t.Error("the reading community can write")
	}
	r.snmp = r.manager(gosnmp.Version1, "touch")
	r.must(".5.8.1.9.3.1", 6)
}

func TestVersion2c(t *testing.T) {
	r := start(t, Config{V2c: true})
	g := r.manager(gosnmp.Version2c, "public")
	p, err := g.Get([]string{root + ".1.1.0", root + ".6.25.0"})
	if err != nil || p.Error != gosnmp.NoError || p.Variables[1].Type != gosnmp.NoSuchObject {
		t.Errorf("got %+v, %v", p, err)
	}
	n := 0
	if err := g.BulkWalk(root+".5", func(gosnmp.SnmpPDU) error { n++; return nil }); err != nil || n < 500 {
		t.Errorf("walked %d objects: %v", n, err)
	}
}

func TestWalkIsInOrder(t *testing.T) {
	r := start(t, Config{})
	last := []uint32{}
	n := 0
	if err := r.snmp.Walk(".1.3.6.1", func(v gosnmp.SnmpPDU) error {
		oid := parseOID(strings.TrimPrefix(v.Name, "."))
		less := len(last) < len(oid)
		for i := range min(len(last), len(oid)) {
			if last[i] != oid[i] {
				less = last[i] < oid[i]
				break
			}
		}
		if !less {
			return fmt.Errorf("%v follows %v", oid, last)
		}
		last = oid
		n++
		return nil
	}); err != nil || n < 1000 {
		t.Errorf("%d objects: %v", n, err)
	}
}

func TestTooBig(t *testing.T) {
	r := start(t, Config{MaxPacket: 484})
	r.store(1, strings.Repeat("[jp3]A[np]", 5)+strings.Repeat("[jl3]", 40)+"B", 128)
	p, err := r.snmp.Get([]string{root + ".5.8.1.3.3.1", root + ".5.8.1.3.3.1"})
	if err != nil || p.Error != gosnmp.TooBig {
		t.Errorf("got %v, %v", p.Error, err)
	}
}

func TestIllumination(t *testing.T) {
	r := start(t, Config{})
	r.do(Action{Do: "daylight", Value: 0})
	night := r.num(".7.5.0")
	r.do(Action{Do: "daylight", Value: 100})
	day := r.num(".7.5.0")
	if night >= day {
		t.Errorf("level %d by night, %d by day", night, day)
	}
	r.must(".7.1.0", 4)
	r.must(".7.6.0", 3)
	r.wantNum(".7.5.0", 3)
	r.refuses(gosnmp.BadValue, ".7.1.0", 5) // a mode of version 2
	r.must(".7.7.0", []byte{2, 0x20, 0, 0, 0, 2, 0, 0xff, 0xff, 1, 0x80, 3, 0xff})
	r.wantNum(".7.8.0", 2)
	if e := r.set(".7.7.0", []byte{2, 1}); e == gosnmp.NoError {
		t.Error("a broken brightness table was taken")
	}
	r.wantNum(".7.8.0", 6)
}

func TestFaults(t *testing.T) {
	r := start(t, Config{TestTime: time.Second})
	r.wantNum(".9.7.1.0", 0)
	r.do(Action{Do: "door", On: true})
	r.do(Action{Do: "fan", On: true})
	r.do(Action{Do: "linePower"})
	r.do(Action{Do: "cabinetTemp", Value: 70})
	r.do(Action{Do: "pixels", Value: 7})
	if n := r.num(".9.6.0"); n == 0 {
		t.Error("the door is closed")
	}
	r.wantNum(".9.7.1.0", 1<<2|1<<5|1<<9|1<<10)
	r.wantNum(".9.7.2.0", 7)
	for i := 1; i <= 7; i++ { // version 1 has only bit 0 for stuck on
		if n := r.num(fmt.Sprintf(".9.7.3.1.5.3.%d", i)); n > 1 {
			t.Errorf("the status of failed pixel %d is %d", i, n)
		}
	}
	r.must(".9.7.4.0", 4)
	r.wantNum(".9.7.2.0", 0)
	r.wantNum(".9.7.4.0", 2)
	r.do(Action{Do: "repair"})
	r.must(".9.7.4.0", 3)
	r.pass(2 * time.Second)
	r.wantNum(".9.7.4.0", 2)
	r.wantNum(".9.7.2.0", 0)
	r.wantNum(".9.7.1.0", 1<<2|1<<9|1<<10)
	r.wantNum(".9.9.1.0", 70)
	if err := r.Do(Action{Do: "explode"}); err == nil {
		t.Error("an unknown action was taken")
	}
}

func TestAuxiliaryPorts(t *testing.T) {
	r := start(t, Config{})
	const aux = "1.3.6.1.4.1.1206.2.1.1"
	do := func(oid string, v any, want gosnmp.SNMPError) {
		t.Helper()
		p := pdu("", v)
		p.Name = aux + oid
		if res, err := r.snmp.Set([]gosnmp.SnmpPDU{p}); err != nil || res.Error != want {
			t.Errorf("set %s to %v: %v %v, want %v", oid, v, res, err, want)
		}
	}
	num := func(oid string) int {
		t.Helper()
		p, err := r.snmp.Get([]string{aux + oid})
		if err != nil || p.Error != gosnmp.NoError {
			t.Fatalf("get %s: %v %v", oid, p, err)
		}
		return int(gosnmp.ToBigInt(p.Variables[0].Value).Int64())
	}
	if num(".1.0") != 2 || num(".2.0") != 1 {
		t.Error("the numbers of ports are wrong")
	}
	do(".3.1.5.3.2", 1, gosnmp.NoError)
	do(".3.1.5.3.2", 2, gosnmp.BadValue)
	do(".3.1.5.3.1", 1, gosnmp.GenErr) // an input
	do(".3.1.6.3.1", 1, gosnmp.GenErr)
	do(".3.1.3.3.2", "Lamp", gosnmp.NoError)
	r.do(Action{Do: "door", On: true})
	if num(".3.1.5.3.2") != 1 || num(".3.1.5.3.1") != 1 {
		t.Error("the ports have the wrong values")
	}
}

func TestLimitsOfVersion1(t *testing.T) {
	r := start(t, Config{})
	r.refuses(gosnmp.GenErr, ".4.2.0", 1)  // a color this sign lacks
	r.refuses(gosnmp.GenErr, ".4.2.0", 10) // and one the standard lacks
	r.must(".6.20.0", "a note")
	r.wantStr(".6.20.0", "a note")
	r.must(".9.8.2.0", 90) // more than is in the tank
	r.wantNum(".9.7.1.0", 1<<2)
	r.do(Action{Do: "temperature", Value: -40})
	r.wantNum(".9.9.3.0", -40)
	r.wantNum(".9.9.6.0", 0)
}

func TestFontUpload(t *testing.T) {
	r := start(t, Config{})
	font := func(col int) string { return fmt.Sprintf(".3.2.1.%d.4", col) }
	char := func(col, ch int) string { return fmt.Sprintf(".3.4.1.%d.4.%d", col, ch) }
	r.refuses(gosnmp.GenErr, font(2), 1) // the number of another font
	r.must(font(2), 7, font(3), "Example", font(4), 7, font(5), 1, font(6), 2)
	// The two characters of the standard's example of a font version.
	a, _ := hex.DecodeString("1C59346FE18300")
	b, _ := hex.DecodeString("7B3CFFCF3CC0")
	r.must(char(2, 65), 7, char(3, 65), a)
	r.must(char(2, 66), 6, char(3, 66), b)
	id := r.num(font(7))
	if id == 0 {
		t.Error("the font has no version")
	}
	r.must(char(2, 66), 0)
	if r.num(font(7)) == id {
		t.Error("the version stays when a character goes")
	}
	msg := r.store(1, "[fo7]A", 128)
	r.must(".6.3.0", activation(10, 128, msg))
	lit := 0
	for _, p := range r.Picture() {
		if p != 0 {
			lit++ // red, green and blue: amber has all three
		}
	}
	want := 0
	for _, x := range a {
		for ; x != 0; x &= x - 1 {
			want++
		}
	}
	if lit != 3*want {
		t.Errorf("%d pixels are lit, want %d", lit/3, want)
	}
}

func TestExampleFontVersion(t *testing.T) {
	a, _ := hex.DecodeString("1C59346FE18300")
	b, _ := hex.DecodeString("7B3CFFCF3CC0")
	f := &font{number: 2, height: 7, charSpacing: 1, lineSpacing: 3}
	f.put(0x34, glyph{width: 7, bits: a})
	f.put(0x41, glyph{width: 6, bits: b})
	if id := f.versionID(); id != 0xED52 {
		t.Errorf("the version is %04X, want ED52", id)
	}
}

func TestSchedule(t *testing.T) {
	zone := time.FixedZone("", -5*3600)
	r := start(t, Config{Zone: zone})
	const global = "1.3.6.1.4.1.1206.4.2.6"
	set := func(vars ...any) {
		t.Helper()
		var p []gosnmp.SnmpPDU
		for i := 0; i < len(vars); i += 2 {
			v := pdu("", vars[i+1])
			v.Name = global + vars[i].(string)
			p = append(p, v)
		}
		if res, err := r.snmp.Set(p); err != nil || res.Error != gosnmp.NoError {
			t.Fatalf("%v: %v %v", vars, res, err)
		}
	}
	id := r.store(1, "RUSH HOUR", 1)
	r.must(".8.2.1.2.1", id)
	at := time.Now().In(zone).Add(2 * time.Hour)
	set(".3.3.2.1.2.1", 0xfff*2, ".3.3.2.1.3.1", 0x7f*2, ".3.3.2.1.4.1", -2, ".3.3.2.1.5.1", 1)
	v := gosnmp.SnmpPDU{Name: global + ".3.3.5.1.5.1.1", Type: gosnmp.ObjectIdentifier, Value: root + ".8.2.1.1.1"}
	set(".3.3.5.1.3.1.1", at.Hour(), ".3.3.5.1.4.1.1", at.Minute())
	if res, err := r.snmp.Set([]gosnmp.SnmpPDU{v}); err != nil || res.Error != gosnmp.NoError {
		t.Fatalf("%v %v", res, err)
	}
	r.must(".6.3.0", activation(65535, 255, messageID(6, 1, r.num(".5.8.1.5.6.1"))))
	r.wantNum(".6.7.0", 9)
	r.pass(2*time.Hour + time.Minute)
	r.wantStr(".5.8.1.3.5.1", "RUSH HOUR")
	r.wantStr(".6.5.0", string(id))
}

func TestGarbageIsIgnored(t *testing.T) {
	r := start(t, Config{})
	c, err := net.Dial("udp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, b := range []string{"", "0", "hello", "\x30\x82\xff\xff", "\x30\x03\x02\x01\x00", strings.Repeat("\x30\x80", 300)} {
		c.Write([]byte(b))
	}
	r.wantNum(".1.2.0", 6)
}

func FuzzReceive(f *testing.F) {
	b, _ := (&gosnmp.SnmpPacket{Version: gosnmp.Version1, Community: "public", PDUType: gosnmp.SetRequest,
		Variables: []gosnmp.SnmpPDU{pdu(".5.8.1.9.3.1", 6)}}).MarshalMsg()
	f.Add(b)
	s, err := New(Config{})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, b []byte) { s.receive(b, "127.0.0.1:9") })
}
