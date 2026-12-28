package plc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The S7 protocol: jobs and answers in ISO transport frames (RFC 1006 and
// COTP) on port 102. It is what PUT and GET use between Siemens CPUs.

const (
	s7Read  = 0x04
	s7Write = 0x05
	s7Setup = 0xF0

	s7Job    = 1
	s7Answer = 3
)

type s7Client struct {
	link
	rack, slot int
	pdu        int // the longest message both sides take
	ref        uint16
}

func (c *s7Client) connect() error { return c.open(c.hello) }
func (c *s7Client) most() int      { return c.pdu - 18 }

func (c *s7Client) hello() error {
	// Ask for a connection to the CPU in that rack and slot.
	cr := []byte{17, 0xE0, 0, 0, 0, 1, 0, 0xC0, 1, 10, 0xC1, 2, 1, 0, 0xC2, 2, 1, byte(c.rack<<5 | c.slot)}
	b, err := c.exchange(tpkt(cr), readTPKT)
	if err != nil {
		return fmt.Errorf("the PLC did not accept the connection; check the rack and slot: %w", err)
	}
	if len(b) < 2 || b[1]&0xF0 != 0xD0 {
		return errors.New("the PLC did not accept the connection; check the rack and slot")
	}
	c.pdu = 480
	p, _, err := c.job([]byte{s7Setup, 0, 0, 1, 0, 1, 480 >> 8, 480 & 0xFF}, nil)
	if err != nil {
		return err
	}
	if len(p) < 8 {
		return errors.New("s7: malformed answer")
	}
	// The PLC may only lower it. Nothing useful fits less than 64 bytes.
	if c.pdu = min(480, int(binary.BigEndian.Uint16(p[6:]))); c.pdu < 64 {
		return errors.New("s7: malformed answer")
	}
	return nil
}

func tpkt(b []byte) []byte {
	return append([]byte{3, 0, byte((len(b) + 4) >> 8), byte(len(b) + 4)}, b...)
}

// readTPKT reads one ISO transport frame.
func readTPKT(r io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(h[2:]))
	if h[0] != 3 || n < 7 || n > 8192 {
		return nil, errors.New("s7: not an ISO transport frame")
	}
	b := make([]byte, n-4)
	_, err := io.ReadFull(r, b)
	return b, err
}

// readS7 reads one S7 message, which may come in several frames.
func readS7(r io.Reader) ([]byte, error) {
	var out []byte
	for len(out) < 1<<16 {
		b, err := readTPKT(r)
		if err != nil {
			return nil, err
		}
		if b[0] != 2 || b[1] != 0xF0 {
			return nil, errors.New("s7: the PLC ended the connection")
		}
		if out = append(out, b[3:]...); b[2]&0x80 != 0 {
			return out, nil
		}
	}
	return nil, errors.New("s7: message too long")
}

// job sends a request and returns the parameters and data of the answer.
func (c *s7Client) job(param, data []byte) ([]byte, []byte, error) {
	c.ref++
	req := []byte{2, 0xF0, 0x80, 0x32, s7Job, 0, 0}
	req = binary.BigEndian.AppendUint16(req, c.ref)
	req = binary.BigEndian.AppendUint16(req, uint16(len(param)))
	req = binary.BigEndian.AppendUint16(req, uint16(len(data)))
	req = append(append(req, param...), data...)
	b, err := c.exchange(tpkt(req), readS7)
	if err != nil {
		return nil, nil, err
	}
	bad := func() ([]byte, []byte, error) {
		c.drop()
		return nil, nil, errors.New("s7: malformed answer")
	}
	if len(b) < 12 || b[0] != 0x32 || b[1] != 2 && b[1] != s7Answer || binary.BigEndian.Uint16(b[4:]) != c.ref {
		return bad()
	}
	if class, code := b[10], b[11]; class != 0 {
		if class == 0x81 && code == 0x04 {
			return nil, nil, refuse("the PLC does not allow it: permit PUT/GET communication in its protection settings (error 8104)")
		}
		return nil, nil, refuse("the PLC refused the request (error %02x%02x)", class, code)
	}
	n, m := int(binary.BigEndian.Uint16(b[6:])), int(binary.BigEndian.Uint16(b[8:]))
	if len(b) < 12+n+m || n == 0 || b[12] != param[0] {
		return bad()
	}
	return b[12 : 12+n], b[12+n : 12+n+m], nil
}

// s7Item names memory: size 1 is a bit, 2 bytes. at counts bits.
func s7Item(size byte, n int, a *area, db, at int) []byte {
	return []byte{0x12, 10, 0x10, size, byte(n >> 8), byte(n), byte(db >> 8), byte(db), a.code, byte(at >> 16), byte(at >> 8), byte(at)}
}

func s7Refusal(code byte) error {
	switch code {
	case 0x03:
		return refuse("the PLC does not allow access to it")
	case 0x05:
		return refuse("the PLC has no such address")
	case 0x0A:
		return refuse("the PLC has no such block, or it has \"optimized block access\", which must be off")
	}
	return refuse("the PLC refused it (code %02x)", code)
}

func (c *s7Client) read(a *area, db, start, n int) ([]byte, error) {
	_, d, err := c.job(append([]byte{s7Read, 1}, s7Item(2, n, a, db, start*8)...), nil)
	if err != nil {
		return nil, err
	}
	if len(d) > 0 && d[0] != 0xFF {
		return nil, s7Refusal(d[0])
	}
	if len(d) < 4 {
		return nil, refuse("s7: malformed answer")
	}
	size := int(binary.BigEndian.Uint16(d[2:]))
	if d[1] >= 3 && d[1] <= 5 { // counted in bits
		size = (size + 7) / 8
	}
	if len(d) < 4+size {
		return nil, refuse("s7: malformed answer")
	}
	return d[4 : 4+size], nil
}

func (c *s7Client) put(item, data []byte) error {
	_, d, err := c.job(append([]byte{s7Write, 1}, item...), data)
	if err != nil {
		return err
	}
	if len(d) < 1 {
		return refuse("the PLC did not say whether it took the value")
	}
	if d[0] != 0xFF {
		return s7Refusal(d[0])
	}
	return nil
}

func (c *s7Client) write(t *Tag, raw []byte) error {
	return c.put(s7Item(2, len(raw), t.area, t.db, t.start*8), append([]byte{0, 4, 0, byte(8 * len(raw))}, raw...))
}

func (c *s7Client) writeBit(t *Tag, on bool) error {
	return c.put(s7Item(1, 1, t.area, t.db, t.start*8+t.bit), []byte{0, 3, 0, 1, oneOrZero(on)})
}

func oneOrZero(on bool) byte {
	if on {
		return 1
	}
	return 0
}
