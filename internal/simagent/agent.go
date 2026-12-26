package simagent

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
)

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

// Agent answers SNMP requests for a device.
type Agent struct {
	// Mu guards the device. The agent holds it while it handles a request.
	Mu sync.Mutex
	// Objects gives the tree, sorted. It is asked again for each request.
	Objects func() Tree
	// Update brings the device up to now; false when it is off.
	Update func() bool
	// Refuse, if set, can turn down a write whatever the object.
	Refuse func(name string) gosnmp.SNMPError

	// Community and WriteCommunity are for versions 1 and 2c, which the
	// agent speaks with V1 and V2c.
	V1, V2c                   bool
	Community, WriteCommunity string
	User                      *User // for version 3, which it speaks with a user

	// MaxPacket is the longest answer it sends.
	MaxPacket int
	// Enumerations are names of values, from 0, by object.
	Enumerations map[string][]string

	silent bool
	loss   int // percent
	delay  time.Duration
	log    []Exchange
	seq    int
}

// Serve answers requests until the context ends.
func (a *Agent) Serve(ctx context.Context, conn net.PacketConn) error {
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
		answer, delay := a.receive(slices.Clone(buf[:n]), from.String())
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

// receive handles one packet; a nil answer is silence.
func (a *Agent) receive(b []byte, from string) ([]byte, time.Duration) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if !a.Update() || a.silent {
		return nil, 0
	}
	var secure *message
	seal := func(b []byte) ([]byte, error) { return b, nil }
	if isVersion3(b) {
		if a.User == nil {
			a.record(from, nil, nil, "ignored: SNMP version 3")
			return nil, 0
		}
		m, report, why := a.User.open(b)
		if why != "" {
			a.record(from, nil, nil, why)
			return report, a.delay
		}
		// Inside is the same request as in version 2c.
		secure, b, seal = m, m.asVersion2(), m.seal
	}
	req, err := decode(b)
	if err != nil {
		a.record(from, nil, nil, "not understood")
		return nil, 0
	}
	op := operations[req.PDUType]
	// Either the request gets lost, or it is carried out and the answer is.
	lost, answerOnly := rand.IntN(100) < a.loss, rand.IntN(2) == 0
	silent := ""
	switch {
	case op == "":
		silent = "unknown request"
	case secure != nil:
	case req.Version == gosnmp.Version1 && !a.V1 || req.Version == gosnmp.Version2c && !a.V2c:
		silent = "ignored: SNMP version " + req.Version.String()
	case op == "getbulk" && req.Version == gosnmp.Version1:
		silent = "ignored: no getbulk in version 1"
	case req.Community != a.WriteCommunity && (op == "set" || req.Community != a.Community):
		silent = "ignored: wrong community"
	}
	if silent == "" && lost && !answerOnly {
		silent = "lost on purpose"
	}
	if silent != "" {
		a.record(from, req, nil, silent)
		return nil, 0
	}
	res := a.answer(req)
	marshal := func() ([]byte, error) {
		b, err := res.MarshalMsg()
		if err != nil {
			return nil, err
		}
		return seal(b)
	}
	out, err := marshal()
	if err != nil || len(out) > a.MaxPacket {
		if op == "getbulk" {
			// A bulk answer is cut short instead.
			for len(res.Variables) > 1 && (err != nil || len(out) > a.MaxPacket) {
				res.Variables = res.Variables[:len(res.Variables)*3/4]
				out, err = marshal()
			}
		} else {
			res.Error, res.ErrorIndex, res.Variables = gosnmp.TooBig, 0, req.Variables
			out, err = marshal()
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
	return out, a.delay
}

var operations = map[gosnmp.PDUType]string{gosnmp.GetRequest: "get", gosnmp.GetNextRequest: "getnext",
	gosnmp.GetBulkRequest: "getbulk", gosnmp.SetRequest: "set"}

func (a *Agent) answer(req *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
	res := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse, RequestID: req.RequestID}
	fail := func(i int, code gosnmp.SNMPError) *gosnmp.SnmpPacket {
		switch {
		case req.Version == gosnmp.Version1 && code == gosnmp.NotWritable:
			// Version 1 has no words for "exists, but can't be written".
			code = gosnmp.NoSuchName
		case req.Version != gosnmp.Version1 && code == gosnmp.BadValue:
			code = gosnmp.WrongValue
		case req.Version != gosnmp.Version1 && code == gosnmp.NoSuchName:
			code = gosnmp.NoCreation
		}
		res.Error, res.ErrorIndex, res.Variables = code, uint8(i+1), req.Variables
		return res
	}
	if req.PDUType == gosnmp.SetRequest {
		i, code := a.write(req.Variables)
		if code != gosnmp.NoError {
			return fail(i, code)
		}
		res.Variables = req.Variables
		return res
	}
	add := func(o *Object) {
		res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: FormatOID(o.OID), Type: o.Kind, Value: o.Get()})
	}
	tree := a.Objects()
	if req.PDUType == gosnmp.GetBulkRequest {
		fixed := min(int(req.NonRepeaters), len(req.Variables))
		for i, v := range req.Variables {
			at := ParseOID(v.Name)
			times := 1
			if i >= fixed {
				times = min(int(req.MaxRepetitions), 100)
			}
			for range times {
				o := tree.next(at)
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
		o, missing := tree.find(oid), gosnmp.NoSuchObject
		if req.PDUType == gosnmp.GetNextRequest {
			o, missing = tree.next(oid), gosnmp.EndOfMibView
		}
		switch {
		case o != nil:
			add(o)
		case req.Version == gosnmp.Version1:
			return fail(i, gosnmp.NoSuchName)
		default:
			res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: missing})
		}
	}
	return res
}

func (t Tree) search(oid []uint32) (int, bool) {
	return slices.BinarySearchFunc(t, oid, func(o *Object, oid []uint32) int { return slices.Compare(o.OID, oid) })
}

func (t Tree) find(oid []uint32) *Object {
	if i, ok := t.search(oid); ok {
		return t[i]
	}
	return nil
}

func (t Tree) next(oid []uint32) *Object {
	i, found := t.search(oid)
	if found {
		i++
	}
	if i < len(t) {
		return t[i]
	}
	return nil
}

// write sets all the objects in a request, or none: each is checked before
// the first is changed. It returns which one was refused.
func (a *Agent) write(vars []gosnmp.SnmpPDU) (int, gosnmp.SNMPError) {
	type change struct {
		o *Object
		v any
	}
	var changes []change
	tree := a.Objects()
	for i, v := range vars {
		o := tree.find(ParseOID(v.Name))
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
		if slices.ContainsFunc(changes, func(c change) bool { return c.o == o }) {
			return i, gosnmp.GenErr
		}
		if a.Refuse != nil {
			if code := a.Refuse(o.Name); code != gosnmp.NoError {
				return i, code
			}
		}
		if code := o.Check(x); code != gosnmp.NoError {
			return i, code
		}
		changes = append(changes, change{o, x})
	}
	for _, c := range changes {
		c.o.Set(c.v)
	}
	a.Update()
	return 0, gosnmp.NoError
}

// value reads what a request wants to set, if it has the right type.
func value(kind gosnmp.Asn1BER, v gosnmp.SnmpPDU) (any, bool) {
	if v.Type != kind {
		return nil, false
	}
	switch kind {
	case gosnmp.Integer:
		n := gosnmp.ToBigInt(v.Value).Int64()
		return int(int32(uint32(n))), n >= -1<<31 && n < 1<<32
	case gosnmp.Counter32:
		return uint32(gosnmp.ToBigInt(v.Value).Uint64()), true
	case gosnmp.OctetString:
		b, ok := v.Value.([]byte)
		if s, is := v.Value.(string); is {
			b, ok = []byte(s), true
		}
		return b, ok
	case gosnmp.ObjectIdentifier:
		x, ok := v.Value.(string)
		return x, ok
	}
	return nil, false
}

// record keeps an exchange for the web page.
func (a *Agent) record(from string, req, res *gosnmp.SnmpPacket, result string) {
	a.seq++
	e := Exchange{Seq: a.seq, Time: time.Now(), From: from, Objects: []string{}, Result: result}
	vars := []gosnmp.SnmpPDU{}
	if req != nil {
		e.Request, vars = operations[req.PDUType], req.Variables
	}
	if res != nil {
		if e.Result = res.Error.String(); res.Error == gosnmp.NoError {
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

func (a *Agent) describe(v gosnmp.SnmpPDU, withValue bool) string {
	name := strings.TrimPrefix(v.Name, ".")
	if o := a.Objects().find(ParseOID(v.Name)); o != nil {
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
			if c < 0x20 || c >= 0x7f {
				return fmt.Sprintf("%s = % X", name, x)
			}
		}
		return fmt.Sprintf("%s = %q", name, x)
	case int:
		if names := a.Enumerations[base]; x >= 0 && x < len(names) && names[x] != "" {
			return fmt.Sprintf("%s = %s (%d)", name, names[x], x)
		}
	}
	return fmt.Sprintf("%s = %v", name, v.Value)
}
