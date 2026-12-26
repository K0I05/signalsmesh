package edge

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/trafficsim"
)

func TestRampCommands(t *testing.T) {
	r, err := trafficsim.NewRamp(trafficsim.Config{Lanes: 2, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go r.Serve(t.Context(), conn)
	set := func(oid string, v int) {
		t.Helper()
		at := conn.LocalAddr().(*net.UDPAddr)
		g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(at.Port), Community: "public", Version: gosnmp.Version1, Timeout: time.Second}
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		if res, err := g.Set([]gosnmp.SnmpPDU{{Name: "1.3.6.1.4.1.1206.4.2.2." + oid, Type: gosnmp.Integer, Value: v}}); err != nil || res.Error != 0 {
			t.Fatal(res, err)
		}
	}
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: ramp, kind: ramp, address: "%[1]s", token: a, writable: true}
  - {name: locked, kind: ramp, address: "%[1]s", token: b}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	read := func() map[string]any {
		t.Helper()
		v, errs := src[0].Read()
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		return v
	}
	command := json.RawMessage(`{"lane": 1, "action": "fixed_rate", "rate": 480}`)
	if err := src[1].Write("meter", command); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a ramp meter that is not writable: %v", err)
	}
	if err := src[0].Write("message", command); err == nil {
		t.Error("a ramp meter took a message")
	}

	// A meter that never drops a command gets none.
	set("1.1.0", 0)
	if err := src[0].Write("meter", command); err == nil || !strings.Contains(err.Error(), "for ever") {
		t.Errorf("without a refresh threshold: %v", err)
	}
	// It is repeated for longer than it would last.
	set("1.1.0", 3)
	if err := src[0].Write("meter", command); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4500 * time.Millisecond)
	if v := read(); v["lane1.source"] != "communications" || v["lane1.command"] != "fixed_rate" || v["lane2.command"] != "none" || v["lane2.source"] != "default" {
		t.Errorf("after a while: %v", v)
	}
	// Its time is up.
	holds := src[0].(*ntcipSource).meters
	holds.mu.Lock()
	holds.lanes[1].until = time.Now()
	holds.nudge()
	holds.mu.Unlock()
	time.Sleep(500 * time.Millisecond)
	if v := read(); v["lane1.command"] != "none" {
		t.Errorf("after its time: %v", v)
	}
	// Somebody else takes over.
	if err := src[0].Write("meter", command); err != nil {
		t.Fatal(err)
	}
	set("3.1.7.1.10.1", 2)
	time.Sleep(1500 * time.Millisecond)
	if _, errs := src[0].Read(); len(errs) != 1 || !strings.Contains(errs[0].Error(), "somebody else") {
		t.Errorf("after somebody else's command: %v", errs)
	}
	if v := read(); v["lane1.command"] != "none" {
		t.Errorf("after somebody else's command: %v", v)
	}
}
