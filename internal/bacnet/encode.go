// Package bacnet is a small BACnet/IP client (and a test server) written
// from the public protocol description in ANSI/ASHRAE 135. It covers what an
// edge node needs: Who-Is discovery, ReadProperty and WriteProperty on
// devices reached directly over UDP or through a BACnet router.
package bacnet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// DefaultPort is the standard BACnet/IP UDP port (0xBAC0).
const DefaultPort = 47808

// Object types an edge node usually reads.
const (
	AnalogInput      = 0
	AnalogOutput     = 1
	AnalogValue      = 2
	BinaryInput      = 3
	BinaryOutput     = 4
	BinaryValue      = 5
	Device           = 8
	MultiStateInput  = 13
	MultiStateOutput = 14
	MultiStateValue  = 19
)

// PresentValue is the property almost every point is read from.
const PresentValue = 85

var typeNames = map[string]uint16{
	"analog-input": AnalogInput, "analog-output": AnalogOutput, "analog-value": AnalogValue,
	"binary-input": BinaryInput, "binary-output": BinaryOutput, "binary-value": BinaryValue,
	"device": Device, "multi-state-input": MultiStateInput, "multi-state-output": MultiStateOutput,
	"multi-state-value": MultiStateValue,
	// short forms seen on point lists
	"ai": AnalogInput, "ao": AnalogOutput, "av": AnalogValue, "bi": BinaryInput, "bo": BinaryOutput,
	"bv": BinaryValue, "msi": MultiStateInput, "mso": MultiStateOutput, "msv": MultiStateValue,
}

var propNames = map[string]uint32{
	"present-value": PresentValue, "object-name": 77, "description": 28, "units": 117,
	"status-flags": 111, "out-of-service": 81, "relinquish-default": 104,
}

// ObjectID names one object in a device.
type ObjectID struct {
	Type     uint16
	Instance uint32
}

func (o ObjectID) String() string {
	for n, t := range typeNames {
		if t == o.Type && len(n) > 3 {
			return fmt.Sprintf("%s:%d", n, o.Instance)
		}
	}
	return fmt.Sprintf("%d:%d", o.Type, o.Instance)
}

// Binary reports whether the object's present value is active/inactive.
func (o ObjectID) Binary() bool {
	return o.Type == BinaryInput || o.Type == BinaryOutput || o.Type == BinaryValue
}

func (o ObjectID) encode() uint32 { return uint32(o.Type)<<22 | o.Instance&0x3FFFFF }

func decodeObjectID(v uint32) ObjectID {
	return ObjectID{Type: uint16(v >> 22), Instance: v & 0x3FFFFF}
}

// ParseObject reads "analog-input:3", "ai:3" or "0:3".
func ParseObject(s string) (ObjectID, error) {
	name, inst, ok := strings.Cut(strings.ToLower(strings.TrimSpace(s)), ":")
	if !ok {
		return ObjectID{}, fmt.Errorf("object %q: want type:instance, like analog-input:1", s)
	}
	t, known := typeNames[name]
	if !known {
		n, err := strconv.ParseUint(name, 10, 10)
		if err != nil {
			return ObjectID{}, fmt.Errorf("object %q: unknown type %q", s, name)
		}
		t = uint16(n)
	}
	i, err := strconv.ParseUint(inst, 10, 32)
	if err != nil || i > 0x3FFFFF {
		return ObjectID{}, fmt.Errorf("object %q: instance must be 0 to 4194303", s)
	}
	return ObjectID{Type: t, Instance: uint32(i)}, nil
}

// ParseProperty reads "present-value" or a property number. Empty means
// present-value.
func ParseProperty(s string) (uint32, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return PresentValue, nil
	}
	if p, ok := propNames[s]; ok {
		return p, nil
	}
	n, err := strconv.ParseUint(s, 10, 22)
	if err != nil {
		return 0, fmt.Errorf("unknown property %q", s)
	}
	return uint32(n), nil
}

// ---- tags ----

const (
	tagNull       = 0
	tagBoolean    = 1
	tagUnsigned   = 2
	tagSigned     = 3
	tagReal       = 4
	tagDouble     = 5
	tagCharString = 7
	tagEnumerated = 9
	tagObjectID   = 12
)

func uintBytes(v uint32) []byte {
	switch {
	case v < 1<<8:
		return []byte{byte(v)}
	case v < 1<<16:
		return []byte{byte(v >> 8), byte(v)}
	case v < 1<<24:
		return []byte{byte(v >> 16), byte(v >> 8), byte(v)}
	}
	return binary.BigEndian.AppendUint32(nil, v)
}

func appendTag(b []byte, num byte, context bool, data []byte) []byte {
	t := num << 4
	if context {
		t |= 0x08
	}
	if len(data) <= 4 {
		b = append(b, t|byte(len(data)))
	} else {
		b = append(b, t|5, byte(len(data))) // values here are short
	}
	return append(b, data...)
}

func appendContextUint(b []byte, num byte, v uint32) []byte {
	return appendTag(b, num, true, uintBytes(v))
}

func appendContextObject(b []byte, num byte, o ObjectID) []byte {
	return appendTag(b, num, true, binary.BigEndian.AppendUint32(nil, o.encode()))
}

func opening(num byte) byte { return num<<4 | 0x0E }
func closing(num byte) byte { return num<<4 | 0x0F }

// appendValue writes v as an application-tagged value. Floats are REAL,
// bools BOOLEAN; binary objects take ENUMERATED 0/1 and multi-state
// objects UNSIGNED, which the caller picks with kind.
func appendValue(b []byte, v any, kind byte) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(b, tagNull<<4), nil
	case bool:
		if kind == tagEnumerated {
			if x {
				return appendTag(b, tagEnumerated, false, []byte{1}), nil
			}
			return appendTag(b, tagEnumerated, false, []byte{0}), nil
		}
		if x {
			return append(b, tagBoolean<<4|1), nil
		}
		return append(b, tagBoolean<<4), nil
	case float64:
		switch kind {
		case tagUnsigned, tagEnumerated:
			if x < 0 || x > math.MaxUint32 || x != math.Trunc(x) {
				return nil, fmt.Errorf("%v is not a whole number from 0 up", x)
			}
			return appendTag(b, kind, false, uintBytes(uint32(x))), nil
		case tagDouble:
			return appendTag(b, tagDouble, false, binary.BigEndian.AppendUint64(nil, math.Float64bits(x))), nil
		}
		return appendTag(b, tagReal, false, binary.BigEndian.AppendUint32(nil, math.Float32bits(float32(x)))), nil
	case string:
		return appendTag(b, tagCharString, false, append([]byte{0}, x...)), nil
	}
	return nil, fmt.Errorf("cannot write a %T", v)
}

// tag is one decoded tag header.
type tag struct {
	num     byte
	context bool
	open    bool
	close   bool
	length  int // or the value, for an application boolean
}

var errShort = errors.New("bacnet: message too short")

func readTag(b []byte) (tag, int, error) {
	if len(b) < 1 {
		return tag{}, 0, errShort
	}
	t := tag{num: b[0] >> 4, context: b[0]&0x08 != 0}
	n := 1
	if t.num == 0x0F {
		if len(b) < 2 {
			return tag{}, 0, errShort
		}
		t.num = b[1]
		n = 2
	}
	lvt := int(b[0] & 0x07)
	switch {
	case t.context && lvt == 6:
		t.open = true
		return t, n, nil
	case t.context && lvt == 7:
		t.close = true
		return t, n, nil
	case lvt == 5:
		if len(b) < n+1 {
			return tag{}, 0, errShort
		}
		l := int(b[n])
		n++
		switch l {
		case 254:
			if len(b) < n+2 {
				return tag{}, 0, errShort
			}
			l = int(binary.BigEndian.Uint16(b[n:]))
			n += 2
		case 255:
			if len(b) < n+4 {
				return tag{}, 0, errShort
			}
			l = int(binary.BigEndian.Uint32(b[n:]))
			n += 4
		}
		lvt = l
	}
	t.length = lvt
	return t, n, nil
}

func beUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// decodeValue reads one application-tagged value. Numbers come back as
// float64, BOOLEAN as bool, text as string.
func decodeValue(b []byte) (any, int, error) {
	t, n, err := readTag(b)
	if err != nil {
		return nil, 0, err
	}
	if t.context || t.open || t.close {
		return nil, 0, errors.New("bacnet: expected an application value")
	}
	if t.num == tagBoolean {
		return t.length != 0, n, nil
	}
	if len(b) < n+t.length {
		return nil, 0, errShort
	}
	d := b[n : n+t.length]
	n += t.length
	switch t.num {
	case tagNull:
		return nil, n, nil
	case tagUnsigned, tagEnumerated:
		if len(d) == 0 || len(d) > 8 {
			return nil, 0, errors.New("bacnet: bad unsigned value")
		}
		return float64(beUint(d)), n, nil
	case tagSigned:
		if len(d) == 0 || len(d) > 8 {
			return nil, 0, errors.New("bacnet: bad signed value")
		}
		v := int64(beUint(d))
		shift := 64 - 8*len(d)
		return float64(v << shift >> shift), n, nil
	case tagReal:
		if len(d) != 4 {
			return nil, 0, errors.New("bacnet: bad real value")
		}
		f := math.Float32frombits(binary.BigEndian.Uint32(d))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, n, nil
		}
		// round through text so 21.7 stays 21.7, not 21.700000762939453
		v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
		return v, n, nil
	case tagDouble:
		if len(d) != 8 {
			return nil, 0, errors.New("bacnet: bad double value")
		}
		f := math.Float64frombits(binary.BigEndian.Uint64(d))
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, n, nil
		}
		return f, n, nil
	case tagCharString:
		if len(d) == 0 {
			return "", n, nil
		}
		if d[0] != 0 {
			return nil, 0, errors.New("bacnet: only UTF-8 text is supported")
		}
		return string(d[1:]), n, nil
	case tagObjectID:
		if len(d) != 4 {
			return nil, 0, errors.New("bacnet: bad object id")
		}
		return decodeObjectID(binary.BigEndian.Uint32(d)).String(), n, nil
	}
	return nil, 0, fmt.Errorf("bacnet: values of type %d are not supported", t.num)
}

// skipValue returns the length of one tagged item at b, including
// everything between an opening tag and its closing tag.
func skipValue(b []byte) (int, error) {
	depth, i := 0, 0
	for {
		t, n, err := readTag(b[i:])
		if err != nil {
			return 0, err
		}
		i += n
		switch {
		case t.open:
			depth++
		case t.close:
			depth--
		case !(t.num == tagBoolean && !t.context):
			if len(b) < i+t.length {
				return 0, errShort
			}
			i += t.length
		}
		if depth <= 0 {
			if depth < 0 {
				return 0, errors.New("bacnet: unexpected closing tag")
			}
			return i, nil
		}
	}
}

// apduSizes are the APDU lengths a requester can say it accepts.
var apduSizes = []int{50, 128, 206, 480, 1024, 1476}

// readContextUint reads a context-tagged unsigned with tag num at b.
func readContextUint(b []byte, num byte) (uint32, int, error) {
	t, n, err := readTag(b)
	if err != nil {
		return 0, 0, err
	}
	if !t.context || t.open || t.close || t.num != num || t.length < 1 || t.length > 4 || len(b) < n+t.length {
		return 0, 0, fmt.Errorf("bacnet: expected context tag %d", num)
	}
	return uint32(beUint(b[n : n+t.length])), n + t.length, nil
}

// ---- BVLC and NPDU ----

const (
	bvlcType          = 0x81
	bvlcForwarded     = 0x04
	bvlcUnicast       = 0x0A
	bvlcBroadcast     = 0x0B
	npduVersion       = 0x01
	npduDest          = 0x20
	npduSource        = 0x08
	npduExpectReply   = 0x04
	npduNetworkLayer  = 0x80
	pduConfirmed      = 0x0
	pduUnconfirmed    = 0x1
	pduSimpleAck      = 0x2
	pduComplexAck     = 0x3
	pduSegmentAck     = 0x4
	pduError          = 0x5
	pduReject         = 0x6
	pduAbort          = 0x7
	svcIAm            = 0
	svcWhoIs          = 8
	svcReadProperty   = 12
	svcReadPropMulti  = 14
	svcWriteProperty  = 15
	maxAPDUAccepted   = 0x05 // 1476 octets
	maxSegsAccepted   = 0x50 // up to 32 segments of a segmented answer
	pduSegmented      = 0x08 // SEG: this PDU is one segment of several
	pduMoreFollows    = 0x04 // MOR: more segments follow
	pduSegAccepted    = 0x02 // SA: the requester takes segmented answers
	maxResponseLength = 1500
	maxSegmentedTotal = 1 << 20
)

// Route reaches a device behind a BACnet router (an MS/TP trunk, say).
// The zero Route means the device is on the IP network itself.
type Route struct {
	Network uint16
	MAC     []byte
}

func (r Route) zero() bool { return r.Network == 0 }

// frame wraps an APDU in BVLC and NPDU headers.
func frame(fn byte, route Route, expectReply bool, apdu []byte) []byte {
	npdu := []byte{npduVersion, 0}
	if expectReply {
		npdu[1] |= npduExpectReply
	}
	if !route.zero() {
		npdu[1] |= npduDest
		npdu = binary.BigEndian.AppendUint16(npdu, route.Network)
		npdu = append(npdu, byte(len(route.MAC)))
		npdu = append(npdu, route.MAC...)
	}
	if !route.zero() {
		npdu = append(npdu, 0xFF) // hop count
	}
	msg := []byte{bvlcType, fn, 0, 0}
	msg = append(msg, npdu...)
	msg = append(msg, apdu...)
	binary.BigEndian.PutUint16(msg[2:], uint16(len(msg)))
	return msg
}

// packet is a parsed incoming message.
type packet struct {
	source  Route // set when it came through a router
	forward []byte
	apdu    []byte
}

// parse strips BVLC and NPDU headers. Network-layer messages give an
// empty APDU.
func parse(b []byte) (packet, error) {
	var p packet
	if len(b) < 4 || b[0] != bvlcType {
		return p, errors.New("bacnet: not a BACnet/IP message")
	}
	if int(binary.BigEndian.Uint16(b[2:])) != len(b) {
		return p, errors.New("bacnet: bad length")
	}
	i := 4
	switch b[1] {
	case bvlcUnicast, bvlcBroadcast:
	case bvlcForwarded:
		if len(b) < 10 {
			return p, errShort
		}
		p.forward = b[4:10]
		i = 10
	default:
		return p, nil // BVLC control messages carry no APDU
	}
	if len(b) < i+2 || b[i] != npduVersion {
		return p, errors.New("bacnet: bad network header")
	}
	ctl := b[i+1]
	i += 2
	if ctl&npduDest != 0 {
		if len(b) < i+3 {
			return p, errShort
		}
		dlen := int(b[i+2])
		i += 3 + dlen
	}
	if ctl&npduSource != 0 {
		if len(b) < i+3 {
			return p, errShort
		}
		p.source.Network = binary.BigEndian.Uint16(b[i:])
		slen := int(b[i+2])
		if len(b) < i+3+slen {
			return p, errShort
		}
		p.source.MAC = append([]byte(nil), b[i+3:i+3+slen]...)
		i += 3 + slen
	}
	if ctl&npduDest != 0 {
		i++ // hop count
	}
	if ctl&npduNetworkLayer != 0 || i > len(b) {
		return p, nil
	}
	p.apdu = b[i:]
	return p, nil
}
