package ntcip

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Data files of data collection stations, NTCIP 1206 annex C.2: a header
// with objects that say how the studies are set up, then rows of data. They
// are encoded in BER, or in OER, which has no types in it, so that the
// reader has to know every object.

// dcm is the data collection and monitoring node.
const dcm = devices + ".9"

// stationFile is what a data file holds. Objects and tables are by their
// number below dcm.
type stationFile struct {
	objects map[string]any     // int64, []byte or string for an OID
	tables  map[string][][]any // rows
	rows    []dataRow
}

// dataRow is a row of the data structure table: a study's data for some
// time. Times are the station's local time.
type dataRow struct {
	study      int
	start, end int64
	records    int // recording intervals in it, one after another
	data       []byte
}

var errStationFile = errors.New("not a data file of NTCIP 1206")

// What OER needs to know: the type of each object that a header may have,
// or of the columns of a table: b, h, t and w for numbers of up to 1, 2, 3
// and 4 octets, e for a choice, o for an OID and s for a string.
var stationTypes = map[string]string{
	"1.3": "bob", "2.1": "s", "4.1": "s", "4.3": "s", "4.9": "bbheee", "4.13": "betse", "4.16": "bbbhe", "4.22": "bboewee", "4.25": "bbbetee",
	"5.5": "beewewbe", "5.8": "bbee", "5.11": "bbee", "6.1": "e", "6.2": "e", "6.3": "e", "6.8": "bbottee", "6.11": "bbbbe",
	"6.14": "bboe", "6.17": "bbwe", "6.20": "bbbbebbe", "7.4": "bboe", "7.7": "bbtebeee", "7.8": "h", "9": "o", "10": "h",
}

const dataTypes = "bbwwtes"

// parseStationFile reads a data file. The two standards that define OER for
// NTCIP disagree on how it writes some numbers: the examples in NTCIP 1206
// use three octets for a number that fits them, and one for how many parts
// follow; NTCIP 1102 uses four, and puts a length before the count. The
// examples also leave out the last column of the file parameters, which the
// MIB has. A file is taken either way, if all of it then makes sense.
func parseStationFile(b []byte) (*stationFile, error) {
	if len(b) > 0 && b[0] == 0x30 {
		return parseBER(b)
	}
	var first error
	for _, r := range []oerReader{{}, {by1102: true}, {short: true}, {by1102: true, short: true}} {
		r.b = b
		f, err := r.file()
		if err == nil {
			return f, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

func newStationFile() *stationFile {
	return &stationFile{objects: map[string]any{}, tables: map[string][][]any{}}
}

// place turns an OID from a file into its number below dcm. Those that are
// not full ones are relative to base.
func place(oid, base string) string {
	if !strings.HasPrefix(oid, "1.3.") && base != "" {
		oid = base + "." + oid
	}
	return strings.TrimPrefix(oid, dcm+".")
}

func (f *stationFile) row(r []any) error {
	if len(r) != len(dataTypes) {
		return errStationFile
	}
	n := [6]int64{}
	for i := range n {
		var ok bool
		if n[i], ok = r[i].(int64); !ok {
			return errStationFile
		}
	}
	data, isString := r[6].([]byte)
	if r[6] != nil && !isString || n[4] < 0 || n[4] > 1<<20 {
		return errStationFile
	}
	f.rows = append(f.rows, dataRow{study: int(n[0]), start: n[2], end: n[3], records: int(n[4]), data: data})
	return nil
}

// ---- BER ----

// element is one of BER: a value, or the parts of a sequence.
type element struct {
	value any
	parts []element
	list  bool
}

func parseBER(b []byte) (*stationFile, error) {
	top, rest, err := berElement(b, 0)
	if err != nil {
		return nil, err
	}
	if len(strings.Trim(string(rest), "\x00\xff")) > 0 || !top.list { // some pad their files
		return nil, errStationFile
	}
	f, base := newStationFile(), ""
	if err := f.pairs(top.parts, &base); err != nil {
		return nil, err
	}
	if _, ok := f.objects["10"]; !ok {
		return nil, errStationFile
	}
	return f, nil
}

// pairs finds an OID and the value after it, wherever they are: in a
// sequence of two, as the definition has it, or all of them in one, as in
// the standard's own examples.
func (f *stationFile) pairs(parts []element, base *string) error {
	for i := 0; i < len(parts); i++ {
		oid, ok := parts[i].value.(string)
		if !ok {
			if parts[i].list {
				if err := f.pairs(parts[i].parts, base); err != nil {
					return err
				}
			}
			continue
		}
		if i++; i == len(parts) {
			return errStationFile
		}
		at, v := place(oid, *base), parts[i]
		switch {
		case at == "6.30":
			for _, p := range v.parts {
				if err := f.row(p.values()); err != nil {
					return err
				}
			}
		case v.list:
			f.tables[at] = append(f.tables[at], v.values())
		default:
			f.objects[at] = v.value
			if at == "9" {
				*base, _ = v.value.(string)
			}
		}
	}
	return nil
}

func (e element) values() []any {
	var out []any
	for _, p := range e.parts {
		out = append(out, p.value)
	}
	return out
}

func berElement(b []byte, depth int) (element, []byte, error) {
	if len(b) < 2 || depth > 8 {
		return element{}, nil, errStationFile
	}
	tag := b[0]
	n, rest, err := length(b[1:])
	if err != nil {
		return element{}, nil, err
	}
	body, rest := rest[:n], rest[n:]
	switch tag {
	case 0x30:
		e := element{list: true}
		for len(body) > 0 {
			var p element
			if p, body, err = berElement(body, depth+1); err != nil {
				return element{}, nil, err
			}
			e.parts = append(e.parts, p)
		}
		return e, rest, nil
	case 0x02, 0x41, 0x42: // integer, counter, gauge
		if n < 1 || n > 8 {
			return element{}, nil, errStationFile
		}
		v := int64(int8(body[0]))
		if tag != 0x02 {
			v = int64(body[0])
		}
		for _, c := range body[1:] {
			v = v<<8 | int64(c)
		}
		return element{value: v}, rest, nil
	case 0x04:
		return element{value: slices.Clone(body)}, rest, nil
	case 0x06:
		oid, err := readOID(body)
		return element{value: oid}, rest, err
	}
	return element{}, rest, nil // null, or something of the maker's own
}

// length reads one, and checks that as much follows.
func length(b []byte) (int, []byte, error) {
	if len(b) == 0 {
		return 0, nil, errStationFile
	}
	n, rest := int(b[0]), b[1:]
	if n >= 0x80 {
		k := n & 0x7f
		if k < 1 || k > 4 || len(rest) < k {
			return 0, nil, errStationFile
		}
		n = 0
		for _, c := range rest[:k] {
			n = n<<8 | int(c)
		}
		rest = rest[k:]
	}
	if n > len(rest) {
		return 0, nil, errStationFile
	}
	return n, rest, nil
}

func readOID(b []byte) (string, error) {
	var parts []string
	n := 0
	for i, c := range b {
		if n = n<<7 | int(c&0x7f); n > 1<<32-1 {
			return "", errStationFile
		}
		if c&0x80 != 0 {
			if i == len(b)-1 {
				return "", errStationFile
			}
			continue
		}
		if len(parts) == 0 && n == 0x2b {
			parts = append(parts, "1", "3")
		} else {
			parts = append(parts, strconv.Itoa(n))
		}
		n = 0
	}
	if len(parts) == 0 {
		return "", errStationFile
	}
	return strings.Join(parts, "."), nil
}

// ---- OER ----

type oerReader struct {
	b      []byte
	by1102 bool // numbers the way of NTCIP 1102
	short  bool // file parameters without their last column
}

func (r *oerReader) take(n int) ([]byte, error) {
	if n < 0 || n > len(r.b) {
		return nil, errStationFile
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out, nil
}

func (r *oerReader) value(kind byte) (any, error) {
	size := map[byte]int{'b': 1, 'e': 1, 'h': 2, 't': 3, 'w': 4}[kind]
	if kind == 't' && r.by1102 {
		size = 4
	}
	if size > 0 {
		b, err := r.take(size)
		n := int64(0)
		for _, c := range b {
			n = n<<8 | int64(c)
		}
		return n, err
	}
	n, rest, err := length(r.b)
	if err != nil {
		return nil, err
	}
	b := rest[:n]
	r.b = rest[n:]
	if kind == 'o' {
		return readOID(b)
	}
	return slices.Clone(b), nil
}

func (r *oerReader) values(kinds string) ([]any, error) {
	var out []any
	for _, k := range []byte(kinds) {
		v, err := r.value(k)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// quantity is how many parts of a list follow.
func (r *oerReader) quantity() (int, error) {
	size := 1
	if r.by1102 {
		b, err := r.take(1)
		if err != nil {
			return 0, err
		}
		if size = int(b[0]); size < 1 || size > 3 {
			return 0, errStationFile
		}
	}
	b, err := r.take(size)
	n := 0
	for _, c := range b {
		n = n<<8 | int(c)
	}
	return n, err
}

func (r *oerReader) file() (*stationFile, error) {
	f, base := newStationFile(), ""
	pair := func() (string, error) {
		v, err := r.value('o')
		if err != nil {
			return "", err
		}
		return place(v.(string), base), nil
	}
	at, err := pair()
	if err != nil || at != "10" {
		return nil, errStationFile
	}
	if f.objects[at], err = r.value('h'); err != nil {
		return nil, err
	}
	n, err := r.quantity()
	if err != nil {
		return nil, err
	}
	for range n {
		if at, err = pair(); err != nil {
			return nil, err
		}
		kinds, ok := stationTypes[at]
		if !ok {
			return nil, fmt.Errorf("the data file has an object that can't be read in OER: %s", at)
		}
		if at == "7.7" && r.short {
			kinds = kinds[:len(kinds)-1]
		}
		row, err := r.values(kinds)
		if err != nil {
			return nil, err
		}
		if len(row) > 1 {
			f.tables[at] = append(f.tables[at], row)
			continue
		}
		f.objects[at] = row[0]
		if at == "9" {
			base = row[0].(string)
		}
	}
	if at, err = pair(); err != nil || at != "6.30" {
		return nil, errStationFile
	}
	if n, err = r.quantity(); err != nil {
		return nil, err
	}
	for range n {
		row, err := r.values(dataTypes)
		if err != nil {
			return nil, err
		}
		if err := f.row(row); err != nil {
			return nil, err
		}
	}
	if len(r.b) > 0 {
		return nil, errStationFile
	}
	return f, nil
}
