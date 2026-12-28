package plc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// FINS over TCP, as Omron's CS, CJ and CP series speak it on port 9600.

const (
	finsRead  = 0x0101
	finsWrite = 0x0102
	finsMost  = 500 // words in one request; some units take 999
)

type finsClient struct {
	link
	us, plc byte // node numbers that the PLC gave out
	sid     byte
}

func (c *finsClient) connect() error { return c.open(c.hello) }
func (c *finsClient) most() int      { return finsMost }

func finsFrame(command uint32, body []byte) []byte {
	b := append([]byte("FINS"), 0, 0, 0, 0)
	binary.BigEndian.PutUint32(b[4:], uint32(8+len(body)))
	b = binary.BigEndian.AppendUint32(b, command)
	return append(append(b, 0, 0, 0, 0), body...)
}

// readFINS reads a frame with that command.
func readFINS(r io.Reader, command uint32) ([]byte, error) {
	var h [16]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[4:])
	if string(h[:4]) != "FINS" || n < 8 || n > 8192 {
		return nil, errors.New("fins: not a FINS/TCP frame")
	}
	b := make([]byte, n-8)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if code := binary.BigEndian.Uint32(h[12:]); code != 0 {
		if code == 0x20 {
			return nil, errors.New("fins: all connections of the PLC are in use")
		}
		return nil, fmt.Errorf("fins: the PLC refused the connection (error %d)", code)
	}
	if got := binary.BigEndian.Uint32(h[8:]); got != command {
		return nil, fmt.Errorf("fins: unexpected frame %d", got)
	}
	return b, nil
}

func (c *finsClient) hello() error {
	b, err := c.exchange(finsFrame(0, make([]byte, 4)), func(r io.Reader) ([]byte, error) { return readFINS(r, 1) })
	if err != nil {
		return err
	}
	if len(b) < 8 {
		return errors.New("fins: malformed answer")
	}
	c.us, c.plc = b[3], b[7]
	return nil
}

func (c *finsClient) do(command uint16, code byte, word, bit, n int, data []byte) ([]byte, error) {
	c.sid++
	req := []byte{0x80, 0, 2, 0, c.plc, 0, 0, c.us, 0, c.sid, byte(command >> 8), byte(command),
		code, byte(word >> 8), byte(word), byte(bit), byte(n >> 8), byte(n)}
	b, err := c.exchange(finsFrame(2, append(req, data...)), func(r io.Reader) ([]byte, error) { return readFINS(r, 2) })
	if err != nil {
		return nil, err
	}
	if len(b) < 14 || b[9] != c.sid || binary.BigEndian.Uint16(b[10:]) != command {
		c.drop()
		return nil, errors.New("fins: malformed answer")
	}
	// Two bits of the end code only say that the PLC has an error of its own.
	switch end := binary.BigEndian.Uint16(b[12:]) &^ 0x00C0; end {
	case 0:
		return b[14:], nil
	case 0x1101, 0x1103, 0x1104:
		return nil, refuse("the PLC has no such address (error %04x)", end)
	case 0x2102, 0x2108:
		return nil, refuse("the PLC does not allow writing there (error %04x)", end)
	default:
		return nil, refuse("the PLC refused the request (error %04x)", end)
	}
}

func (c *finsClient) read(a *area, _, start, n int) ([]byte, error) {
	return c.do(finsRead, a.code, start, 0, n, nil)
}

func (c *finsClient) write(t *Tag, raw []byte) error {
	_, err := c.do(finsWrite, t.area.code, t.start, 0, t.units, raw)
	return err
}

func (c *finsClient) writeBit(t *Tag, on bool) error {
	_, err := c.do(finsWrite, t.area.bitCode, t.start, t.bit, 1, []byte{oneOrZero(on)})
	return err
}
