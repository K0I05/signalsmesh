package trafficsim

import (
	"embed"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The objects each standard defines: number, name, type and access. They
// are facts from the MIBs, which are not part of this repository.
//
//go:embed objects/*.txt
var objectFiles embed.FS

// Where the standards live.
const (
	devices = "1.3.6.1.4.1.1206.4.2"
)

// column is an object of a MIB: a column of a table, or a single object.
type column struct {
	name     string
	oid      []uint32
	kind     gosnmp.Asn1BER
	index    string // what its rows are numbered by; "-" for a single object
	writable bool
	low      int64 // of a number, or the length of a string
	high     int64
	also     []int64 // allowed too; or, with only, nothing else
	only     bool

	initial any
	values  map[string]any // by row, once written

	read  func(at []uint32) any // instead of the stored value
	check func(at []uint32, v any) gosnmp.SNMPError
	wrote func(at []uint32, v any)
}

// object is one instance.
type object struct {
	col  *column
	at   []uint32
	oid  []uint32
	kind gosnmp.Asn1BER
}

func (o *object) name() string {
	return o.col.name + formatOID(o.at)
}

func (o *object) get() any {
	v := o.col.load(o.at)
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		if o.kind == gosnmp.OctetString {
			return []byte(x)
		}
	case int:
		if o.kind == gosnmp.Counter32 {
			return uint32(x)
		}
	}
	return v
}

func (c *column) load(at []uint32) any {
	if c.read != nil {
		return c.read(at)
	}
	return c.stored(at)
}

func (c *column) stored(at []uint32) any {
	if v, ok := c.values[formatOID(at)]; ok {
		return v
	}
	return c.initial
}

func (c *column) store(at []uint32, v any) {
	if c.values == nil {
		c.values = map[string]any{}
	}
	c.values[formatOID(at)] = v
}

func (c *column) accepts(v any) bool {
	n := int64(0)
	switch x := v.(type) {
	case int:
		n = int64(x)
		if c.high > 1<<31 {
			n = int64(uint32(x))
		}
	case []byte:
		n = int64(len(x))
	default:
		return true
	}
	return !c.only && n >= c.low && n <= c.high || slices.Contains(c.also, n)
}

func parseOID(s string) []uint32 {
	var out []uint32
	for p := range strings.SplitSeq(strings.TrimPrefix(s, "."), ".") {
		n, _ := strconv.ParseUint(p, 10, 32)
		out = append(out, uint32(n))
	}
	return out
}

func formatOID(o []uint32) string {
	var b strings.Builder
	for _, n := range o {
		fmt.Fprintf(&b, ".%d", n)
	}
	return b.String()
}

// load reads the objects of a file below a node.
func (d *device) load(node, file string) {
	b, err := objectFiles.ReadFile("objects/" + file)
	if err != nil {
		panic(err)
	}
	for l := range strings.Lines(string(b)) {
		if l = strings.TrimSpace(l); l == "" || l[0] == '#' {
			continue
		}
		c, err := parseColumn(node, l)
		if err != nil {
			panic(fmt.Sprintf("%s: %s: %v", file, l, err))
		}
		// A later file changes an earlier one, by name or by number.
		d.order = slices.DeleteFunc(d.order, func(x *column) bool {
			old := x.name == c.name || slices.Equal(x.oid, c.oid)
			if old {
				delete(d.columns, x.name)
			}
			return old
		})
		d.columns[c.name] = c
		d.order = append(d.order, c)
	}
}

func parseColumn(node, line string) (*column, error) {
	f := strings.SplitN(line, " ", 6)
	if len(f) < 5 {
		return nil, fmt.Errorf("too short")
	}
	c := &column{oid: parseOID(node + "." + f[0]), name: f[1], writable: f[3] == "rw", index: f[4], kind: gosnmp.Integer, high: 1<<31 - 1}
	typ, rest, _ := strings.Cut(strings.TrimSuffix(f[2], ")"), "(")
	switch typ {
	case "text", "bits":
		c.kind, c.initial = gosnmp.OctetString, []byte{}
	case "count":
		c.kind, c.high, c.initial = gosnmp.Counter32, 1<<32-1, 0
	case "oid":
		c.kind, c.initial = gosnmp.ObjectIdentifier, ".0.0"
	case "int", "enum":
	default:
		return nil, fmt.Errorf("unknown type %q", typ)
	}
	if rest != "" {
		c.only = !strings.Contains(rest, "..")
		for p := range strings.FieldsFuncSeq(rest, func(r rune) bool { return r == '|' || r == ',' }) {
			low, high, isRange := strings.Cut(p, "..")
			a, err := strconv.ParseInt(low, 10, 64)
			if err != nil {
				return nil, err
			}
			if !isRange {
				c.also = append(c.also, a)
				if typ == "bits" {
					c.initial = make([]byte, a)
				}
				continue
			}
			if c.low = a; high != "" {
				if c.high, err = strconv.ParseInt(high, 10, 64); err != nil {
					return nil, err
				}
			}
		}
	}
	if c.kind == gosnmp.Integer {
		if c.initial = int(c.low); c.only {
			c.initial = int(c.also[0])
		}
	}
	if len(f) == 6 {
		switch v := f[5]; {
		case c.kind == gosnmp.ObjectIdentifier:
			c.initial = "." + v
		case c.kind != gosnmp.OctetString:
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
			c.initial = n
		case typ == "bits" && v[0] == 'x':
			b, err := hex.DecodeString(v[1:])
			if err != nil {
				return nil, err
			}
			c.initial = b
		default:
			c.initial = []byte(v)
		}
	}
	return c, nil
}

// col is an object by its name in the MIB.
func (d *device) col(name string) *column {
	c := d.columns[name]
	if c == nil {
		panic("no object " + name)
	}
	return c
}

func (d *device) read(name string, f func(at []uint32) any) { d.col(name).read = f }
func (d *device) constant(name string, v any)               { d.col(name).initial = v }

// number is what an object holds, a number, in a row.
func (d *device) number(name string, at ...int) int {
	row := []uint32{}
	for _, n := range at {
		row = append(row, uint32(n))
	}
	if len(row) == 0 {
		row = []uint32{0}
	}
	n, _ := d.col(name).load(row).(int)
	return n
}

func (d *device) setNumber(name string, v int, at ...int) {
	row := []uint32{}
	for _, n := range at {
		row = append(row, uint32(n))
	}
	if len(row) == 0 {
		row = []uint32{0}
	}
	d.col(name).store(row, v)
}

// count makes the rows 1 to n.
func count(n int) [][]uint32 {
	var out [][]uint32
	for i := range n {
		out = append(out, []uint32{uint32(i + 1)})
	}
	return out
}

// cross makes a row for each of the rows of one table with each of another.
func cross(a, b [][]uint32) [][]uint32 {
	var out [][]uint32
	for _, x := range a {
		for _, y := range b {
			out = append(out, slices.Concat(x, y))
		}
	}
	return out
}

// objects is the whole tree in SNMP order.
func (d *device) objects() []*object {
	if !d.stale && d.tree != nil {
		return d.tree
	}
	d.tree, d.stale = nil, false
	rows := map[string][][]uint32{"-": {{0}}}
	for _, c := range d.order {
		if _, ok := rows[c.index]; !ok {
			rows[c.index] = d.rows(c.index)
		}
		for _, at := range rows[c.index] {
			d.tree = append(d.tree, &object{col: c, at: at, oid: slices.Concat(c.oid, at), kind: c.kind})
		}
	}
	slices.SortFunc(d.tree, func(a, b *object) int { return slices.Compare(a.oid, b.oid) })
	return d.tree
}

func (d *device) search(oid []uint32) (int, bool) {
	return slices.BinarySearchFunc(d.objects(), oid, func(o *object, oid []uint32) int { return slices.Compare(o.oid, oid) })
}

func (d *device) object(oid []uint32) *object {
	if i, ok := d.search(oid); ok {
		return d.tree[i]
	}
	return nil
}

func (d *device) next(oid []uint32) *object {
	i, found := d.search(oid)
	if found {
		i++
	}
	if i < len(d.tree) {
		return d.tree[i]
	}
	return nil
}

// setUp fills in what every device has: the system group of SNMP and the
// clock of NTCIP 1201.
func (d *device) setUp(cfg Config, kind, description string) {
	d.cfg, d.kind, d.now, d.columns = cfg, kind, time.Now, map[string]*column{}
	if d.cfg.Community == "" {
		d.cfg.Community = "public"
	}
	if d.cfg.WriteCommunity == "" {
		d.cfg.WriteCommunity = d.cfg.Community
	}
	d.started = d.clock()
	d.load("1.3.6.1", "common.txt")
	d.constant("sysDescr", description)
	d.constant("sysName", d.cfg.Name)
	d.read("sysUpTime", func([]uint32) any { return uint32(d.clock().Sub(d.started).Milliseconds() / 10) })
	d.col("sysUpTime").kind = gosnmp.TimeTicks
	d.read("globalTime", func([]uint32) any { return uint32(d.clock().Unix()) })
	d.col("globalTime").wrote = func(_ []uint32, v any) {
		d.skip = time.Unix(int64(v.(uint32)), 0).Sub(d.now())
	}
	d.read("controllerLocalTime", func([]uint32) any { return d.local(d.clock()) })
}

// local is a time the way controllers keep it: seconds since 1970 on the
// clock on the wall.
func (d *device) local(t time.Time) uint32 {
	return uint32(t.Unix() + int64(d.number("controllerStandardTimeZone")))
}
