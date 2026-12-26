// Package simagent is what the simulated roadside devices smlight and smrsu
// have in common: an SNMP agent (versions 1, 2c and 3) over a tree of
// objects, and a web page to watch and break the device. It shares no code
// with internal/ntcip on purpose, so that a mistake in one shows up against
// the other.
package simagent

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// Object is one instance in the MIB. A write is first checked, together
// with everything else in its request, and then carried out.
type Object struct {
	Name  string // with its index
	OID   []uint32
	Kind  gosnmp.Asn1BER
	Get   func() any
	Check func(v any) gosnmp.SNMPError // nil when it is read-only
	Set   func(v any)
}

// ParseOID reads an object identifier, with or without a leading dot.
func ParseOID(s string) []uint32 {
	var out []uint32
	for _, p := range strings.Split(strings.TrimPrefix(s, "."), ".") {
		n, _ := strconv.ParseUint(p, 10, 32)
		out = append(out, uint32(n))
	}
	return out
}

// FormatOID writes one with a leading dot.
func FormatOID(o []uint32) string {
	var b strings.Builder
	for _, n := range o {
		fmt.Fprintf(&b, ".%d", n)
	}
	return b.String()
}

// Tree collects the objects of a device.
type Tree []*Object

// Sort puts the objects in SNMP order, as the agent needs them.
func (t Tree) Sort() {
	slices.SortFunc(t, func(a, b *Object) int { return slices.Compare(a.OID, b.OID) })
}

func (t *Tree) Add(oid, name string, kind gosnmp.Asn1BER, get func() any) *Object {
	o := &Object{Name: name, OID: ParseOID(oid), Kind: kind, Get: get}
	*t = append(*t, o)
	return o
}

func (t *Tree) Integer(oid, name string, get func() int) *Object {
	return t.Add(oid, name, gosnmp.Integer, func() any { return get() })
}

func (t *Tree) Constant(oid, name string, n int) *Object {
	return t.Integer(oid, name, func() int { return n })
}

func (t *Tree) Counter(oid, name string, get func() uint32) *Object {
	return t.Add(oid, name, gosnmp.Counter32, func() any { return get() })
}

func (t *Tree) Octets(oid, name string, get func() []byte) *Object {
	return t.Add(oid, name, gosnmp.OctetString, func() any { return get() })
}

// Text is a string that never changes.
func (t *Tree) Text(oid, name, s string) *Object {
	return t.Octets(oid, name, func() []byte { return []byte(s) })
}

// Variable is a number that can be set within a range.
func (t *Tree) Variable(oid, name string, p *int, low, high int) *Object {
	return t.Integer(oid, name, func() int { return *p }).Ranged(low, high, func(n int) { *p = n })
}

// String is text that can be set.
func (t *Tree) String(oid, name string, p *string, low, high int) *Object {
	return t.Octets(oid, name, func() []byte { return []byte(*p) }).Sized(low, high, func(b []byte) { *p = string(b) })
}

// Ranged lets an object be set to numbers in a range.
func (o *Object) Ranged(low, high int, set func(n int)) *Object {
	o.Check = func(v any) gosnmp.SNMPError {
		if n := v.(int); n < low || n > high {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(v any) { set(v.(int)) }
	return o
}

// Sized lets an object be set to strings of some lengths.
func (o *Object) Sized(low, high int, set func(b []byte)) *Object {
	o.Check = func(v any) gosnmp.SNMPError {
		if n := len(v.([]byte)); n < low || n > high {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(v any) { set(slices.Clone(v.([]byte))) }
	return o
}

// Also adds a condition, which gives the error of a refusal.
func (o *Object) Also(more func(v any) gosnmp.SNMPError) *Object {
	first := o.Check
	o.Check = func(v any) gosnmp.SNMPError {
		if e := first(v); e != gosnmp.NoError {
			return e
		}
		return more(v)
	}
	return o
}
