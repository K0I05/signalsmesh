// Package modbus is a small Modbus TCP client and in-memory server.
//
// It covers the function codes field gear actually uses: read coils (1),
// read discrete inputs (2), read holding registers (3), read input
// registers (4), write single coil (5), write single register (6) and write
// multiple registers (16). Written from the public Modbus Application
// Protocol and Modbus TCP specifications.
package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Function codes.
const (
	ReadCoils              = 1
	ReadDiscreteInputs     = 2
	ReadHoldingRegisters   = 3
	ReadInputRegisters     = 4
	WriteSingleCoil        = 5
	WriteSingleRegister    = 6
	WriteMultipleRegisters = 16
)

// Limits from the specification.
const (
	MaxReadBits      = 2000
	MaxReadRegisters = 125
	MaxWriteRegs     = 123
	maxADU           = 260
)

// Exception is a Modbus exception response.
type Exception struct {
	Function byte
	Code     byte
}

func (e *Exception) Error() string {
	names := map[byte]string{1: "illegal function", 2: "illegal data address", 3: "illegal data value",
		4: "server device failure", 6: "server device busy", 10: "gateway path unavailable",
		11: "gateway target failed to respond"}
	name := names[e.Code]
	if name == "" {
		name = "exception"
	}
	return fmt.Sprintf("modbus: function %d: %s (code %d)", e.Function, name, e.Code)
}

// Client talks to one Modbus TCP endpoint. It reconnects after an error and
// is safe for concurrent use; requests are sent one at a time.
type Client struct {
	Addr    string
	Timeout time.Duration

	mu   sync.Mutex
	conn net.Conn
	tid  uint16
}

// NewClient returns a client for addr (host:port, port 502 if left out).
func NewClient(addr string) *Client {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "502")
	}
	return &Client{Addr: addr, Timeout: 3 * time.Second}
}

// Close drops the connection.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}

// ReadRegisters reads qty holding (fn 3) or input (fn 4) registers.
func (c *Client) ReadRegisters(unit byte, fn byte, addr, qty uint16) ([]uint16, error) {
	if fn != ReadHoldingRegisters && fn != ReadInputRegisters {
		return nil, fmt.Errorf("modbus: function %d does not read registers", fn)
	}
	if qty == 0 || qty > MaxReadRegisters {
		return nil, fmt.Errorf("modbus: read 1 to %d registers", MaxReadRegisters)
	}
	resp, err := c.do(unit, fn, u16s(addr, qty))
	if err != nil {
		return nil, err
	}
	if len(resp) < 1 || int(resp[0]) != int(qty)*2 || len(resp) != 1+int(qty)*2 {
		return nil, errors.New("modbus: malformed register response")
	}
	out := make([]uint16, qty)
	for i := range out {
		out[i] = binary.BigEndian.Uint16(resp[1+2*i:])
	}
	return out, nil
}

// ReadBits reads qty coils (fn 1) or discrete inputs (fn 2).
func (c *Client) ReadBits(unit byte, fn byte, addr, qty uint16) ([]bool, error) {
	if fn != ReadCoils && fn != ReadDiscreteInputs {
		return nil, fmt.Errorf("modbus: function %d does not read bits", fn)
	}
	if qty == 0 || qty > MaxReadBits {
		return nil, fmt.Errorf("modbus: read 1 to %d bits", MaxReadBits)
	}
	resp, err := c.do(unit, fn, u16s(addr, qty))
	if err != nil {
		return nil, err
	}
	n := (int(qty) + 7) / 8
	if len(resp) != 1+n || int(resp[0]) != n {
		return nil, errors.New("modbus: malformed bit response")
	}
	out := make([]bool, qty)
	for i := range out {
		out[i] = resp[1+i/8]&(1<<(i%8)) != 0
	}
	return out, nil
}

// WriteCoil sets one coil.
func (c *Client) WriteCoil(unit byte, addr uint16, on bool) error {
	v := uint16(0)
	if on {
		v = 0xFF00
	}
	_, err := c.do(unit, WriteSingleCoil, u16s(addr, v))
	return err
}

// WriteRegisters writes one register with fn 6, or several with fn 16.
func (c *Client) WriteRegisters(unit byte, addr uint16, values []uint16) error {
	switch {
	case len(values) == 0 || len(values) > MaxWriteRegs:
		return fmt.Errorf("modbus: write 1 to %d registers", MaxWriteRegs)
	case len(values) == 1:
		_, err := c.do(unit, WriteSingleRegister, u16s(addr, values[0]))
		return err
	}
	req := u16s(addr, uint16(len(values)))
	req = append(req, byte(2*len(values)))
	req = append(req, u16s(values...)...)
	_, err := c.do(unit, WriteMultipleRegisters, req)
	return err
}

func u16s(vs ...uint16) []byte {
	b := make([]byte, 2*len(vs))
	for i, v := range vs {
		binary.BigEndian.PutUint16(b[2*i:], v)
	}
	return b
}

// do sends one request PDU and returns the response data (after the
// function code). A transport error drops the connection so the next call
// reconnects.
func (c *Client) do(unit, fn byte, data []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	resp, err := c.roundTrip(unit, fn, data)
	var ex *Exception
	if err != nil && !errors.As(err, &ex) && c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
	return resp, err
}

func (c *Client) roundTrip(unit, fn byte, data []byte) ([]byte, error) {
	if c.conn == nil {
		conn, err := net.DialTimeout("tcp", c.Addr, c.Timeout)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	c.tid++
	adu := make([]byte, 7, 8+len(data))
	binary.BigEndian.PutUint16(adu[0:], c.tid)
	binary.BigEndian.PutUint16(adu[4:], uint16(2+len(data)))
	adu[6] = unit
	adu = append(adu, fn)
	adu = append(adu, data...)
	if err := c.conn.SetDeadline(time.Now().Add(c.Timeout)); err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(adu); err != nil {
		return nil, err
	}
	for {
		tid, gotUnit, pdu, err := readADU(c.conn)
		if err != nil {
			return nil, err
		}
		if tid != c.tid {
			continue // a late answer to an earlier, timed-out request
		}
		if gotUnit != unit || len(pdu) < 1 {
			return nil, errors.New("modbus: response from the wrong unit")
		}
		if pdu[0] == fn|0x80 {
			if len(pdu) < 2 {
				return nil, errors.New("modbus: malformed exception")
			}
			return nil, &Exception{Function: fn, Code: pdu[1]}
		}
		if pdu[0] != fn {
			return nil, fmt.Errorf("modbus: response for function %d, asked %d", pdu[0], fn)
		}
		return pdu[1:], nil
	}
}

// readADU reads one Modbus TCP frame.
func readADU(r io.Reader) (tid uint16, unit byte, pdu []byte, err error) {
	var h [7]byte
	if _, err = io.ReadFull(r, h[:]); err != nil {
		return
	}
	if binary.BigEndian.Uint16(h[2:]) != 0 {
		err = errors.New("modbus: not a Modbus frame")
		return
	}
	n := int(binary.BigEndian.Uint16(h[4:]))
	if n < 2 || n+6 > maxADU {
		err = errors.New("modbus: bad frame length")
		return
	}
	pdu = make([]byte, n-1)
	if _, err = io.ReadFull(r, pdu); err != nil {
		return
	}
	return binary.BigEndian.Uint16(h[0:]), h[6], pdu, nil
}
