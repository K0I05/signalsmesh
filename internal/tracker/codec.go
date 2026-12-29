// Package tracker receives from GPS trackers of vehicles that speak the
// Teltonika protocol, Codec 8 and Codec 8 Extended, over TCP.
// https://wiki.teltonika-gps.com/view/Teltonika_Data_Sending_Protocols
package tracker

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	codec8  = 0x08
	codec8E = 0x8E
	// MaxPacket is more than any tracker sends at once, in bytes.
	MaxPacket = 64 << 10
)

// Record is what a tracker knew at one time.
type Record struct {
	Time       time.Time
	Lat, Lon   float64
	Altitude   int
	Heading    int // degrees from north
	Satellites int // 0: the position is not known, or an old one
	Speed      int // km/h
	Values     map[uint16]Value
}

// Fixed reports whether the record tells where the tracker is.
func (r Record) Fixed() bool {
	return r.Satellites > 0 && (r.Lat != 0 || r.Lon != 0) && math.Abs(r.Lat) <= 90 && math.Abs(r.Lon) <= 180
}

// Value is a number with an ID that says what it is. Size is 1, 2, 4 or 8
// bytes.
type Value struct {
	Raw  uint64
	Size int
}

// Unsigned returns the value of an ID that can't be below zero.
func (v Value) Unsigned() float64 { return float64(v.Raw) }

// Signed returns the value of one that can.
func (v Value) Signed() float64 {
	shift := 64 - 8*v.Size
	return float64(int64(v.Raw<<shift) >> shift)
}

// checksum is CRC-16/ARC, which Teltonika calls CRC-16/IBM.
func checksum(b []byte) uint16 {
	var crc uint16
	for _, x := range b {
		crc ^= uint16(x)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

var errShort = errors.New("the packet ends too early")

// reader takes numbers off a packet. After its end it returns zeros and
// keeps the error.
type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil || n > len(r.b) {
		r.err = errShort
		return make([]byte, min(n, 8))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) uint(size int) uint64 {
	var v uint64
	for _, x := range r.take(size) {
		v = v<<8 | uint64(x)
	}
	return v
}

// Decode reads the data of a packet, from the codec ID to the second number
// of records.
func Decode(data []byte) ([]Record, error) {
	r := &reader{b: data}
	id := 1 // the size of IDs and counts
	switch codec := r.uint(1); codec {
	case codec8:
	case codec8E:
		id = 2
	default:
		return nil, fmt.Errorf("codec %#x is not supported; set the tracker to Codec 8 or Codec 8 Extended", codec)
	}
	n := int(r.uint(1))
	out := make([]Record, 0, n)
	for range n {
		var x Record
		ms := r.uint(8)
		r.uint(1) // priority
		if ms < math.MaxInt64 {
			x.Time = time.UnixMilli(int64(ms)).UTC()
		}
		x.Lon = float64(int32(r.uint(4))) / 1e7
		x.Lat = float64(int32(r.uint(4))) / 1e7
		x.Altitude = int(int16(r.uint(2)))
		x.Heading = int(r.uint(2))
		x.Satellites = int(r.uint(1))
		x.Speed = int(r.uint(2))
		r.uint(id) // what made it send
		r.uint(id) // how many values follow
		x.Values = map[uint16]Value{}
		for _, size := range []int{1, 2, 4, 8} {
			for range r.uint(id) {
				k := uint16(r.uint(id))
				x.Values[k] = Value{Raw: r.uint(size), Size: size}
				if r.err != nil {
					return nil, r.err
				}
			}
		}
		if codec := data[0]; codec == codec8E {
			for range r.uint(id) { // of any length: names, beacons
				r.uint(id)
				r.take(int(r.uint(2)))
				if r.err != nil {
					return nil, r.err
				}
			}
		}
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, x)
	}
	if again := int(r.uint(1)); r.err != nil {
		return nil, r.err
	} else if again != n || len(r.b) > 0 {
		return nil, errors.New("the packet does not hold as many records as it says")
	}
	return out, nil
}

// Packet makes what a tracker sends, in Codec 8 Extended. At most 255
// records fit.
func Packet(records []Record) []byte {
	be := binary.BigEndian
	data := []byte{codec8E, byte(len(records))}
	for _, x := range records {
		data = be.AppendUint64(data, uint64(x.Time.UnixMilli()))
		data = append(data, 0)
		data = be.AppendUint32(data, uint32(int32(math.Round(x.Lon*1e7))))
		data = be.AppendUint32(data, uint32(int32(math.Round(x.Lat*1e7))))
		data = be.AppendUint16(data, uint16(int16(x.Altitude)))
		data = be.AppendUint16(data, uint16(x.Heading))
		data = append(data, byte(x.Satellites))
		data = be.AppendUint16(data, uint16(x.Speed))
		data = be.AppendUint16(data, 0)
		data = be.AppendUint16(data, uint16(len(x.Values)))
		ids := make([]uint16, 0, len(x.Values))
		for id := range x.Values {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, size := range []int{1, 2, 4, 8} {
			at := len(data)
			data = append(data, 0, 0)
			n := uint16(0)
			for _, id := range ids {
				if v := x.Values[id]; v.Size == size {
					data = be.AppendUint16(data, id)
					data = append(data, be.AppendUint64(nil, v.Raw)[8-size:]...)
					n++
				}
			}
			be.PutUint16(data[at:], n)
		}
		data = append(data, 0, 0)
	}
	data = append(data, byte(len(records)))
	out := be.AppendUint32(make([]byte, 4), uint32(len(data)))
	out = append(out, data...)
	return be.AppendUint32(out, uint32(checksum(data)))
}

// Hello is what a tracker says first: its IMEI.
func Hello(imei string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(imei))), imei...)
}
