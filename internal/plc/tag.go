package plc

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Bool is the type of a single bit.
const Bool = "bool"

// size of the other types, in bytes. The bcd types hold decimal digits, four
// bits each.
var sizes = map[string]int{
	"int8": 1, "uint8": 1, "int16": 2, "uint16": 2, "int32": 4, "uint32": 4,
	"int64": 8, "uint64": 8, "float32": 4, "float64": 8, "bcd16": 2, "bcd32": 4,
}

// The names of IEC 61131-3, which PLC programs use.
var iecTypes = map[string]string{
	"sint": "int8", "usint": "uint8", "byte": "uint8", "int": "int16", "uint": "uint16", "word": "uint16",
	"dint": "int32", "udint": "uint32", "dword": "uint32", "lint": "int64", "ulint": "uint64", "lword": "uint64",
	"real": "float32", "lreal": "float64",
}

// area is a part of a PLC's memory.
type area struct {
	name     string
	code     byte
	bitCode  byte // FINS: for single bits
	unit     int  // bytes in the smallest piece that is read
	bits     bool // MELSEC: numbered by bit
	base     int  // of the numbers in an address
	readOnly bool
}

// Tag is one value in a PLC.
type Tag struct {
	Address string
	Type    string // empty when the PLC says it with the value (EtherNet/IP)

	area  *area
	db    int // Siemens data block
	start int // in units of the area
	units int
	bit   int  // of the first unit (S7) or word; -1 for a number
	order byte // how the PLC orders the bytes of a number

	path   []byte // EtherNet/IP
	dwords bool   // a DWORD is one, and not a part of an array of BOOL
}

// Orders of bytes.
const (
	bigEndian    = iota // S7
	littleEndian        // MELSEC, EtherNet/IP
	lowWordFirst        // FINS: big-endian words
	lowByteFirst        // MELSEC with its words swapped
)

// Parse reads an address as the PLC's own programming tool writes it. typ may
// be empty where the address or the PLC says what it is.
func Parse(kind, address, typ string, wordSwap bool) (*Tag, error) {
	typ = strings.ToLower(typ)
	if t, ok := iecTypes[typ]; ok {
		typ = t
	}
	if _, ok := sizes[typ]; !ok && typ != "" && typ != Bool {
		return nil, fmt.Errorf("unknown type %q", typ)
	}
	t := &Tag{Address: address, Type: typ, bit: -1}
	var err error
	switch kind {
	case S7:
		err = t.parseS7()
	case Melsec, MelsecFX:
		err = t.parseMelsec(kind == MelsecFX)
	case OmronFINS:
		err = t.parseFINS()
	case Logix, Micro800, OmronNJ:
		if typ != "" && typ != "bcd16" && typ != "bcd32" {
			return nil, errors.New("leave out the type unless it is bcd16 or bcd32: this PLC says it itself")
		}
		t.dwords = kind != Logix
		if wordSwap {
			return nil, errors.New("wordSwap is not for this kind of PLC")
		}
		t.order = littleEndian
		if err := t.parseCIP(); err != nil {
			return nil, err
		}
		return t, nil
	default:
		return nil, unknownKind(kind)
	}
	if err != nil {
		return nil, err
	}
	if t.bit < 0 && t.Type == Bool {
		return nil, fmt.Errorf("%s is not a single bit", address)
	}
	if wordSwap {
		if sizes[t.Type] < 4 {
			return nil, errors.New("wordSwap is for types of 32 and 64 bits")
		}
		t.order = map[byte]byte{bigEndian: lowWordFirst, lowWordFirst: bigEndian, littleEndian: lowByteFirst}[t.order]
	}
	return t, nil
}

// CanWrite says why a tag cannot be written, if so.
func (t *Tag) CanWrite() error {
	switch {
	case t.area != nil && t.area.readOnly:
		return fmt.Errorf("%s can only be read: inputs and system memory belong to the PLC", t.Address)
	case t.bit >= 0 && (t.area == nil || t.order == littleEndian && !t.area.bits):
		return fmt.Errorf("%s can only be read: this protocol cannot write one bit of a word; use a bit of its own", t.Address)
	}
	return nil
}

var badAddress = errors.New("address not understood")

// ---- Siemens ----

var (
	s7DB = &area{name: "DB", code: 0x84, unit: 1}
	s7M  = &area{name: "M", code: 0x83, unit: 1}
	s7Q  = &area{name: "Q", code: 0x82, unit: 1}
	s7I  = &area{name: "I", code: 0x81, unit: 1, readOnly: true}

	s7Areas = map[string]*area{"M": s7M, "I": s7I, "E": s7I, "Q": s7Q, "A": s7Q} // E and A are German
	s7InDB  = regexp.MustCompile(`^DB(\d{1,5})\.DB([XBWDL])(\d{1,5})(?:\.([0-7]))?$`)
	s7Other = regexp.MustCompile(`^([MIEQA])([XBWDL]?)(\d{1,5})(?:\.([0-7]))?$`)
	s7Width = map[string]int{"W": 2, "D": 4, "L": 8}
)

func (t *Tag) parseS7() error {
	s := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(t.Address)), "%")
	m := s7InDB.FindStringSubmatch(s)
	if m != nil {
		t.area = s7DB
		t.db, _ = strconv.Atoi(m[1])
		if t.db < 1 || t.db > 65535 {
			return errors.New("data blocks are numbered 1 to 65535")
		}
	} else if m = s7Other.FindStringSubmatch(s); m != nil {
		t.area = s7Areas[m[1]]
	} else {
		return fmt.Errorf("%w: write DB5.DBD12, DB5.DBX2.0, MW10, M0.1, IW64 or Q0.0", badAddress)
	}
	letter, bit := m[2], m[4]
	t.start, _ = strconv.Atoi(m[3])
	if letter == "" || letter == "X" {
		if bit == "" {
			return errors.New("a bit needs its number, like M0.1")
		}
		if t.Type != "" && t.Type != Bool {
			return fmt.Errorf("a bit is bool, not %s", t.Type)
		}
		t.Type, t.units = Bool, 1
		t.bit = int(bit[0] - '0')
	} else {
		if bit != "" {
			return fmt.Errorf("%w: only X and plain addresses have a bit", badAddress)
		}
		if t.Type == "" {
			if t.Type = map[string]string{"B": "uint8", "W": "uint16"}[letter]; t.Type == "" {
				return errors.New("say what type it is, such as real or dint")
			}
		}
		t.units = sizes[t.Type]
		if want := s7Width[letter]; want != 0 && want != t.units && t.Type != Bool {
			return fmt.Errorf("a %s does not fit DB%s: that is %d bytes", t.Type, letter, want)
		}
	}
	if t.start+t.units > 65536 {
		return errors.New("runs past byte 65535")
	}
	return nil
}

// ---- Mitsubishi ----

var melsecAreas = []*area{ // longest names first
	{name: "SM", code: 0x91, unit: 2, base: 10, bits: true, readOnly: true},
	{name: "SD", code: 0xA9, unit: 2, base: 10, readOnly: true},
	{name: "SB", code: 0xA1, unit: 2, base: 16, bits: true},
	{name: "SW", code: 0xB5, unit: 2, base: 16},
	{name: "ZR", code: 0xB0, unit: 2, base: 10},
	{name: "TN", code: 0xC2, unit: 2, base: 10},
	{name: "TS", code: 0xC1, unit: 2, base: 10, bits: true},
	{name: "CN", code: 0xC5, unit: 2, base: 10},
	{name: "CS", code: 0xC4, unit: 2, base: 10, bits: true},
	{name: "D", code: 0xA8, unit: 2, base: 10},
	{name: "W", code: 0xB4, unit: 2, base: 16},
	{name: "R", code: 0xAF, unit: 2, base: 10},
	{name: "M", code: 0x90, unit: 2, base: 10, bits: true},
	{name: "L", code: 0x92, unit: 2, base: 10, bits: true},
	{name: "F", code: 0x93, unit: 2, base: 10, bits: true},
	{name: "B", code: 0xA0, unit: 2, base: 16, bits: true},
	{name: "X", code: 0x9C, unit: 2, base: 16, bits: true, readOnly: true},
	{name: "Y", code: 0x9D, unit: 2, base: 16, bits: true},
}

func (t *Tag) parseMelsec(fx bool) error {
	t.order = littleEndian
	s := strings.ToUpper(strings.TrimSpace(t.Address))
	i := slices.IndexFunc(melsecAreas, func(a *area) bool { return strings.HasPrefix(s, a.name) })
	if i < 0 {
		return fmt.Errorf("%w: write D100, D100.3, W1A, R0, ZR0, M20, X1F, Y10 or TN5", badAddress)
	}
	t.area = melsecAreas[i]
	num, bit, hasBit := strings.Cut(s[len(t.area.name):], ".")
	base := t.area.base
	if fx && (t.area.name == "X" || t.area.name == "Y") {
		base = 8
	}
	n, err := strconv.ParseUint(num, base, 32)
	if err != nil {
		return fmt.Errorf("%w: %s is numbered in %s", badAddress, t.area.name, map[int]string{8: "octal", 10: "decimal", 16: "hexadecimal"}[base])
	}
	if n > 0xFFFFFF {
		return errors.New("the number is too large")
	}
	t.start = int(n)
	if t.area.bits {
		if hasBit {
			return fmt.Errorf("%w: %s is a bit already", badAddress, t.area.name+num)
		}
		t.start, t.bit = int(n)/16, int(n)%16
	} else if hasBit {
		b, err := strconv.ParseUint(bit, 16, 8)
		if err != nil || b > 15 {
			return fmt.Errorf("%w: bits are numbered 0 to F", badAddress)
		}
		t.bit = int(b)
	}
	return t.words()
}

// words checks the type of a tag in memory of words.
func (t *Tag) words() error {
	if t.bit >= 0 {
		if t.Type != "" && t.Type != Bool {
			return fmt.Errorf("a bit is bool, not %s", t.Type)
		}
		t.Type, t.units = Bool, 1
		return nil
	}
	if t.Type == "" {
		t.Type = "uint16"
	}
	if t.Type != Bool && sizes[t.Type] < 2 {
		return fmt.Errorf("this PLC has no %s", t.Type)
	}
	t.units = sizes[t.Type] / 2
	return nil
}

// ---- Omron CS, CJ and CP ----

var (
	finsAreas = map[string]*area{
		"":  {name: "CIO", code: 0xB0, bitCode: 0x30, unit: 2},
		"W": {name: "W", code: 0xB1, bitCode: 0x31, unit: 2},
		"H": {name: "H", code: 0xB2, bitCode: 0x32, unit: 2},
		"A": {name: "A", code: 0xB3, bitCode: 0x33, unit: 2, readOnly: true},
		"D": {name: "D", code: 0x82, bitCode: 0x02, unit: 2},
	}
	finsForm = regexp.MustCompile(`^(CIO|DM|W|H|A|D|E[0-9A-C]_)?(\d{1,5})(?:\.(\d{1,2}))?$`)
)

func init() {
	finsAreas["CIO"], finsAreas["DM"] = finsAreas[""], finsAreas["D"]
	for i := range 13 { // the banks of extended memory
		name := fmt.Sprintf("E%X_", i)
		finsAreas[name] = &area{name: name, code: 0xA0 + byte(i), bitCode: 0x20 + byte(i), unit: 2}
	}
}

func (t *Tag) parseFINS() error {
	t.order = lowWordFirst
	m := finsForm.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(t.Address)))
	if m == nil {
		return fmt.Errorf("%w: write D100, D100.03, CIO0.01, W10, H5, A392 or E0_100", badAddress)
	}
	t.area = finsAreas[m[1]]
	t.start, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		if t.bit, _ = strconv.Atoi(m[3]); t.bit > 15 {
			return fmt.Errorf("%w: bits are numbered 00 to 15", badAddress)
		}
	}
	if err := t.words(); err != nil {
		return err
	}
	if t.start+t.units > 65536 {
		return errors.New("runs past word 65535")
	}
	return nil
}

// ---- values ----

// arrange changes bytes between the PLC's order and big-endian, either way.
func (t *Tag) arrange(b []byte) []byte {
	b = slices.Clone(b)
	if t.order == littleEndian || t.order == lowWordFirst {
		slices.Reverse(b)
	}
	if t.order == lowByteFirst || t.order == lowWordFirst { // the two bytes of each word
		for i := 0; i+1 < len(b); i += 2 {
			b[i], b[i+1] = b[i+1], b[i]
		}
	}
	return b
}

func (t *Tag) decode(raw []byte) (any, error) {
	if t.bit >= 0 {
		var u uint64
		for _, x := range t.arrange(raw) {
			u = u<<8 | uint64(x)
		}
		return u>>t.bit&1 == 1, nil
	}
	return number(t.Type, t.arrange(raw))
}

// number reads a big-endian number.
func number(typ string, b []byte) (float64, error) {
	if len(b) != sizes[typ] {
		return 0, refuse("a %s has %d bytes, got %d", typ, sizes[typ], len(b))
	}
	var u uint64
	for _, x := range b {
		u = u<<8 | uint64(x)
	}
	var f float64
	switch typ {
	case "int8":
		f = float64(int8(u))
	case "int16":
		f = float64(int16(u))
	case "int32":
		f = float64(int32(u))
	case "int64":
		f = float64(int64(u))
	case "float32":
		// Through the shortest decimal form, so that 21.05 stays 21.05.
		f, _ = strconv.ParseFloat(strconv.FormatFloat(float64(math.Float32frombits(uint32(u))), 'g', -1, 32), 64)
	case "float64":
		f = math.Float64frombits(u)
	case "bcd16", "bcd32":
		n, err := strconv.ParseUint(strconv.FormatUint(u, 16), 10, 64)
		if err != nil {
			return 0, refuse("%x is not a BCD number", u)
		}
		f = float64(n)
	default:
		f = float64(u)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, refuse("the PLC holds no number there (%v)", f)
	}
	return f, nil
}

// encode is the reverse of decode for numbers. Whole types round v and refuse
// what does not fit.
func (t *Tag) encode(v float64) ([]byte, error) {
	b, err := bytesOf(t.Type, v)
	if err != nil {
		return nil, err
	}
	return t.arrange(b), nil
}

func bytesOf(typ string, v float64) ([]byte, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, fmt.Errorf("cannot write %v", v)
	}
	size := sizes[typ]
	var u uint64
	switch typ {
	case "float32":
		if math.Abs(v) > math.MaxFloat32 {
			return nil, fmt.Errorf("%v does not fit a %s", v, typ)
		}
		u = uint64(math.Float32bits(float32(v)))
	case "float64":
		u = math.Float64bits(v)
	case "bcd16", "bcd32":
		r := math.Round(v)
		if r < 0 || r >= math.Pow10(2*size) {
			return nil, fmt.Errorf("%v does not fit a %s", v, typ)
		}
		u, _ = strconv.ParseUint(strconv.FormatUint(uint64(r), 10), 16, 64)
	default:
		r := math.Round(v)
		lo, hi := 0.0, math.Ldexp(1, 8*size) // hi is the first that does not fit
		if typ[0] == 'i' {
			lo, hi = -math.Ldexp(1, 8*size-1), math.Ldexp(1, 8*size-1)
		}
		if r < lo || r >= hi {
			return nil, fmt.Errorf("%v does not fit a %s", v, typ)
		}
		if typ[0] == 'i' {
			u = uint64(int64(r))
		} else {
			u = uint64(r)
		}
	}
	b := binary.BigEndian.AppendUint64(nil, u)
	return b[8-size:], nil
}

// spans groups tags into as few reads as possible, joining neighbours across
// gaps of up to 16 bytes. most is how many units fit one read.
func spans(tags []*Tag, most int) []span {
	order := make([]int, len(tags))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		a, b := tags[i], tags[j]
		return cmp.Or(cmp.Compare(a.area.code, b.area.code), cmp.Compare(a.db, b.db), cmp.Compare(a.start, b.start), cmp.Compare(i, j))
	})
	var out []span
	for k, i := range order {
		t := tags[i]
		if k > 0 {
			s, before := &out[len(out)-1], tags[order[k-1]]
			end := max(s.start+s.count, t.start+t.units)
			if before.area == t.area && before.db == t.db && t.start <= s.start+s.count+16/t.area.unit && end-s.start <= most {
				s.count = end - s.start
				s.tags = append(s.tags, i)
				continue
			}
		}
		out = append(out, span{start: t.start, count: t.units, tags: []int{i}})
	}
	return out
}
