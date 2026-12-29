package geomet_test

import (
	"encoding/binary"
	"testing"

	"github.com/K0I05/signalsmesh/internal/geomet"
)

// strips makes a map of 2 by 3 values in two strips of two rows, the last
// one with a row too many, as the service does where all values are the same.
func strips(last uint16) []byte {
	le := binary.LittleEndian
	b := []byte("II*\x00\x08\x00\x00\x00")
	type entry struct {
		tag, kind uint16
		count     uint32
		value     uint32
	}
	const data = 8 + 2 + 10*12
	entries := []entry{{256, 3, 1, 2}, {257, 3, 1, 3}, {258, 3, 1, 32}, {259, 3, 1, 1}, {273, 3, 2, data + (data+16)<<16}, {277, 3, 1, 1},
		{279, 3, 2, 16 + uint32(last)<<16}, {339, 3, 1, 3}, {33550, 12, 3, data + 32}, {33922, 12, 6, data + 56}}
	b = le.AppendUint16(b, uint16(len(entries)))
	for _, e := range entries {
		b = le.AppendUint16(b, e.tag)
		b = le.AppendUint16(b, e.kind)
		b = le.AppendUint32(b, e.count)
		b = le.AppendUint32(b, e.value)
	}
	b = append(b, make([]byte, 32)...)
	for _, v := range []uint64{0x3ff0000000000000, 0x3ff0000000000000, 0, 0, 0, 0, 0, 0, 0} {
		b = le.AppendUint64(b, v)
	}
	return b
}

func TestPaddedStrips(t *testing.T) {
	for last, good := range map[uint16]bool{8: true, 16: true, 4: false} {
		if _, err := geomet.ParseTIFF(strips(last)); (err == nil) != good {
			t.Errorf("a last strip of %d bytes: %v", last, err)
		}
	}
}
