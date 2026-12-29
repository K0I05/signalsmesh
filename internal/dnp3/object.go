package dnp3

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Kind is a kind of point.
type Kind byte

const (
	BinaryInput Kind = iota + 1
	DoubleBit
	BinaryOutput
	Counter
	FrozenCounter
	AnalogInput
	AnalogOutput
)

var kinds = map[Kind]struct {
	name, short string
	group       byte // of its present values
}{
	BinaryInput:   {"binary-input", "bi", 1},
	DoubleBit:     {"double-bit-input", "dbi", 3},
	BinaryOutput:  {"binary-output", "bo", 10},
	Counter:       {"counter", "ctr", 20},
	FrozenCounter: {"frozen-counter", "fctr", 21},
	AnalogInput:   {"analog-input", "ai", 30},
	AnalogOutput:  {"analog-output", "ao", 40},
}

// Point is one value in an outstation.
type Point struct {
	Kind  Kind
	Index uint16
}

func (p Point) String() string { return fmt.Sprintf("%s:%d", kinds[p.Kind].name, p.Index) }

// ParsePoint reads a point like analog-input:3 or ai:3.
func ParsePoint(s string) (Point, error) {
	name, number, ok := strings.Cut(s, ":")
	index, err := strconv.ParseUint(number, 10, 16)
	for k, d := range kinds {
		if ok && err == nil && (name == d.name || name == d.short) {
			return Point{k, uint16(index)}, nil
		}
	}
	return Point{}, fmt.Errorf("unknown point %q: use binary-input, double-bit-input, binary-output, counter, frozen-counter, analog-input or analog-output, "+
		"a colon and the index, like analog-input:3", s)
}

// Value is what an outstation says about a point.
type Value struct {
	Point
	Value any       // a bool or a float64
	Bad   string    // why there is no Value to rely on, if so
	Time  time.Time // when an event happened; zero if the outstation does not say
}

// shape says how the objects of a group and variation look: a value, with
// flags before it and a time after it, or something that is not of interest.
type shape struct {
	kind   Kind // 0 for something to skip
	number byte // one of the below
	flags  bool
	time   byte // bytes of the time: 0, 2 (since the object before it) or 6
	skip   int  // the bytes of an object to skip
}

const (
	inFlags = iota // the value is in the flags
	int32s
	int16s
	uint32s
	uint16s
	singles
	doubles
)

var numberSizes = [...]int{0, 4, 2, 4, 2, 4, 8}

func (s shape) size() int {
	if s.kind == 0 {
		return s.skip
	}
	n := numberSizes[s.number] + int(s.time)
	if s.flags {
		n++
	}
	return n
}

var shapes = func() map[[2]byte]shape {
	m := map[[2]byte]shape{}
	set := func(k Kind, group byte, variations map[byte]shape) {
		for v, s := range variations {
			s.kind = k
			m[[2]byte{group, v}] = s
		}
	}
	bits := map[byte]shape{1: {flags: true}, 2: {flags: true, time: 6}, 3: {flags: true, time: 2}}
	set(BinaryInput, 1, map[byte]shape{2: {flags: true}})
	set(BinaryInput, 2, bits)
	set(DoubleBit, 3, map[byte]shape{2: {flags: true}})
	set(DoubleBit, 4, bits)
	set(BinaryOutput, 10, map[byte]shape{2: {flags: true}})
	set(BinaryOutput, 11, map[byte]shape{1: {flags: true}, 2: {flags: true, time: 6}})
	set(Counter, 20, map[byte]shape{1: {number: uint32s, flags: true}, 2: {number: uint16s, flags: true}, 5: {number: uint32s}, 6: {number: uint16s}})
	timed := map[byte]shape{1: {number: uint32s, flags: true}, 2: {number: uint16s, flags: true},
		5: {number: uint32s, flags: true, time: 6}, 6: {number: uint16s, flags: true, time: 6}}
	set(Counter, 22, timed)
	set(FrozenCounter, 21, timed)
	set(FrozenCounter, 21, map[byte]shape{9: {number: uint32s}, 10: {number: uint16s}})
	set(FrozenCounter, 23, timed)
	set(AnalogInput, 30, map[byte]shape{1: {number: int32s, flags: true}, 2: {number: int16s, flags: true}, 3: {number: int32s}, 4: {number: int16s},
		5: {number: singles, flags: true}, 6: {number: doubles, flags: true}})
	set(AnalogOutput, 40, map[byte]shape{1: {number: int32s, flags: true}, 2: {number: int16s, flags: true}, 3: {number: singles, flags: true}, 4: {number: doubles, flags: true}})
	events := map[byte]shape{}
	for i, number := range []byte{int32s, int16s, int32s, int16s, singles, doubles, singles, doubles} {
		events[byte(i+1)] = shape{number: number, flags: true, time: byte(i/2%2) * 6}
	}
	set(AnalogInput, 32, events)
	set(AnalogOutput, 42, events)

	// Frozen analog values, and reports of commands that somebody gave.
	for v, n := range map[byte]int{1: 5, 2: 3, 3: 11, 4: 9, 5: 4, 6: 2, 7: 5, 8: 9} {
		m[[2]byte{31, v}] = shape{skip: n}
	}
	for v, s := range events {
		m[[2]byte{33, v}], m[[2]byte{43, v}] = shape{skip: s.size0()}, shape{skip: s.size0()}
	}
	m[[2]byte{13, 1}], m[[2]byte{13, 2}] = shape{skip: 1}, shape{skip: 7}
	m[[2]byte{50, 1}] = shape{skip: 6}
	m[[2]byte{51, 1}], m[[2]byte{51, 2}] = shape{skip: 6}, shape{skip: 6}
	m[[2]byte{52, 1}], m[[2]byte{52, 2}] = shape{skip: 2}, shape{skip: 2}
	// The echoes of commands.
	m[[2]byte{12, 1}] = shape{skip: 11}
	for v, n := range map[byte]int{1: 5, 2: 3, 3: 5, 4: 9} {
		m[[2]byte{41, v}] = shape{skip: n}
	}
	return m
}()

// size0 is size for a shape that has no kind yet.
func (s shape) size0() int { s.kind = 1; return s.size() }

// object is one from an answer, with its bytes.
type object struct {
	group, variation byte
	index            uint32
	data             []byte
}

// parse takes the objects of a fragment apart. What came before an error is
// returned too.
func parse(b []byte) ([]object, error) {
	var out []object
	short := func() ([]object, error) { return out, fmt.Errorf("the answer ends in the middle of an object") }
	number := func(n int) (uint32, bool) {
		if len(b) < n {
			return 0, false
		}
		var raw [4]byte
		copy(raw[:], b[:n])
		b = b[n:]
		return le.Uint32(raw[:]), true
	}
	for len(b) > 0 {
		if len(b) < 3 {
			return short()
		}
		group, variation, qualifier := b[0], b[1], b[2]
		b = b[3:]
		prefix, ok := map[byte]int{0: 0, 1: 1, 2: 2, 3: 4}[qualifier>>4]
		size, counted := 0, false
		switch qualifier & 0x0F {
		case 0, 1, 2:
			size = 1 << (qualifier & 0x0F)
		case 7, 8, 9:
			size, counted = 1<<(qualifier&0x0F-7), true
		case 6: // all, without any objects
			continue
		default:
			ok = false
		}
		if !ok {
			return out, fmt.Errorf("the answer has a DNP3 qualifier that is not supported, %02X", qualifier)
		}
		first, ok := number(size)
		if !ok {
			return short()
		}
		count := uint64(first)
		if counted {
			first = 0
		} else {
			last, ok := number(size)
			if !ok || last < first {
				return short()
			}
			count = uint64(last) - uint64(first) + 1
		}
		if packed := map[[2]byte]int{{1, 1}: 1, {10, 1}: 1, {80, 1}: 1, {3, 1}: 2}[[2]byte{group, variation}]; packed > 0 && prefix == 0 {
			n := (count*uint64(packed) + 7) / 8
			if uint64(len(b)) < n {
				return short()
			}
			for i := range count {
				at := i * uint64(packed)
				out = append(out, object{group, variation, first + uint32(i), []byte{b[at/8] >> (at % 8) & (1<<packed - 1)}})
			}
			b = b[n:]
			continue
		}
		s, known := shapes[[2]byte{group, variation}]
		each := s.size()
		if group == 110 || group == 111 { // text, as long as its variation says
			each, known = int(variation), true
		}
		if !known {
			return out, fmt.Errorf("the answer has a DNP3 object that is not supported, group %d variation %d", group, variation)
		}
		if uint64(len(b)) < count*uint64(prefix+each) || prefix+each == 0 && count > 0 {
			return short()
		}
		for i := range count {
			o := object{group: group, variation: variation, index: first + uint32(i)}
			if prefix > 0 {
				o.index, _ = number(prefix)
			}
			o.data, b = b[:each], b[each:]
			out = append(out, o)
		}
	}
	return out, nil
}

func toTime(b []byte) time.Time {
	var raw [8]byte
	copy(raw[:], b[:6])
	return time.UnixMilli(int64(le.Uint64(raw[:]))).UTC()
}

func fromTime(t time.Time) []byte { return le.AppendUint64(nil, uint64(t.UnixMilli()))[:6] }

// The flags of a point that say whether its value counts.
const (
	flagOnline    = 0x01
	flagRestart   = 0x02
	flagLost      = 0x04
	flagOverRange = 0x20 // analog values only
)

// values turns the objects of an answer into values.
func values(objects []object) []Value {
	var out []Value
	var common time.Time
	for _, o := range objects {
		if o.index > math.MaxUint16 {
			continue
		}
		p := Point{Index: uint16(o.index)}
		if len(o.data) == 1 && o.variation == 1 && (o.group == 1 || o.group == 10 || o.group == 3) { // packed, without flags
			if o.group == 3 {
				p.Kind = DoubleBit
				out = append(out, double(p, o.data[0]))
				continue
			}
			p.Kind = BinaryInput
			if o.group == 10 {
				p.Kind = BinaryOutput
			}
			out = append(out, Value{Point: p, Value: o.data[0] == 1})
			continue
		}
		if o.group == 51 {
			common = toTime(o.data)
			continue
		}
		s := shapes[[2]byte{o.group, o.variation}]
		if s.kind == 0 {
			continue
		}
		p.Kind = s.kind
		v, b, flags := Value{Point: p}, o.data, byte(flagOnline)
		if s.flags {
			flags, b = b[0], b[1:]
		}
		switch s.number {
		case inFlags:
			if p.Kind == DoubleBit {
				v = double(p, flags>>6)
			} else {
				v.Value = flags&0x80 != 0
			}
		case int32s:
			v.Value = float64(int32(le.Uint32(b)))
		case int16s:
			v.Value = float64(int16(le.Uint16(b)))
		case uint32s:
			v.Value = float64(le.Uint32(b))
		case uint16s:
			v.Value = float64(le.Uint16(b))
		case singles:
			// By way of its shortest decimal, so that 0.1 does not become
			// 0.10000000149.
			v.Value, _ = strconv.ParseFloat(strconv.FormatFloat(float64(math.Float32frombits(le.Uint32(b))), 'g', -1, 32), 64)
		case doubles:
			v.Value = math.Float64frombits(le.Uint64(b))
		}
		b = b[numberSizes[s.number]:]
		switch s.time {
		case 6:
			v.Time = toTime(b)
		case 2:
			if !common.IsZero() {
				v.Time = common.Add(time.Duration(le.Uint16(b)) * time.Millisecond)
			}
		}
		f, analog := v.Value.(float64)
		switch {
		case flags&flagLost != 0:
			v.Bad = "the RTU has lost contact with what measures it"
		case flags&flagRestart != 0:
			v.Bad = "the RTU has not measured it since its restart"
		case flags&flagOnline == 0:
			v.Bad = "the RTU says that it is offline"
		case (p.Kind == AnalogInput || p.Kind == AnalogOutput) && flags&flagOverRange != 0:
			v.Bad = "the RTU says that it is out of range"
		case analog && (math.IsNaN(f) || math.IsInf(f, 0)):
			v.Bad = "not a finite number"
		}
		if v.Bad != "" {
			v.Value = nil
		}
		out = append(out, v)
	}
	return out
}

// double is a switch with a contact for each end: neither or both say that it
// is on its way, or broken.
func double(p Point, two byte) Value {
	switch two {
	case 1:
		return Value{Point: p, Value: false}
	case 2:
		return Value{Point: p, Value: true}
	case 0:
		return Value{Point: p, Bad: "neither open nor closed"}
	}
	return Value{Point: p, Bad: "open and closed at the same time"}
}
