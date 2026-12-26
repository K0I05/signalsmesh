// Package trafficsim simulates roadside equipment that measures and meters
// traffic, for testing software that reads it: vehicle detectors (NTCIP
// 1209), data collection stations (1206) and ramp meters (1207). Each is a
// strict SNMP agent over simulated vehicles, and has a web page where it can
// be broken. It deliberately shares no code with the client in
// internal/ntcip, so that a misreading of a standard in one of them shows.
package trafficsim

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

// Config is how a simulated device is set up. Zero values give a usual one.
type Config struct {
	Name           string
	Version        int    // of its NTCIP standard: 1 (default) or, for detectors and ramp meters, 2
	Lanes          int    // lanes of traffic, 1 to 8; default 4, or 2 metered lanes on a ramp
	Community      string // to read; default public
	WriteCommunity string // to write; default Community
	V2c            bool   // also answer SNMP version 2c
	Seed           uint64 // of the traffic; 0 for a different one each time

	Period time.Duration // of the samples of a detector (default 20s) or the counts of a station (15m)

	OER     bool // the station's data files use OER instead of BER
	FTPUser string
	FTPPass string
}

// device is what the simulated devices share: a clock that can be moved on,
// the objects and the SNMP agent.
type device struct {
	mu   sync.Mutex
	cfg  Config
	kind string
	now  func() time.Time
	skip time.Duration

	columns map[string]*column
	order   []*column
	rows    func(index string) [][]uint32 // the rows a table has now
	tree    []*object
	stale   bool
	advance func(now time.Time)

	started time.Time
	silent  bool
	loss    int
	delay   time.Duration
	seq     int
	log     []Exchange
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

const (
	logSize   = 200
	maxPacket = 1472 // what fits one Ethernet frame
)

func (d *device) clock() time.Time { return d.now().Add(d.skip) }

// catchUp brings the simulation to the present.
func (d *device) catchUp() { d.advance(d.clock()) }

// SetClock replaces the clock, for tests.
func (d *device) SetClock(now func() time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.now = now
}

// Serve answers SNMP requests until the context ends.
func (d *device) Serve(ctx context.Context, conn net.PacketConn) error {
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
		answer, delay := d.receive(slices.Clone(buf[:n]), from.String())
		switch {
		case answer == nil:
		case delay > 0:
			time.AfterFunc(delay, func() { conn.WriteTo(answer, from) })
		default:
			conn.WriteTo(answer, from)
		}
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
func (d *device) receive(b []byte, from string) ([]byte, time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catchUp()
	if d.silent {
		return nil, 0
	}
	req, err := decode(b)
	if err != nil {
		d.record(from, nil, nil, "not understood")
		return nil, 0
	}
	op := operations[req.PDUType]
	// Either the request gets lost, or it is carried out and the answer is.
	lost, answerOnly := rand.IntN(100) < d.loss, rand.IntN(2) == 0
	silent := ""
	switch {
	case op == "":
		silent = "unknown request"
	case req.Version == gosnmp.Version3 || req.Version == gosnmp.Version2c && !d.cfg.V2c:
		silent = "ignored: SNMP version " + req.Version.String()
	case op == "getbulk" && req.Version == gosnmp.Version1:
		silent = "ignored: no getbulk in version 1"
	case req.Community != d.cfg.WriteCommunity && (op == "set" || req.Community != d.cfg.Community):
		silent = "ignored: wrong community"
	case lost && !answerOnly:
		silent = "lost on purpose"
	}
	if silent != "" {
		d.record(from, req, nil, silent)
		return nil, 0
	}
	res := d.answer(req)
	out, err := res.MarshalMsg()
	for op == "getbulk" && len(res.Variables) > 1 && (err != nil || len(out) > maxPacket) {
		res.Variables = res.Variables[:len(res.Variables)*3/4] // a bulk answer is cut short instead
		out, err = res.MarshalMsg()
	}
	if err != nil || len(out) > maxPacket {
		res.Error, res.ErrorIndex, res.Variables = gosnmp.TooBig, 0, req.Variables
		if out, err = res.MarshalMsg(); err != nil {
			d.record(from, req, nil, "could not answer: "+err.Error())
			return nil, 0
		}
	}
	if lost {
		d.record(from, req, res, "answer lost on purpose")
		return nil, 0
	}
	d.record(from, req, res, "")
	return out, d.delay
}

var operations = map[gosnmp.PDUType]string{gosnmp.GetRequest: "get", gosnmp.GetNextRequest: "getnext",
	gosnmp.GetBulkRequest: "getbulk", gosnmp.SetRequest: "set"}

func (d *device) answer(req *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
	res := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse, RequestID: req.RequestID}
	fail := func(i int, code gosnmp.SNMPError) *gosnmp.SnmpPacket {
		if req.Version == gosnmp.Version1 {
			if code == gosnmp.NotWritable {
				code = gosnmp.NoSuchName // version 1 has no other words for it
			}
		} else if code == gosnmp.BadValue {
			code = gosnmp.WrongValue
		} else if code == gosnmp.NoSuchName {
			code = gosnmp.NotWritable
		}
		res.Error, res.ErrorIndex, res.Variables = code, uint8(i+1), req.Variables
		return res
	}
	if req.PDUType == gosnmp.SetRequest {
		if i, code := d.write(req.Variables); code != gosnmp.NoError {
			return fail(i, code)
		}
		res.Variables = req.Variables
		return res
	}
	add := func(o *object) {
		res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: formatOID(o.oid), Type: o.kind, Value: o.get()})
	}
	if req.PDUType == gosnmp.GetBulkRequest {
		fixed := min(int(req.NonRepeaters), len(req.Variables))
		for i, v := range req.Variables {
			at, times := parseOID(v.Name), 1
			if i >= fixed {
				times = min(int(req.MaxRepetitions), 100)
			}
			for range times {
				o := d.next(at)
				if o == nil {
					res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: formatOID(at), Type: gosnmp.EndOfMibView})
					break
				}
				add(o)
				at = o.oid
			}
		}
		return res
	}
	for i, v := range req.Variables {
		oid := parseOID(v.Name)
		o, missing := d.object(oid), gosnmp.NoSuchObject
		if req.PDUType == gosnmp.GetNextRequest {
			o, missing = d.next(oid), gosnmp.EndOfMibView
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

// write sets all the objects in a request, or none: each is checked before
// the first is changed. It returns which one was refused.
func (d *device) write(vars []gosnmp.SnmpPDU) (int, gosnmp.SNMPError) {
	type change struct {
		o *object
		v any
	}
	var changes []change
	for i, v := range vars {
		o := d.object(parseOID(v.Name))
		switch {
		case o == nil:
			return i, gosnmp.NoSuchName
		case !o.col.writable:
			return i, gosnmp.NotWritable
		}
		x, ok := value(o.kind, v)
		if !ok || !o.col.accepts(x) {
			return i, gosnmp.BadValue
		}
		if slices.ContainsFunc(changes, func(c change) bool { return c.o == o }) {
			return i, gosnmp.GenErr
		}
		if o.col.check != nil {
			if code := o.col.check(o.at, x); code != gosnmp.NoError {
				return i, code
			}
		}
		changes = append(changes, change{o, x})
	}
	for _, c := range changes {
		c.o.col.store(c.o.at, c.v)
	}
	// Only now, so that it finds the others of the request in place.
	for _, c := range changes {
		if c.o.col.wrote != nil {
			c.o.col.wrote(c.o.at, c.v)
		}
	}
	d.catchUp()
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
		if s, is := v.Value.(string); is {
			return []byte(s), true
		}
		b, ok := v.Value.([]byte)
		return b, ok
	case gosnmp.ObjectIdentifier:
		x, ok := v.Value.(string)
		return x, ok
	}
	return nil, false
}

// record keeps an exchange for the web page.
func (d *device) record(from string, req, res *gosnmp.SnmpPacket, result string) {
	d.seq++
	e := Exchange{Seq: d.seq, Time: time.Now(), From: from, Objects: []string{}, Result: result}
	vars := []gosnmp.SnmpPDU{}
	if req != nil {
		e.Request, vars = operations[req.PDUType], req.Variables
	}
	if res != nil {
		if e.Result = res.Error.String(); e.Result == "NoError" {
			vars = res.Variables
		} else if i := int(res.ErrorIndex); i > 0 && i <= len(req.Variables) {
			e.Result += " for " + d.describe(req.Variables[i-1], false)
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
		e.Objects = append(e.Objects, d.describe(v, res != nil && (res.Error == gosnmp.NoError || req.PDUType == gosnmp.SetRequest)))
	}
	if d.log = append(d.log, e); len(d.log) > logSize {
		d.log = slices.Delete(d.log, 0, len(d.log)-logSize)
	}
}

func (d *device) describe(v gosnmp.SnmpPDU, withValue bool) string {
	name := strings.TrimPrefix(v.Name, ".")
	if o := d.object(parseOID(v.Name)); o != nil {
		name = o.name()
	} else if withValue && v.Type == gosnmp.NoSuchObject {
		return name + " (no such object)"
	}
	if !withValue {
		return name
	}
	if b, ok := v.Value.([]byte); ok {
		for _, c := range b {
			if c < 0x20 || c > 0x7e {
				return fmt.Sprintf("%s = % X", name, b)
			}
		}
		return fmt.Sprintf("%s = %q", name, b)
	}
	return fmt.Sprintf("%s = %v", name, v.Value)
}
