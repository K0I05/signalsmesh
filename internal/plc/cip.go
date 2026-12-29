package plc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// EtherNet/IP with tags by name: the CIP services Read Tag and Write Tag, in
// unconnected messages. Through a ControlLogix chassis they are wrapped in an
// Unconnected Send to the slot of the CPU.

const (
	eipRegister = 0x65
	eipSend     = 0x6F

	cipReadTag  = 0x4C
	cipWriteTag = 0x4D
	cipMultiple = 0x0A
	cipSend     = 0x52

	// What one message may hold, either way. PLCs take 504 bytes in all.
	cipRoom = 440
	// The longest answer about one number: header, type and 8 bytes, and its
	// place in the list.
	cipAnswer = 4 + 2 + 8 + 2
)

var (
	messageRouter     = []byte{2, 0x20, 2, 0x24, 1} // class 2, instance 1, with its length
	connectionManager = []byte{2, 0x20, 6, 0x24, 1}

	cipTypes = map[uint16]string{0xC1: Bool, 0xC2: "int8", 0xC3: "int16", 0xC4: "int32", 0xC5: "int64",
		0xC6: "uint8", 0xC7: "uint16", 0xC8: "uint32", 0xC9: "uint64", 0xCA: "float32", 0xCB: "float64",
		0xD1: "uint8", 0xD2: "uint16", 0xD3: "uint32", 0xD4: "uint64"}
)

type cipClient struct {
	mu sync.Mutex
	link
	route   []byte // from the EtherNet module to the CPU
	session uint32
	single  bool // it does not take several requests in one message
	context uint64
}

var cipName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?::[A-Za-z0-9_]+)*$`)

// parseCIP turns Program:Main.Tank[2].Level into a path. A number at the end
// is a bit of a whole number.
func (t *Tag) parseCIP() error {
	parts := strings.Split(strings.TrimSpace(t.Address), ".")
	if n := len(parts); n > 1 {
		if b, err := strconv.ParseUint(parts[n-1], 10, 8); err == nil {
			if b > 63 {
				return errors.New("bits are numbered 0 to 63")
			}
			if t.Type != "" {
				return fmt.Errorf("a bit is bool, not %s", t.Type)
			}
			t.bit, t.Type, parts = int(b), Bool, parts[:n-1]
		}
	}
	for _, p := range parts {
		name, index, indexed := strings.Cut(p, "[")
		if !cipName.MatchString(name) || len(name) > 255 {
			return fmt.Errorf("%w: write a tag like Level, Tank[2].Level or Program:Main.Level", badAddress)
		}
		t.path = append(append(t.path, 0x91, byte(len(name))), name...)
		if len(name)%2 == 1 {
			t.path = append(t.path, 0)
		}
		if !indexed {
			continue
		}
		index, ok := strings.CutSuffix(index, "]")
		numbers := strings.Split(index, ",")
		if !ok || len(numbers) > 3 {
			return fmt.Errorf("%w: an index is written [5] or [1,2]", badAddress)
		}
		for _, s := range numbers {
			i, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
			switch {
			case err != nil:
				return fmt.Errorf("%w: %q is not an index", badAddress, s)
			case i < 256:
				t.path = append(t.path, 0x28, byte(i))
			case i < 65536:
				t.path = binary.LittleEndian.AppendUint16(append(t.path, 0x29, 0), uint16(i))
			default:
				t.path = binary.LittleEndian.AppendUint32(append(t.path, 0x2A, 0), uint32(i))
			}
		}
	}
	if len(t.path) > 400 {
		return errors.New("the name is too long")
	}
	return nil
}

// request is a CIP service on a tag.
func (t *Tag) request(service byte, data ...byte) []byte {
	return append(append([]byte{service, byte(len(t.path) / 2)}, t.path...), data...)
}

func (c *cipClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
}

func (c *cipClient) connect() error { return c.open(c.hello) }

func (c *cipClient) hello() error {
	c.session = 0
	_, err := c.encapsulated(eipRegister, []byte{1, 0, 0, 0})
	return err
}

// encapsulated sends one EtherNet/IP command and returns the data of its
// answer.
func (c *cipClient) encapsulated(command uint16, data []byte) ([]byte, error) {
	c.context++
	req := binary.LittleEndian.AppendUint16(nil, command)
	req = binary.LittleEndian.AppendUint16(req, uint16(len(data)))
	req = binary.LittleEndian.AppendUint32(req, c.session)
	req = binary.LittleEndian.AppendUint32(req, 0)
	req = binary.LittleEndian.AppendUint64(req, c.context)
	req = binary.LittleEndian.AppendUint32(req, 0)
	return c.exchange(append(req, data...), func(r io.Reader) ([]byte, error) {
		var h [24]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		b := make([]byte, binary.LittleEndian.Uint16(h[2:]))
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		if status := binary.LittleEndian.Uint32(h[8:]); status != 0 {
			return nil, fmt.Errorf("ethernet/ip: the PLC refused the message (status %d)", status)
		}
		if binary.LittleEndian.Uint16(h[:]) != command || binary.LittleEndian.Uint64(h[12:]) != c.context {
			return nil, errors.New("ethernet/ip: unexpected answer")
		}
		if command == eipRegister {
			c.session = binary.LittleEndian.Uint32(h[4:])
		}
		return b, nil
	})
}

// answer is a CIP reply.
type answer struct {
	service, status byte
	extended        uint16
	data            []byte
}

func parseAnswer(b []byte) (answer, error) {
	if len(b) < 4 || len(b) < 4+2*int(b[3]) {
		return answer{}, errors.New("ethernet/ip: malformed answer")
	}
	a := answer{service: b[0] &^ 0x80, status: b[2], data: b[4+2*int(b[3]):]}
	if b[3] > 0 {
		a.extended = binary.LittleEndian.Uint16(b[4:])
	}
	return a, nil
}

func (a answer) err() error {
	switch {
	case a.status == 0:
		return nil
	case a.service == cipSend || a.status == 1:
		return refuse("no PLC answers in that slot (error %02x, %04x)", a.status, a.extended)
	case a.status == 0x04:
		return refuse("the PLC has no tag of that name, or does not let others see it")
	case a.status == 0x05:
		return refuse("the PLC has no such tag or index")
	case a.status == 0x06:
		return refuse("it is too big for one message; name one of its members")
	case a.status == 0x0F:
		return refuse("the PLC does not allow access to it")
	case a.status == 0xFF && a.extended == 0x2105:
		return refuse("the index is past the end")
	case a.status == 0xFF && a.extended == 0x2107:
		return refuse("the tag has another type now")
	}
	return refuse("the PLC refused the request (error %02x, %04x)", a.status, a.extended)
}

// send delivers one CIP request to the CPU.
func (c *cipClient) send(req []byte) (answer, error) {
	want := req[0]
	if c.route != nil {
		w := append([]byte{cipSend}, connectionManager...)
		w = append(w, 7, 20) // give up after 20 times 128 ms
		w = binary.LittleEndian.AppendUint16(w, uint16(len(req)))
		if w = append(w, req...); len(req)%2 == 1 {
			w = append(w, 0)
		}
		req = append(append(w, byte(len(c.route)/2), 0), c.route...)
	}
	// An empty address and the message, for the interface handle 0.
	data := []byte{0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0xB2, 0}
	data = binary.LittleEndian.AppendUint16(data, uint16(len(req)))
	b, err := c.encapsulated(eipSend, append(data, req...))
	if err != nil {
		return answer{}, err
	}
	bad := errors.New("ethernet/ip: malformed answer")
	if len(b) < 8 {
		c.drop()
		return answer{}, bad
	}
	items := int(binary.LittleEndian.Uint16(b[6:]))
	for b = b[8:]; items > 0 && len(b) >= 4; items-- {
		typ, n := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			break
		}
		if typ == 0xB2 {
			a, err := parseAnswer(b[4 : 4+n])
			if err != nil || a.service != want && a.service != cipSend {
				break
			}
			return a, nil
		}
		b = b[4+n:]
	}
	c.drop()
	return answer{}, bad
}

func (c *cipClient) Read(tags []*Tag) ([]Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return nil, err
	}
	out := make([]Result, len(tags))
	for first := 0; first < len(tags); {
		n, asked, answered := 0, 0, 0
		for _, t := range tags[first:] {
			asked, answered = asked+len(t.path)+6, answered+cipAnswer
			if n > 0 && (max(asked, answered) > cipRoom || c.single) {
				break
			}
			n++
		}
		if err := c.readSome(tags[first:first+n], out[first:]); err != nil {
			return nil, err
		}
		first += n
	}
	return out, nil
}

// readSome reads what fits one message.
func (c *cipClient) readSome(tags []*Tag, out []Result) error {
	if len(tags) > 1 && !c.single {
		list := binary.LittleEndian.AppendUint16(nil, uint16(len(tags)))
		at := 2 + 2*len(tags)
		var reqs []byte
		for _, t := range tags {
			list = binary.LittleEndian.AppendUint16(list, uint16(at+len(reqs)))
			reqs = append(reqs, t.request(cipReadTag, 1, 0)...)
		}
		a, err := c.send(slices.Concat([]byte{cipMultiple}, messageRouter, list, reqs))
		if err != nil {
			return err
		}
		if a.service == cipMultiple && (a.status == 0 || a.status == 0x1E) { // 1E: some of them failed
			if answers, ok := splitAnswers(a.data, len(tags)); ok {
				for i, t := range tags {
					out[i].Value, out[i].Err = t.take(answers[i])
				}
				return nil
			}
		}
		if a.service == cipMultiple && a.status == 0x08 {
			c.single = true // it has no such service
		}
	}
	for i, t := range tags {
		if err := c.connect(); err != nil {
			return err
		}
		a, err := c.send(t.request(cipReadTag, 1, 0))
		if err != nil {
			return err
		}
		out[i].Value, out[i].Err = t.take(a)
	}
	return nil
}

func splitAnswers(b []byte, n int) ([]answer, bool) {
	if len(b) < 2+2*n || int(binary.LittleEndian.Uint16(b)) != n {
		return nil, false
	}
	out := make([]answer, n)
	for i := range out {
		from, to := int(binary.LittleEndian.Uint16(b[2+2*i:])), len(b)
		if i+1 < n {
			to = int(binary.LittleEndian.Uint16(b[4+2*i:]))
		}
		if from > to || to > len(b) {
			return nil, false
		}
		a, err := parseAnswer(b[from:to])
		if err != nil || a.service != cipReadTag {
			return nil, false
		}
		out[i] = a
	}
	return out, true
}

// cipType is the type in the answer to a read, and the value behind it. The
// PLC does not say that a word holds decimal digits; the tag does.
func (t *Tag) cipType(a answer) (uint16, string, []byte, error) {
	if err := a.err(); err != nil {
		return 0, "", nil, err
	}
	if len(a.data) < 2 {
		return 0, "", nil, refuse("ethernet/ip: malformed answer")
	}
	code := binary.LittleEndian.Uint16(a.data)
	switch code {
	case 0x02A0:
		return 0, "", nil, refuse("it is a structure or text; name one of its members")
	case 0xD3:
		if t.dwords {
			break
		}
		return 0, "", nil, refuse("it is an array of BOOL, which is not supported; copy the bit to a tag of its own")
	}
	typ := cipTypes[code]
	if typ == "" {
		return 0, "", nil, refuse("values of type %04x are not supported", code)
	}
	if t.Type != "" && t.Type != Bool {
		if sizes[typ] != sizes[t.Type] || typ[0] == 'f' {
			return 0, "", nil, refuse("a %s cannot hold a %s", typ, t.Type)
		}
		typ = t.Type
	}
	return code, typ, a.data[2:], nil
}

// take reads the value in an answer.
func (t *Tag) take(a answer) (any, error) {
	_, typ, b, err := t.cipType(a)
	if err != nil {
		return nil, err
	}
	if typ == Bool {
		if t.bit >= 0 {
			return nil, refuse("the tag is a single bit already")
		}
		if len(b) < 1 {
			return nil, refuse("ethernet/ip: malformed answer")
		}
		return b[0] != 0, nil
	}
	size := sizes[typ]
	if len(b) < size {
		return nil, refuse("ethernet/ip: malformed answer")
	}
	b = b[:size]
	if t.bit >= 0 {
		if typ[0] == 'f' || t.bit >= 8*size {
			return nil, refuse("a %s has no bit %d", typ, t.bit)
		}
		return b[t.bit/8]>>(t.bit%8)&1 == 1, nil
	}
	return number(typ, t.arrange(b))
}

func (c *cipClient) Write(t *Tag, value any) error {
	if err := t.CanWrite(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return err
	}
	// A write has to name the type that the tag has now.
	a, err := c.send(t.request(cipReadTag, 1, 0))
	if err != nil {
		return err
	}
	code, typ, now, err := t.cipType(a)
	if err != nil {
		return err
	}
	var raw []byte
	switch v := value.(type) {
	case bool:
		if typ != Bool {
			return errors.New("this point takes a number")
		}
		if raw = []byte{0xFF * oneOrZero(v)}; len(now) == 2 { // Omron has a word for it
			raw = []byte{oneOrZero(v), 0}
		}
	case float64:
		if typ == Bool {
			return errors.New("this point takes true or false")
		}
		if raw, err = bytesOf(typ, v); err != nil {
			return err
		}
		raw = t.arrange(raw)
	default:
		return errors.New("this point takes a number, or true or false")
	}
	data := binary.LittleEndian.AppendUint16(nil, code)
	a, err = c.send(t.request(cipWriteTag, append(append(data, 1, 0), raw...)...))
	if err != nil {
		return err
	}
	return a.err()
}
