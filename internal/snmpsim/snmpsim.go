// Package snmpsim is the SNMP side of simulated roadside equipment: a tree
// of objects, an agent that answers for it over UDP, and a log of what was
// asked. It knows nothing of the devices themselves, and shares no code
// with internal/ntcip, so that a misreading there shows up.
package snmpsim

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Object is one instance in a device's MIB. T is the device, so that
// devices of a kind can share a tree.
type Object[T any] struct {
	Name string // with its index
	OID  []uint32
	Kind gosnmp.Asn1BER
	Get  func(T) any // int, []byte, uint32, or an OID or IP address as a string; nil if it can only be written
	// Check says whether a value may be written; nil when none may.
	Check func(T, any) gosnmp.SNMPError
	Set   func(T, any)
	Tag   int // for the device's own use
}

// Tree is a set of objects in SNMP order.
type Tree[T any] struct{ objects []*Object[T] }

// NewTree sorts objects into a tree. Two with the same OID are a mistake in
// the program.
func NewTree[T any](objects []*Object[T]) *Tree[T] {
	slices.SortFunc(objects, func(a, b *Object[T]) int { return slices.Compare(a.OID, b.OID) })
	for i := 1; i < len(objects); i++ {
		if slices.Equal(objects[i-1].OID, objects[i].OID) {
			panic("two objects at " + FormatOID(objects[i].OID) + ": " + objects[i-1].Name + " and " + objects[i].Name)
		}
	}
	return &Tree[T]{objects}
}

// All returns every object in order.
func (t *Tree[T]) All() []*Object[T] { return t.objects }

func (t *Tree[T]) search(oid []uint32) (int, bool) {
	return slices.BinarySearchFunc(t.objects, oid, func(o *Object[T], oid []uint32) int { return slices.Compare(o.OID, oid) })
}

// Find returns the object at an OID, or nil.
func (t *Tree[T]) Find(oid []uint32) *Object[T] {
	if i, ok := t.search(oid); ok {
		return t.objects[i]
	}
	return nil
}

// Next returns the first object after an OID, or nil.
func (t *Tree[T]) Next(oid []uint32) *Object[T] {
	i, found := t.search(oid)
	if found {
		i++
	}
	for i < len(t.objects) && t.objects[i].Get == nil {
		i++
	}
	if i < len(t.objects) {
		return t.objects[i]
	}
	return nil
}

// ParseOID reads an OID like 1.3.6.1.
func ParseOID(s string) []uint32 {
	var out []uint32
	for _, p := range strings.Split(strings.Trim(s, "."), ".") {
		n, _ := strconv.ParseUint(p, 10, 32)
		out = append(out, uint32(n))
	}
	return out
}

// FormatOID writes an OID with a leading dot, as gosnmp does.
func FormatOID(oid []uint32) string {
	var b strings.Builder
	for _, n := range oid {
		fmt.Fprintf(&b, ".%d", n)
	}
	return b.String()
}

// Change is an object and the value to give it.
type Change[T any] struct {
	Object *Object[T]
	Value  any
}

// Exchange is a request the device got and what it answered.
type Exchange struct {
	Seq     int       `json:"seq"`
	Time    time.Time `json:"time"`
	From    string    `json:"from"`
	Request string    `json:"request"` // get, getnext, getbulk or set
	Objects []string  `json:"objects"`
	Result  string    `json:"result"` // NoError, another SNMP error, or why it stayed silent
}

const logSize = 200

// Agent answers SNMP requests for a device. Everything in it is guarded by
// Lock, which is the device's own.
type Agent[T any] struct {
	Device T
	Tree   *Tree[T]
	Lock   sync.Locker

	Community, WriteCommunity string
	V2c                       bool // also answer version 2c
	MaxPacket                 int  // longest answer in bytes

	// Awake is called before each request; the device stays silent if it
	// returns false.
	Awake func() bool
	// Commit carries out the writes of one request, all or none. Each has
	// passed its Check. It returns which was refused, or -1 when no single
	// one is to blame.
	Commit func(changes []Change[T], community string) (int, gosnmp.SNMPError)
	// Enumerations names the values of objects, for the log.
	Enumerations map[string][]string

	Loss  int // percent of requests, or of answers, that get lost
	Delay time.Duration

	log []Exchange
	seq int
}

// Serve answers requests until the context ends.
func (a *Agent[T]) Serve(ctx context.Context, conn net.PacketConn) error {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	buf := make([]byte, 65535)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return ctx.Err()
			}
			continue // such as an ICMP refusal for an earlier answer
		}
		answer, delay := a.Receive(slices.Clone(buf[:n]), from.String())
		if answer == nil {
			continue
		}
		if delay > 0 {
			time.AfterFunc(delay, func() { conn.WriteTo(answer, from) })
			continue
		}
		conn.WriteTo(answer, from)
	}
}

func decode(b []byte) (p *gosnmp.SnmpPacket, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("malformed packet: %v", x)
		}
	}()
	codec := gosnmp.GoSNMP{Version: gosnmp.Version2c, MaxOids: gosnmp.MaxOids}
	return codec.SnmpDecodePacket(b)
}

var operations = map[gosnmp.PDUType]string{gosnmp.GetRequest: "get", gosnmp.GetNextRequest: "getnext",
	gosnmp.GetBulkRequest: "getbulk", gosnmp.SetRequest: "set"}

// Receive handles one packet; a nil answer is silence.
func (a *Agent[T]) Receive(b []byte, from string) ([]byte, time.Duration) {
	a.Lock.Lock()
	defer a.Lock.Unlock()
	if !a.Awake() {
		return nil, 0
	}
	req, err := decode(b)
	if err != nil {
		a.record(from, nil, nil, "not understood")
		return nil, 0
	}
	op := operations[req.PDUType]
	// Either the request gets lost, or it is carried out and the answer is.
	lost, answerOnly := rand.IntN(100) < a.Loss, rand.IntN(2) == 0
	silent := ""
	switch {
	case op == "":
		silent = "unknown request"
	case req.Version == gosnmp.Version3 || req.Version == gosnmp.Version2c && !a.V2c:
		silent = "ignored: SNMP version " + req.Version.String()
	case op == "getbulk" && req.Version == gosnmp.Version1:
		silent = "ignored: no getbulk in version 1"
	case req.Community != a.WriteCommunity && (op == "set" || req.Community != a.Community):
		silent = "ignored: wrong community"
	case lost && !answerOnly:
		silent = "lost on purpose"
	}
	if silent != "" {
		a.record(from, req, nil, silent)
		return nil, 0
	}
	res := a.answer(req)
	out, err := res.MarshalMsg()
	if err != nil || len(out) > a.MaxPacket {
		if op == "getbulk" {
			// A bulk answer is cut short instead.
			for len(res.Variables) > 1 && (err != nil || len(out) > a.MaxPacket) {
				res.Variables = res.Variables[:len(res.Variables)*3/4]
				out, err = res.MarshalMsg()
			}
		} else {
			res.Error, res.ErrorIndex, res.Variables = gosnmp.TooBig, 0, req.Variables
			out, err = res.MarshalMsg()
		}
	}
	if err != nil {
		a.record(from, req, nil, "could not answer: "+err.Error())
		return nil, 0
	}
	if lost {
		a.record(from, req, res, "answer lost on purpose")
		return nil, 0
	}
	a.record(from, req, res, "")
	return out, a.Delay
}

func (a *Agent[T]) answer(req *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
	res := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse, RequestID: req.RequestID}
	fail := func(i int, code gosnmp.SNMPError) *gosnmp.SnmpPacket {
		if req.Version == gosnmp.Version1 {
			// Version 1 has no words for "exists, but can't be written".
			if code == gosnmp.NotWritable {
				code = gosnmp.NoSuchName
			}
		} else if code == gosnmp.BadValue {
			code = gosnmp.WrongValue
		} else if code == gosnmp.NoSuchName {
			code = gosnmp.NotWritable
		}
		res.Error, res.ErrorIndex, res.Variables = code, uint8(i+1), req.Variables
		return res
	}
	add := func(o *Object[T]) {
		res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: FormatOID(o.OID), Type: o.Kind, Value: o.Get(a.Device)})
	}
	switch req.PDUType {
	case gosnmp.SetRequest:
		if i, code := a.write(req); code != gosnmp.NoError {
			return fail(i, code)
		}
		res.Variables = req.Variables
		return res
	case gosnmp.GetBulkRequest:
		fixed := min(int(req.NonRepeaters), len(req.Variables))
		for i, v := range req.Variables {
			at, times := ParseOID(v.Name), 1
			if i >= fixed {
				times = min(int(req.MaxRepetitions), 100)
			}
			for range times {
				o := a.Tree.Next(at)
				if o == nil {
					res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: FormatOID(at), Type: gosnmp.EndOfMibView})
					break
				}
				add(o)
				at = o.OID
			}
		}
		return res
	}
	for i, v := range req.Variables {
		oid := ParseOID(v.Name)
		o, missing := a.Tree.Find(oid), gosnmp.NoSuchObject
		if req.PDUType == gosnmp.GetNextRequest {
			o, missing = a.Tree.Next(oid), gosnmp.EndOfMibView
		}
		switch {
		case o != nil && o.Get != nil:
			add(o)
		case req.Version == gosnmp.Version1:
			return fail(i, gosnmp.NoSuchName)
		default:
			res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: missing})
		}
	}
	return res
}

func (a *Agent[T]) write(req *gosnmp.SnmpPacket) (int, gosnmp.SNMPError) {
	var changes []Change[T]
	for i, v := range req.Variables {
		o := a.Tree.Find(ParseOID(v.Name))
		if o == nil {
			return i, gosnmp.NoSuchName
		}
		if o.Check == nil {
			return i, gosnmp.NotWritable
		}
		x, ok := value(o.Kind, v)
		if !ok {
			return i, gosnmp.BadValue
		}
		if slices.ContainsFunc(changes, func(c Change[T]) bool { return c.Object == o }) {
			return i, gosnmp.GenErr
		}
		if code := o.Check(a.Device, x); code != gosnmp.NoError {
			return i, code
		}
		changes = append(changes, Change[T]{o, x})
	}
	return a.Commit(changes, req.Community)
}

// value reads what a request wants to set, if it has the right type.
func value(kind gosnmp.Asn1BER, v gosnmp.SnmpPDU) (any, bool) {
	if v.Type != kind {
		return nil, false
	}
	switch kind {
	case gosnmp.Integer:
		n := gosnmp.ToBigInt(v.Value).Int64()
		return int(n), n >= -1<<31 && n < 1<<32
	case gosnmp.Counter32:
		return uint32(gosnmp.ToBigInt(v.Value).Uint64()), true
	case gosnmp.OctetString:
		b, ok := v.Value.([]byte)
		if s, is := v.Value.(string); is {
			b, ok = []byte(s), true
		}
		return b, ok
	case gosnmp.ObjectIdentifier, gosnmp.IPAddress:
		x, ok := v.Value.(string)
		return x, ok
	}
	return nil, false
}

// Since returns the exchanges after the one with that number.
func (a *Agent[T]) Since(seq int) []Exchange {
	i, _ := slices.BinarySearchFunc(a.log, seq+1, func(e Exchange, n int) int { return e.Seq - n })
	return slices.Clone(a.log[i:])
}

func (a *Agent[T]) record(from string, req, res *gosnmp.SnmpPacket, result string) {
	a.seq++
	e := Exchange{Seq: a.seq, Time: time.Now(), From: from, Objects: []string{}, Result: result}
	vars := []gosnmp.SnmpPDU{}
	if req != nil {
		e.Request, vars = operations[req.PDUType], req.Variables
	}
	if res != nil {
		if e.Result = res.Error.String(); e.Result == "NoError" {
			vars = res.Variables
		} else if i := int(res.ErrorIndex); i > 0 && i <= len(req.Variables) {
			e.Result += " for " + a.describe(req.Variables[i-1], false)
		}
		if result != "" {
			e.Result += ", " + result
		}
	}
	for i, v := range vars {
		if i == 24 {
			e.Objects = append(e.Objects, fmt.Sprintf("and %d more", len(vars)-i))
			break
		}
		e.Objects = append(e.Objects, a.describe(v, res != nil && (res.Error == gosnmp.NoError || req.PDUType == gosnmp.SetRequest)))
	}
	if a.log = append(a.log, e); len(a.log) > logSize {
		a.log = slices.Delete(a.log, 0, len(a.log)-logSize)
	}
}

func (a *Agent[T]) describe(v gosnmp.SnmpPDU, withValue bool) string {
	name := strings.TrimPrefix(v.Name, ".")
	if o := a.Tree.Find(ParseOID(v.Name)); o != nil {
		name = o.Name
	} else if withValue && v.Type == gosnmp.NoSuchObject {
		return name + " (no such object)"
	}
	if !withValue {
		return name
	}
	base, _, _ := strings.Cut(name, ".")
	switch x := v.Value.(type) {
	case []byte:
		for _, c := range x {
			if c < 0x20 || c > 0x7e {
				return fmt.Sprintf("%s = % X", name, x)
			}
		}
		return fmt.Sprintf("%s = %q", name, x)
	case int:
		if names := a.Enumerations[base]; x > 0 && x < len(names) {
			return fmt.Sprintf("%s = %s (%d)", name, names[x], x)
		}
	}
	return fmt.Sprintf("%s = %v", name, v.Value)
}
