package dmssim

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Exchange is a request the sign got and what it answered.
type Exchange struct {
	Seq     int       `json:"seq"`
	Time    time.Time `json:"time"`
	From    string    `json:"from"`
	Request string    `json:"request"` // get, getnext, getbulk or set
	Objects []string  `json:"objects"`
	Result  string    `json:"result"` // NoError, another SNMP error, or why it stayed silent
}

const logSize = 200

// Serve answers SNMP requests until the context ends.
func (s *Sign) Serve(ctx context.Context, conn net.PacketConn) error {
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
		answer, delay := s.receive(slices.Clone(buf[:n]), from.String())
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
func (s *Sign) receive(b []byte, from string) ([]byte, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	if !s.online() || s.silent {
		return nil, 0
	}
	req, err := decode(b)
	if err != nil {
		s.record(from, nil, nil, "not understood")
		return nil, 0
	}
	op := operations[req.PDUType]
	// Either the request gets lost, or it is carried out and the answer is.
	lost, answerOnly := rand.IntN(100) < s.drop, rand.IntN(2) == 0
	silent := ""
	switch {
	case op == "":
		silent = "unknown request"
	case req.Version == gosnmp.Version3 || req.Version == gosnmp.Version2c && !s.cfg.V2c:
		silent = "ignored: SNMP version " + req.Version.String()
	case op == "getbulk" && req.Version == gosnmp.Version1:
		silent = "ignored: no getbulk in version 1"
	case req.Community != s.cfg.WriteCommunity && (op == "set" || req.Community != s.cfg.Community):
		silent = "ignored: wrong community"
	case lost && !answerOnly:
		silent = "lost on purpose"
	}
	if silent != "" {
		s.record(from, req, nil, silent)
		return nil, 0
	}
	s.lastTalk, s.commLost = s.clock(), false
	res := s.answer(req)
	out, err := res.MarshalMsg()
	if err != nil || len(out) > s.cfg.MaxPacket {
		if op == "getbulk" {
			// A bulk answer is cut short instead.
			for len(res.Variables) > 1 && (err != nil || len(out) > s.cfg.MaxPacket) {
				res.Variables = res.Variables[:len(res.Variables)*3/4]
				out, err = res.MarshalMsg()
			}
		} else {
			res.Error, res.ErrorIndex, res.Variables = gosnmp.TooBig, 0, req.Variables
			out, err = res.MarshalMsg()
		}
	}
	if err != nil {
		s.record(from, req, nil, "could not answer: "+err.Error())
		return nil, 0
	}
	if lost {
		s.record(from, req, res, "answer lost on purpose")
		return nil, 0
	}
	s.record(from, req, res, "")
	return out, s.delay
}

var operations = map[gosnmp.PDUType]string{gosnmp.GetRequest: "get", gosnmp.GetNextRequest: "getnext",
	gosnmp.GetBulkRequest: "getbulk", gosnmp.SetRequest: "set"}

func (s *Sign) answer(req *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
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
	if req.PDUType == gosnmp.SetRequest {
		i, code := s.write(req.Variables)
		if code != gosnmp.NoError {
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
			at := parseOID(v.Name)
			times := 1
			if i >= fixed {
				times = min(int(req.MaxRepetitions), 100)
			}
			for range times {
				o := s.next(at)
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
		o, missing := s.object(oid), gosnmp.NoSuchObject
		if req.PDUType == gosnmp.GetNextRequest {
			o, missing = s.next(oid), gosnmp.EndOfMibView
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

func (s *Sign) search(oid []uint32) (int, bool) {
	return slices.BinarySearchFunc(s.objects(), oid, func(o *object, oid []uint32) int { return slices.Compare(o.oid, oid) })
}

func (s *Sign) object(oid []uint32) *object {
	if i, ok := s.search(oid); ok {
		return s.tree[i]
	}
	return nil
}

func (s *Sign) next(oid []uint32) *object {
	i, found := s.search(oid)
	if found {
		i++
	}
	if i < len(s.tree) {
		return s.tree[i]
	}
	return nil
}

// write sets all the objects in a request, or none: each is checked before
// the first is changed. It returns which one was refused.
func (s *Sign) write(vars []gosnmp.SnmpPDU) (int, gosnmp.SNMPError) {
	type change struct {
		o *object
		v any
	}
	var changes []change
	for i, v := range vars {
		o := s.object(parseOID(v.Name))
		if o == nil {
			return i, gosnmp.NoSuchName
		}
		if o.check == nil {
			return i, gosnmp.NotWritable
		}
		x, ok := value(o.kind, v)
		if !ok {
			return i, gosnmp.BadValue
		}
		if slices.ContainsFunc(changes, func(c change) bool { return c.o == o }) {
			return i, gosnmp.GenErr
		}
		// On a version 2 sign under local control the network can only take
		// over. An activation has its own way of saying so.
		if s.cfg.Version > 1 && s.mode == modeLocal && o.name != "dmsControlMode" && o.name != "dmsActivateMessage" {
			return i, gosnmp.GenErr
		}
		if code := o.check(x); code != gosnmp.NoError {
			return i, code
		}
		changes = append(changes, change{o, x})
	}
	if s.cfg.Version > 1 {
		// Nor does a state go with other objects of its row, or the control
		// mode with anything.
		for i, c := range changes {
			if c.o.state && slices.ContainsFunc(changes, func(d change) bool { return d.o != c.o && (c.o.row == "" || d.o.row == c.o.row) }) {
				return i, gosnmp.GenErr
			}
		}
	}
	slices.SortStableFunc(changes, func(a, b change) int { return a.o.order - b.o.order })
	for _, c := range changes {
		c.o.set(c.v)
	}
	s.updateSchedule()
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
func (s *Sign) record(from string, req, res *gosnmp.SnmpPacket, result string) {
	s.seq++
	e := Exchange{Seq: s.seq, Time: time.Now(), From: from, Objects: []string{}, Result: result}
	vars := []gosnmp.SnmpPDU{}
	if req != nil {
		e.Request, vars = operations[req.PDUType], req.Variables
	}
	if res != nil {
		if e.Result = res.Error.String(); e.Result == "NoError" {
			vars = res.Variables
		} else if i := int(res.ErrorIndex); i > 0 && i <= len(req.Variables) {
			e.Result += " for " + s.describe(req.Variables[i-1], false)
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
		e.Objects = append(e.Objects, s.describe(v, res != nil && (res.Error == gosnmp.NoError || req.PDUType == gosnmp.SetRequest)))
	}
	if s.log = append(s.log, e); len(s.log) > logSize {
		s.log = slices.Delete(s.log, 0, len(s.log)-logSize)
	}
}

func (s *Sign) describe(v gosnmp.SnmpPDU, withValue bool) string {
	oid := parseOID(v.Name)
	name := strings.TrimPrefix(v.Name, ".")
	if o := s.object(oid); o != nil {
		name = o.name
	} else if withValue && v.Type == gosnmp.NoSuchObject {
		return name + " (no such object)"
	}
	if !withValue {
		return name
	}
	base, _, _ := strings.Cut(name, ".")
	switch x := v.Value.(type) {
	case []byte:
		printable := true
		for _, c := range x {
			printable = printable && c >= 0x20 && c != 0x7f
		}
		if strings.HasSuffix(base, "Bitmap") || strings.HasSuffix(base, "Code") || strings.HasSuffix(base, "Message") || strings.HasSuffix(base, "Map") ||
			base == "dmsMsgTableSource" || !printable {
			return fmt.Sprintf("%s = % X", name, x)
		}
		r := make([]rune, len(x))
		for i, c := range x {
			r[i] = rune(c)
		}
		return fmt.Sprintf("%s = %q", name, string(r))
	case int:
		if names := enumerations[base]; x > 0 && x < len(names) {
			return fmt.Sprintf("%s = %s (%d)", name, names[x], x)
		}
	}
	return fmt.Sprintf("%s = %v", name, v.Value)
}

var (
	tableStates = []string{"", "notUsed", "modifying", "calculatingID", "readyForUse", "inUse", "permanent", "modifyReq",
		"readyForUseReq", "notUsedReq", "unmanagedReq", "unmanaged"}
	colorSchemes = []string{"", "monochrome1bit", "monochrome8bit", "colorClassic", "color24bit"}
	syntaxNames  = []string{"", "other", "none", "unsupportedTag", "unsupportedTagValue", "textTooBig", "fontNotDefined",
		"characterNotDefined", "fieldDeviceNotExist", "fieldDeviceError", "flashRegionError", "tagConflict", "tooManyPages", "fontVersionID", "graphicID", "graphicNotDefined"}
	activateNames = []string{"", "other", "none", "priority", "underValidation", "memoryType", "messageNumber", "messageCRC",
		"syntaxMULTI", "localMode"}
	sourceNames = []string{"", "other", "local", "external", "otherCom1", "otherCom2", "otherCom3", "otherCom4", "central",
		"timebasedScheduler", "powerRecovery", "reset", "commLoss", "powerLoss", "endDuration"}
	modeNames    = []string{"", "other", "local", "external", "central", "centralOverride", "simulation"}
	enumerations = map[string][]string{
		"dmsMessageStatus":        {"", "notUsed", "modifying", "validating", "valid", "error", "modifyReq", "validateReq", "notUsedReq"},
		"dmsValidateMessageError": {"", "other", "none", "beacons", "pixelService", "syntaxMULTI"},
		"dmsControlMode":          modeNames,
		"dmsMsgSourceMode":        sourceNames,
		"dmsActivateMsgError":     activateNames,
		"dmsMultiSyntaxError":     syntaxNames,
		"pixelTestActivation":     {"", "other", "noTest", "test", "clearTable"},
		"fontStatus":              tableStates,
		"dmsGraphicStatus":        tableStates,
		"dmsColorScheme":          colorSchemes,
		"dmsGraphicType":          colorSchemes,
	}
)
