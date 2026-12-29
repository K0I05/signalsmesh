package dnp3

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

var le = binary.LittleEndian

// The functions of the data link layer that a TCP connection needs. With the
// bit primary they ask, without it they answer.
const (
	fromMaster = 0x80
	primary    = 0x40

	linkReset     = 0
	linkTest      = 2
	linkConfirmed = 3 // data that wants an acknowledgement
	linkData      = 4
	linkStatus    = 9 // is anybody there

	linkAck  = 0
	linkHere = 11 // the answer to linkStatus
)

var crcTable = func() (t [256]uint16) {
	for i := range t {
		c := uint16(i)
		for range 8 {
			if c&1 == 1 {
				c = c>>1 ^ 0xA6BC
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

func crc(b []byte) uint16 {
	c := uint16(0)
	for _, x := range b {
		c = c>>8 ^ crcTable[byte(c)^x]
	}
	return ^c
}

type frame struct {
	control  byte
	to, from uint16
	data     []byte // up to 250 bytes
}

func (f frame) encode() []byte {
	b := []byte{0x05, 0x64, byte(5 + len(f.data)), f.control}
	b = le.AppendUint16(b, f.to)
	b = le.AppendUint16(b, f.from)
	b = le.AppendUint16(b, crc(b))
	for rest := f.data; len(rest) > 0; {
		n := min(16, len(rest))
		b = append(b, rest[:n]...)
		b = le.AppendUint16(b, crc(rest[:n]))
		rest = rest[n:]
	}
	return b
}

// readFrame reads the next good frame. What is damaged or in between is
// skipped; the request then times out.
func readFrame(r *bufio.Reader) (frame, error) {
	for {
		head, err := r.Peek(10)
		if err != nil {
			if errors.Is(err, io.EOF) && len(head) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return frame{}, err
		}
		if head[0] != 0x05 || head[1] != 0x64 || head[2] < 5 || le.Uint16(head[8:]) != crc(head[:8]) {
			r.Discard(1)
			continue
		}
		f := frame{control: head[3], to: le.Uint16(head[4:]), from: le.Uint16(head[6:])}
		left := int(head[2]) - 5
		r.Discard(10)
		good := true
		for left > 0 {
			n := min(16, left)
			block := make([]byte, n+2)
			if _, err := io.ReadFull(r, block); err != nil {
				return frame{}, err
			}
			good = good && le.Uint16(block[n:]) == crc(block[:n])
			f.data = append(f.data, block[:n]...)
			left -= n
		}
		if good {
			return f, nil
		}
	}
}

const maxFragment = 1 << 16 // far more than the 2048 bytes that are usual

// assembler puts fragments together from the segments in frames.
type assembler struct {
	buf  []byte
	next byte
	open bool
}

// add returns a fragment when its last segment has come.
func (a *assembler) add(segment []byte) []byte {
	if len(segment) == 0 {
		return nil
	}
	last, first, seq := segment[0]&0x80 != 0, segment[0]&0x40 != 0, segment[0]&0x3F
	if first {
		a.buf, a.open = nil, true
	} else if !a.open || seq != a.next || len(a.buf) > maxFragment {
		a.open = false
		return nil
	}
	a.next = (seq + 1) & 0x3F
	a.buf = append(a.buf, segment[1:]...)
	if !last {
		return nil
	}
	a.open = false
	return a.buf
}
