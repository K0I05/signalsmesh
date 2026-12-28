package plc_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/plc"
	"github.com/K0I05/signalsmesh/internal/plc/plctest"
)

func tag(t *testing.T, kind, address, typ string) *plc.Tag {
	t.Helper()
	x, err := plc.Parse(kind, address, typ, false)
	if err != nil {
		t.Fatalf("%s %s: %v", address, typ, err)
	}
	return x
}

func client(t *testing.T, kind, addr string, slot int) plc.Client {
	t.Helper()
	c, err := plc.New(kind, addr, plc.Options{Slot: slot, Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// expect reads tags, given as "address type", and compares. An error is
// compared by a part of its text.
func expect(t *testing.T, kind string, c plc.Client, want map[string]any) {
	t.Helper()
	var names []string
	var tags []*plc.Tag
	for n := range want {
		address, typ, _ := strings.Cut(n, " ")
		names, tags = append(names, n), append(tags, tag(t, kind, address, typ))
	}
	got, err := c.Read(tags)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		if text, ok := want[n].(string); ok {
			if got[i].Err == nil || !strings.Contains(got[i].Err.Error(), text) {
				t.Errorf("%s: %v, %v; want the error %q", n, got[i].Value, got[i].Err, text)
			}
		} else if got[i].Err != nil || got[i].Value != want[n] {
			t.Errorf("%s: %v, %v; want %v", n, got[i].Value, got[i].Err, want[n])
		}
	}
}

func write(t *testing.T, kind string, c plc.Client, address, typ string, v any) {
	t.Helper()
	if err := c.Write(tag(t, kind, address, typ), v); err != nil {
		t.Fatalf("write %s: %v", address, err)
	}
}

func same(t *testing.T, got []byte, want ...byte) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("% x, want % x", got, want)
	}
}

func TestS7(t *testing.T) {
	p := plctest.S7(t, 240)
	db := plctest.Area{Code: 0x84, DB: 5}
	// 21.05, -2, 70000, bits 1 and 7, 0x1234 as BCD
	b := []byte{0x41, 0xA8, 0x66, 0x66, 0xFF, 0xFE, 0, 1, 0x11, 0x70, 0x82, 0, 0x12, 0x34}
	p.Set(db, append(b, make([]byte, 586)...))
	p.Set(plctest.Area{Code: 0x83}, []byte{1, 2, 3, 4})
	c := client(t, plc.S7, p.Addr, 1)
	expect(t, plc.S7, c, map[string]any{
		"DB5.DBD0 real": 21.05, "%db5.dbw4 INT": -2.0, "DB5.DBD6 dint": 70000.0, "DB5.DBX10.1": true, "DB5.DBX10.0": false,
		"DB5.DBX10.7": true, "DB5.DBW12 bcd16": 1234.0, "DB5.DBW4": 65534.0, "MW2": 772.0, "MB1": 2.0, "M0.0": true,
		"DB5.DBD598 real": "no such address", "DB6.DBW0": "no such block", "DB5.DBD500 real": 0.0,
	})
	// Neighbours share a request, and what is longer than the PLC takes is split.
	p.Requests()
	want := map[string]any{}
	for i := 20; i < 600; i += 10 {
		want[fmt.Sprintf("DB5.DBW%d", i)] = 0.0
	}
	if expect(t, plc.S7, c, want); p.Requests() != 3 {
		t.Error("not read in 3 requests")
	}
	write(t, plc.S7, c, "DB5.DBD100", "real", 21.05)
	write(t, plc.S7, c, "DB5.DBX104.3", "", true)
	write(t, plc.S7, c, "DB5.DBW106", "int", -300.0)
	same(t, p.Get(db, 100, 8), 0x41, 0xA8, 0x66, 0x66, 8, 0, 0xFE, 0xD4)
	write(t, plc.S7, c, "DB5.DBX104.3", "", false)
	same(t, p.Get(db, 104, 1), 0)
	for _, x := range []struct {
		address, typ string
		v            any
	}{{"DB5.DBW0", "int", 40000.0}, {"DB5.DBW0", "", -1.0}, {"DB5.DBX0.0", "", 1.0}, {"DB5.DBW0", "", true}, {"DB9.DBW0", "", 1.0}, {"IW0", "", 1.0}, {"DB5.DBW0", "bcd16", 10000.0}} {
		if err := c.Write(tag(t, plc.S7, x.address, x.typ), x.v); err == nil {
			t.Errorf("wrote %v to %s", x.v, x.address)
		}
	}
	p.Refuse(true)
	expect(t, plc.S7, c, map[string]any{"MB0": "PUT/GET"})
	if _, err := client(t, plc.S7, p.Addr, 2).Read([]*plc.Tag{tag(t, plc.S7, "MB0", "")}); err == nil || !strings.Contains(err.Error(), "slot") {
		t.Errorf("wrong slot: %v", err)
	}
}

func TestMelsec(t *testing.T) {
	p := plctest.Melsec(t)
	d, m := plctest.Area{Code: 0xA8}, plctest.Area{Code: 0x90}
	p.Set(d, append([]byte{0x66, 0x66, 0xA8, 0x41, 0xFE, 0xFF, 0x70, 0x11, 1, 0}, make([]byte, 90)...))
	p.Set(m, []byte{0, 0, 2, 0x80})
	p.Set(plctest.Area{Code: 0x9C}, []byte{0, 1, 0, 0})
	p.Set(plctest.Area{Code: 0xB4}, append(make([]byte, 0x1A*2), 7, 0))
	c := client(t, plc.Melsec, p.Addr, 0)
	expect(t, plc.Melsec, c, map[string]any{
		"D0 real": 21.05, "D2 int": -2.0, "D3 dint": 70000.0, "D4.0": true, "D4.F": false, "D2.F": true, "M17": true, "M16": false,
		"M31": true, "X8": true, "X9": false, "W1A": 7.0, "D49": 0.0, "D49 real": "no such address",
	})
	expect(t, plc.MelsecFX, c, map[string]any{"X10": true, "X7": false}) // octal
	write(t, plc.Melsec, c, "D10", "real", 21.05)
	write(t, plc.Melsec, c, "M5", "", true)
	write(t, plc.Melsec, c, "M17", "", false)
	same(t, p.Get(d, 20, 4), 0x66, 0x66, 0xA8, 0x41)
	same(t, p.Get(m, 0, 4), 0x20, 0, 0, 0x80)
	if err := c.Write(tag(t, plc.Melsec, "D4.1", ""), true); err == nil {
		t.Error("wrote a bit of a word")
	}
}

func TestFINS(t *testing.T) {
	p := plctest.FINS(t)
	d := plctest.Area{Code: 0x82}
	p.Set(d, append([]byte{0x66, 0x66, 0x41, 0xA8, 0xFF, 0xFE, 0x11, 0x70, 0, 1, 0x12, 0x34}, make([]byte, 88)...))
	p.Set(plctest.Area{Code: 0xB0}, []byte{0x80, 1})
	p.Set(plctest.Area{Code: 0xA2}, []byte{0, 9})
	c := client(t, plc.OmronFINS, p.Addr, 0)
	expect(t, plc.OmronFINS, c, map[string]any{
		"D0 real": 21.05, "DM2 int": -2.0, "D3 dint": 70000.0, "D5 bcd16": 1234.0, "D5.02": true, "0.00": true, "CIO0.15": true,
		"0.08": false, "E2_0": 9.0, "D49": 0.0, "D50": "no such address",
	})
	write(t, plc.OmronFINS, c, "D10", "real", 21.05)
	write(t, plc.OmronFINS, c, "D12.09", "", true)
	write(t, plc.OmronFINS, c, "0.15", "", false)
	same(t, p.Get(d, 20, 6), 0x66, 0x66, 0x41, 0xA8, 2, 0)
	same(t, p.Get(plctest.Area{Code: 0xB0}, 0, 2), 0, 1)
	swapped, err := plc.Parse(plc.OmronFINS, "D10", "real", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(swapped, 21.05); err != nil {
		t.Fatal(err)
	}
	same(t, p.Get(d, 20, 4), 0x41, 0xA8, 0x66, 0x66)
}

func TestLogix(t *testing.T) {
	p := plctest.Logix(t)
	p.SetTag("Level", 0xCA, 0x66, 0x66, 0xA8, 0x41)
	p.SetTag("Program:Main.Tank[2].Count", 0xC4, 0x70, 0x11, 1, 0)
	p.SetTag("Long[300]", 0xC3, 0xFE, 0xFF)
	p.SetTag("Pump", 0xC1, 0xFF)
	p.SetTag("Name", 0x02A0, 0xCE, 0x0F, 1, 0, 0, 0, 65)
	p.SetTag("Flags", 0xD3, 1, 0, 0, 0)
	want := map[string]any{"Level": 21.05, "Program:Main.Tank[2].Count": 70000.0, "Program:Main.Tank[2].Count.4": true,
		"Program:Main.Tank[2].Count.0": false, "Long[300]": -2.0, "Pump": true, "Nothing": "no tag of that name",
		"Name": "a structure", "Flags": "array of BOOL", "Long[300].16": "no bit 16"}
	for i := range 60 {
		n := fmt.Sprintf("A_tag_with_a_long_name_%d", i)
		p.SetTag(n, 0xC2, byte(i))
		want[n] = float64(i)
	}
	c := client(t, plc.Logix, p.Addr, 2)
	p.Requests()
	if expect(t, plc.Logix, c, want); p.Requests() > 10 {
		t.Error("tags do not share requests")
	}
	write(t, plc.Logix, c, "Level", "", 10.5)
	write(t, plc.Logix, c, "Pump", "", false)
	same(t, p.GetTag("Level"), 0, 0, 0x28, 0x41)
	same(t, p.GetTag("Pump"), 0)
	for name, v := range map[string]any{"Level": true, "Pump": 1.0, "Long[300]": 40000.0, "Nothing": 1.0, "Program:Main.Tank[2].Count.4": true} {
		if err := c.Write(tag(t, plc.Logix, name, ""), v); err == nil {
			t.Errorf("wrote %v to %s", v, name)
		}
	}
	expect(t, plc.Logix, client(t, plc.Logix, p.Addr, 0), map[string]any{"Level": "no PLC answers in that slot"})
	// Without a chassis, and one that takes one request at a time.
	p.OneByOne()
	nj := client(t, plc.OmronNJ, p.Addr, 0)
	expect(t, plc.OmronNJ, nj, map[string]any{"Pump": false, "Long[300]": -2.0, "Nothing": "no tag of that name"})
	p.SetTag("Valve", 0xC1, 0, 0) // Omron sends a bit as a word
	write(t, plc.OmronNJ, nj, "Valve", "", true)
	same(t, p.GetTag("Valve"), 1, 0)
	expect(t, plc.OmronNJ, nj, map[string]any{"Valve": true})
	p.SetTag("Digits", 0xD3, 0x34, 0x12, 0, 0)
	expect(t, plc.OmronNJ, nj, map[string]any{"Digits": 4660.0, "Digits bcd32": 1234.0, "Digits bcd16": "cannot hold"})
	write(t, plc.OmronNJ, nj, "Digits", "bcd32", 5678.0)
	same(t, p.GetTag("Digits"), 0x78, 0x56, 0, 0)
}

// A PLC that goes silent is an error, and is read again when it is back.
func TestSilence(t *testing.T) {
	for kind, p := range map[string]*plctest.PLC{plc.S7: plctest.S7(t, 480), plc.Melsec: plctest.Melsec(t), plc.OmronFINS: plctest.FINS(t), plc.Logix: plctest.Logix(t)} {
		for _, code := range []byte{0x83, 0xA8, 0x82} {
			p.Set(plctest.Area{Code: code}, []byte{0, 0})
		}
		p.SetTag("X", 0xC2, 0)
		address := map[string]string{plc.S7: "MB0", plc.Melsec: "D0", plc.OmronFINS: "D0", plc.Logix: "X"}[kind]
		c := client(t, kind, p.Addr, map[string]int{plc.S7: 1, plc.Logix: 2}[kind])
		expect(t, kind, c, map[string]any{address: 0.0})
		p.Mute(true)
		if _, err := c.Read([]*plc.Tag{tag(t, kind, address, "")}); err == nil {
			t.Errorf("%s: no error while it is silent", kind)
		}
		p.Mute(false)
		expect(t, kind, c, map[string]any{address: 0.0})
	}
}

func TestParse(t *testing.T) {
	for _, x := range []struct{ kind, address, typ string }{
		{plc.S7, "DB1.DBD0", ""}, {plc.S7, "DB1.DBW0", "real"}, {plc.S7, "DB0.DBW0", ""}, {plc.S7, "M0", ""}, {plc.S7, "M0.8", ""},
		{plc.S7, "DB1.DBX0", ""}, {plc.S7, "DB1.DBB65535", "int"}, {plc.S7, "MW0", "bool"}, {plc.S7, "D100", ""}, {plc.S7, "MW0", "text"}, {plc.S7, "MW0.1", ""},
		{plc.Melsec, "D1A", ""}, {plc.Melsec, "M1.2", ""}, {plc.Melsec, "M1", "int"}, {plc.Melsec, "D0", "byte"}, {plc.Melsec, "Q0", ""}, {plc.Melsec, "D", ""}, {plc.MelsecFX, "X8", ""},
		{plc.OmronFINS, "D0.16", ""}, {plc.OmronFINS, "E5", ""}, {plc.OmronFINS, "D65535", "real"}, {plc.OmronFINS, "T0", ""},
		{plc.Logix, "", ""}, {plc.Logix, "A[", ""}, {plc.Logix, "A[x]", ""}, {plc.Logix, "A[1,2,3,4]", ""}, {plc.Logix, "1A", ""}, {plc.Logix, "A.64", ""}, {plc.Logix, "A", "int"}, {plc.Logix, "A..B", ""}, {plc.Logix, "A.1", "bcd16"},
		{"beckhoff", "A", ""},
	} {
		if _, err := plc.Parse(x.kind, x.address, x.typ, false); err == nil {
			t.Errorf("%s accepts %q %s", x.kind, x.address, x.typ)
		}
	}
	for _, x := range []struct{ kind, address string }{{plc.S7, "IW0"}, {plc.S7, "E0.0"}, {plc.Melsec, "X0"}, {plc.Melsec, "SD5"}, {plc.OmronFINS, "A0"}, {plc.Logix, "A.3"}} {
		if tag(t, x.kind, x.address, "").CanWrite() == nil {
			t.Errorf("%s would write %s", x.kind, x.address)
		}
	}
}
