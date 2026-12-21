package bacnet

import (
	"bytes"
	"testing"
	"time"
)

func TestEncodeDecodeValues(t *testing.T) {
	cases := []struct {
		in   any
		kind byte
		want any
	}{
		{21.7, tagReal, 21.7},
		{-3.25, tagDouble, -3.25},
		{true, tagBoolean, true},
		{true, tagEnumerated, 1.0},
		{float64(300), tagUnsigned, 300.0},
		{"pump room", 0, "pump room"},
		{nil, 0, nil},
	}
	for _, c := range cases {
		b, err := appendValue(nil, c.in, c.kind)
		if err != nil {
			t.Fatalf("%v: %v", c.in, err)
		}
		got, n, err := decodeValue(b)
		if err != nil || n != len(b) || got != c.want {
			t.Errorf("%v (%d): got %v n=%d err=%v from % x", c.in, c.kind, got, n, err, b)
		}
	}
	// signed values keep their sign
	got, _, err := decodeValue([]byte{0x31, 0xFE})
	if err != nil || got != -2.0 {
		t.Errorf("signed: %v %v", got, err)
	}
	if _, err := appendValue(nil, 1.5, tagUnsigned); err == nil {
		t.Error("1.5 as unsigned should fail")
	}
}

func TestParseObject(t *testing.T) {
	for in, want := range map[string]ObjectID{
		"analog-input:3": {AnalogInput, 3}, "BV:12": {BinaryValue, 12}, "19:4": {MultiStateValue, 4},
	} {
		got, err := ParseObject(in)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"ai", "pump:1", "ai:-1", "ai:9999999"} {
		if _, err := ParseObject(bad); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
	if p, err := ParseProperty(""); err != nil || p != PresentValue {
		t.Error("empty property should be present-value")
	}
	if (ObjectID{AnalogValue, 7}).String() != "analog-value:7" {
		t.Error((ObjectID{AnalogValue, 7}).String())
	}
}

func newServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(1201)
	s.Set(ObjectID{AnalogInput, 1}, "Supply temp", 18.4)
	s.Set(ObjectID{AnalogValue, 2}, "Setpoint", 21.0)
	s.Set(ObjectID{BinaryOutput, 1}, "Fan", false)
	s.Set(ObjectID{MultiStateValue, 1}, "Mode", 2.0)
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestClientReadWrite(t *testing.T) {
	s := newServer(t)
	for _, route := range []Route{{}, {Network: 5, MAC: []byte{0x0A}}} {
		s.Set(ObjectID{BinaryOutput, 1}, "Fan", false)
		c := NewClient(s.Addr(), route)
		c.Timeout = time.Second
		v, err := c.ReadProperty(ObjectID{AnalogInput, 1}, PresentValue)
		if err != nil || v != 18.4 {
			t.Fatalf("route %v: read ai:1 = %v %v", route, v, err)
		}
		if v, _ := c.ReadProperty(ObjectID{AnalogInput, 1}, 77); v != "Supply temp" {
			t.Errorf("object name = %v", v)
		}
		if v, _ := c.ReadProperty(ObjectID{BinaryOutput, 1}, PresentValue); v != false {
			t.Errorf("bo:1 = %#v, want false", v)
		}
		if err := c.WriteProperty(ObjectID{BinaryOutput, 1}, PresentValue, true, 8); err != nil {
			t.Fatal(err)
		}
		if v, _ := c.ReadProperty(ObjectID{BinaryOutput, 1}, PresentValue); v != true {
			t.Errorf("bo:1 after write = %#v", v)
		}
		if err := c.WriteProperty(ObjectID{AnalogValue, 2}, PresentValue, 22.5, 16); err != nil {
			t.Fatal(err)
		}
		if s.Get(ObjectID{AnalogValue, 2}) != 22.5 {
			t.Errorf("av:2 = %v", s.Get(ObjectID{AnalogValue, 2}))
		}
		if err := c.WriteProperty(ObjectID{MultiStateValue, 1}, PresentValue, 3.0, 16); err != nil || s.Get(ObjectID{MultiStateValue, 1}) != 3.0 {
			t.Errorf("msv write: %v %v", err, s.Get(ObjectID{MultiStateValue, 1}))
		}
		// refusals come back as errors the operator can read
		if _, err := c.ReadProperty(ObjectID{AnalogInput, 99}, PresentValue); !IsUnknown(err) {
			t.Errorf("unknown object: %v", err)
		}
		if err := c.WriteProperty(ObjectID{AnalogInput, 1}, PresentValue, 1.0, 16); err == nil || err.Error() != "bacnet: write access denied" {
			t.Errorf("write to input: %v", err)
		}
		c.Close()
	}
}

func TestClientTimeout(t *testing.T) {
	s := newServer(t)
	addr := s.Addr()
	s.Close()
	c := NewClient(addr, Route{})
	c.Timeout, c.Retries = 100*time.Millisecond, 1
	if _, err := c.ReadProperty(ObjectID{AnalogInput, 1}, PresentValue); err == nil {
		t.Fatal("expected an error from a silent device")
	}
}

func TestWhoIs(t *testing.T) {
	s := newServer(t)
	got, err := WhoIs("127.0.0.1:0", s.Addr(), -1, -1, 300*time.Millisecond)
	if err != nil || len(got) != 1 || got[0].Device != 1201 || got[0].Address != s.Addr() || got[0].VendorID != 999 {
		t.Fatalf("who-is: %+v %v", got, err)
	}
	// out of range: no answer
	got, _ = WhoIs("127.0.0.1:0", s.Addr(), 1, 100, 200*time.Millisecond)
	if len(got) != 0 {
		t.Fatalf("who-is 1-100 answered: %+v", got)
	}
}

func TestFrameParse(t *testing.T) {
	msg := frame(bvlcUnicast, Route{Network: 7, MAC: []byte{1, 2}}, true, []byte{0x10, 0x08})
	p, err := parse(msg)
	if err != nil || !bytes.Equal(p.apdu, []byte{0x10, 0x08}) {
		t.Fatalf("%v % x", err, p.apdu)
	}
	if _, err := parse([]byte{0x81, 0x0A, 0, 9}); err == nil {
		t.Error("bad length should fail")
	}
}
