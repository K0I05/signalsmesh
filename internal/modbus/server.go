package modbus

import (
	"encoding/binary"
	"errors"
	"net"
	"sync"
)

// Server is an in-memory Modbus TCP server with 65536 of each kind of
// point, answering every unit ID. It stands in for a PLC or meter in tests
// and in smedge's simulator.
type Server struct {
	mu       sync.Mutex
	Coils    [65536]bool
	Discrete [65536]bool
	Holding  [65536]uint16
	Input    [65536]uint16

	ln        net.Listener
	wg        sync.WaitGroup
	closed    chan struct{}
	closeOnce sync.Once
}

// Listen starts serving on addr (":0" picks a free port; see Addr).
func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.closed = make(chan struct{})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.serve(c)
			}()
		}
	}()
	return nil
}

// Addr is the address the server listens on.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops the server and waits for its connections to end.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		close(s.closed)
		err = s.ln.Close()
		s.wg.Wait()
	})
	return err
}

// Update runs fn with the points locked, to change values safely.
func (s *Server) Update(fn func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	go func() {
		<-s.closed
		c.Close()
	}()
	for {
		tid, unit, pdu, err := readADU(c)
		if err != nil {
			return
		}
		out := s.handle(pdu)
		adu := make([]byte, 7, 7+len(out))
		binary.BigEndian.PutUint16(adu[0:], tid)
		binary.BigEndian.PutUint16(adu[4:], uint16(1+len(out)))
		adu[6] = unit
		if _, err := c.Write(append(adu, out...)); err != nil {
			return
		}
	}
}

var errAddr = errors.New("address")

func (s *Server) handle(pdu []byte) []byte {
	fn := pdu[0]
	data := pdu[1:]
	fail := func(code byte) []byte { return []byte{fn | 0x80, code} }
	arg := func(i int) (uint16, bool) {
		if len(data) < 2*i+2 {
			return 0, false
		}
		return binary.BigEndian.Uint16(data[2*i:]), true
	}
	addr, ok1 := arg(0)
	val, ok2 := arg(1)
	if !ok1 || !ok2 {
		return fail(3)
	}
	in := func(n int) bool { return int(addr)+n <= 65536 }
	s.mu.Lock()
	defer s.mu.Unlock()
	switch fn {
	case ReadCoils, ReadDiscreteInputs:
		if val == 0 || val > MaxReadBits {
			return fail(3)
		}
		if !in(int(val)) {
			return fail(2)
		}
		src := &s.Coils
		if fn == ReadDiscreteInputs {
			src = &s.Discrete
		}
		n := (int(val) + 7) / 8
		out := make([]byte, 2+n)
		out[0], out[1] = fn, byte(n)
		for i := 0; i < int(val); i++ {
			if src[int(addr)+i] {
				out[2+i/8] |= 1 << (i % 8)
			}
		}
		return out
	case ReadHoldingRegisters, ReadInputRegisters:
		if val == 0 || val > MaxReadRegisters {
			return fail(3)
		}
		if !in(int(val)) {
			return fail(2)
		}
		src := &s.Holding
		if fn == ReadInputRegisters {
			src = &s.Input
		}
		out := []byte{fn, byte(2 * val)}
		for i := 0; i < int(val); i++ {
			out = binary.BigEndian.AppendUint16(out, src[int(addr)+i])
		}
		return out
	case WriteSingleCoil:
		if val != 0 && val != 0xFF00 {
			return fail(3)
		}
		s.Coils[addr] = val == 0xFF00
		return pdu[:5]
	case WriteSingleRegister:
		s.Holding[addr] = val
		return pdu[:5]
	case WriteMultipleRegisters:
		if val == 0 || val > MaxWriteRegs || len(data) != 5+2*int(val) || int(data[4]) != 2*int(val) {
			return fail(3)
		}
		if !in(int(val)) {
			return fail(2)
		}
		for i := 0; i < int(val); i++ {
			s.Holding[int(addr)+i] = binary.BigEndian.Uint16(data[5+2*i:])
		}
		return pdu[:5]
	}
	return fail(1)
}
