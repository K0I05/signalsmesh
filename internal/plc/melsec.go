package plc

import (
	"encoding/binary"
	"errors"
	"io"
)

// The MELSEC communication protocol (MC protocol) with binary 3E frames over
// TCP. SLMP uses the same frames.

const (
	melsecRead  = 0x0401
	melsecWrite = 0x1401
	melsecMost  = 960 // words in one request
)

type melsecClient struct{ link }

func (c *melsecClient) connect() error { return c.open(func() error { return nil }) }
func (c *melsecClient) most() int      { return melsecMost }

// readMelsec reads a frame that starts with want and returns what follows the
// length.
func readMelsec(r io.Reader, want byte) ([]byte, error) {
	var h [9]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(h[7:]))
	if h[0] != want || h[1] != 0 || n < 2 || n > 8192 {
		return nil, errors.New("melsec: not a binary 3E frame; the port must be set to binary")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func (c *melsecClient) do(command, sub uint16, a *area, number, n int, data []byte) ([]byte, error) {
	body := binary.LittleEndian.AppendUint16(nil, uint16(max(1, c.timeout.Milliseconds()/250))) // how long the PLC may take
	body = binary.LittleEndian.AppendUint16(body, command)
	body = binary.LittleEndian.AppendUint16(body, sub)
	body = append(body, byte(number), byte(number>>8), byte(number>>16), a.code)
	body = binary.LittleEndian.AppendUint16(body, uint16(n))
	body = append(body, data...)
	req := []byte{0x50, 0, 0, 0xFF, 0xFF, 0x03, 0} // the CPU of the station we are connected to
	req = binary.LittleEndian.AppendUint16(req, uint16(len(body)))
	b, err := c.exchange(append(req, body...), func(r io.Reader) ([]byte, error) { return readMelsec(r, 0xD0) })
	if err != nil {
		return nil, err
	}
	switch code := binary.LittleEndian.Uint16(b); code {
	case 0:
		return b[2:], nil
	case 0xC056, 0x4031:
		return nil, refuse("the PLC has no such address (error %04x)", code)
	case 0xC055, 0x0055:
		return nil, refuse("the PLC does not allow writing while it runs (error %04x)", code)
	default:
		return nil, refuse("the PLC refused the request (error %04x)", code)
	}
}

// number is how the PLC counts: by bit in areas of bits.
func (a *area) number(start int) int {
	if a.bits {
		return 16 * start
	}
	return start
}

func (c *melsecClient) read(a *area, _, start, n int) ([]byte, error) {
	return c.do(melsecRead, 0, a, a.number(start), n, nil)
}

func (c *melsecClient) write(t *Tag, raw []byte) error {
	_, err := c.do(melsecWrite, 0, t.area, t.start, t.units, raw)
	return err
}

func (c *melsecClient) writeBit(t *Tag, on bool) error {
	_, err := c.do(melsecWrite, 1, t.area, t.area.number(t.start)+t.bit, 1, []byte{oneOrZero(on) << 4})
	return err
}
