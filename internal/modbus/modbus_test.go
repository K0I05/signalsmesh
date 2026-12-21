package modbus

import (
	"errors"
	"math"
	"testing"
)

func TestClientServer(t *testing.T) {
	var s Server
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Update(func(s *Server) {
		s.Input[10], s.Input[11] = 0x41A4, 0x0000 // 20.5 as float32
		s.Discrete[3] = true
	})
	c := NewClient(s.Addr())
	defer c.Close()

	regs, err := c.ReadRegisters(1, ReadInputRegisters, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := Decode("float32", regs, false); v != 20.5 {
		t.Fatalf("float32 = %v", v)
	}
	bits, err := c.ReadBits(1, ReadDiscreteInputs, 0, 10)
	if err != nil || !bits[3] || bits[2] {
		t.Fatalf("bits %v %v", bits, err)
	}
	if err := c.WriteRegisters(1, 100, []uint16{7}); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteRegisters(1, 200, []uint16{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteCoil(1, 5, true); err != nil {
		t.Fatal(err)
	}
	s.Update(func(s *Server) {
		if s.Holding[100] != 7 || s.Holding[202] != 3 || !s.Coils[5] {
			t.Errorf("writes not applied: %v %v %v", s.Holding[100], s.Holding[202], s.Coils[5])
		}
	})
	// Reading past the end is an exception, and the connection stays usable.
	_, err = c.ReadRegisters(1, ReadHoldingRegisters, 65530, 10)
	var ex *Exception
	if !errors.As(err, &ex) || ex.Code != 2 {
		t.Fatalf("want illegal address, got %v", err)
	}
	if _, err := c.ReadRegisters(1, ReadHoldingRegisters, 100, 1); err != nil {
		t.Fatal(err)
	}
	// After the server goes away the client reports errors, then recovers on a new one.
	addr := s.Addr()
	s.Close()
	if _, err := c.ReadRegisters(1, ReadHoldingRegisters, 0, 1); err == nil {
		t.Fatal("expected an error with the server down")
	}
	var s2 Server
	if err := s2.Listen(addr); err != nil {
		t.Skip("port reuse not possible here:", err)
	}
	defer s2.Close()
	if _, err := c.ReadRegisters(1, ReadHoldingRegisters, 0, 1); err != nil {
		t.Fatalf("no reconnect: %v", err)
	}
}

func TestEncodeDecode(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		v    float64
		swap bool
	}{
		{"uint16", 65535, false}, {"int16", -2, false}, {"uint32", 70000, true}, {"int32", -70000, false},
		{"float32", 1.5, true}, {"float64", math.Pi, false}, {"int64", -1 << 40, true}, {"uint64", 1 << 50, false},
	} {
		regs, err := Encode(tc.typ, tc.v, tc.swap)
		if err != nil {
			t.Fatal(tc.typ, err)
		}
		got, err := Decode(tc.typ, regs, tc.swap)
		if err != nil || got != tc.v {
			t.Errorf("%s: %v -> %v -> %v (%v)", tc.typ, tc.v, regs, got, err)
		}
	}
	if regs, _ := Encode("uint32", 0x00010002, false); regs[0] != 1 || regs[1] != 2 {
		t.Errorf("big-endian words: %v", regs)
	}
	if regs, _ := Encode("uint32", 0x00010002, true); regs[0] != 2 || regs[1] != 1 {
		t.Errorf("swapped words: %v", regs)
	}
	if _, err := Encode("int16", 40000, false); err == nil {
		t.Error("out of range accepted")
	}
	if _, err := Decode("bogus", nil, false); err == nil {
		t.Error("unknown type accepted")
	}
}
