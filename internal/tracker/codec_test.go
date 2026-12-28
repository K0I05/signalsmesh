package tracker

import (
	"encoding/binary"
	"encoding/hex"
	"maps"
	"reflect"
	"testing"
	"time"
)

// Two packets as trackers send them. Their checksums are the makers' own.
const (
	of8  = "000000000000003608010000016B40D8EA30010000000000000000000000000000000105021503010101425E0F01F10000601A014E0000000000000000010000C7CF"
	of8E = "000000000000004A8E010000016B412CEE000100000000000000000000000000000000010005000100010100010011001D00010010015E2C880002000B000000003544C87A000E000000001DD7E06A00000100002994"
)

func dataOf(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	n := int(binary.BigEndian.Uint32(b[4:]))
	if len(b) != 12+n || uint32(checksum(b[8:8+n])) != binary.BigEndian.Uint32(b[8+n:]) {
		t.Fatal("length or checksum")
	}
	return b[8 : 8+n]
}

func TestDecode(t *testing.T) {
	got, err := Decode(dataOf(t, of8))
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	want := map[uint16]Value{21: {3, 1}, 1: {1, 1}, 66: {24079, 2}, 241: {24602, 4}, 78: {0, 8}}
	if at := time.Date(2019, 6, 10, 10, 4, 46, 0, time.UTC); !got[0].Time.Equal(at) || got[0].Fixed() || !maps.Equal(got[0].Values, want) {
		t.Fatal(got)
	}
	got, err = Decode(dataOf(t, of8E))
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	want = map[uint16]Value{1: {1, 1}, 17: {29, 2}, 16: {22949000, 4}, 11: {893700218, 8}, 14: {500686954, 8}}
	if !maps.Equal(got[0].Values, want) {
		t.Fatal(got)
	}
}

func TestPacket(t *testing.T) {
	in := []Record{
		{Time: time.UnixMilli(1798491600123).UTC(), Lat: 44.6488, Lon: -63.5752, Altitude: -3, Heading: 271, Satellites: 11, Speed: 47,
			Values: map[uint16]Value{239: {1, 1}, 9: {1250, 2}, 72: {uint64(uint32(0xFFFFFFCE)), 4}, 11: {9, 8}}},
		{Time: time.UnixMilli(1798491605123).UTC(), Lat: -33.86, Lon: 151.2, Satellites: 5, Values: map[uint16]Value{}},
	}
	p := Packet(in)
	out, err := Decode(dataOf(t, hex.EncodeToString(p)))
	if err != nil || !reflect.DeepEqual(in, out) {
		t.Fatal(out, err)
	}
	if v := out[0].Values[72].Signed(); v != -50 {
		t.Fatal(v)
	}
	if !out[0].Fixed() || out[0].Values[9].Unsigned() != 1250 {
		t.Fatal(out[0])
	}
}

func TestDecodeBroken(t *testing.T) {
	for _, s := range []string{of8, of8E} {
		data := dataOf(t, s)
		for n := range data {
			if _, err := Decode(data[:n]); err == nil {
				t.Fatalf("%d of %d bytes are taken for a packet", n, len(data))
			}
		}
		if _, err := Decode(append(data[:len(data):len(data)], 0)); err == nil {
			t.Fatal("a byte too many")
		}
	}
	if _, err := Decode([]byte{0x0C, 1}); err == nil {
		t.Fatal("codec 12")
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range []string{of8, of8E} {
		b, _ := hex.DecodeString(s)
		f.Add(b[8 : len(b)-4])
	}
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = Decode(b) })
}
