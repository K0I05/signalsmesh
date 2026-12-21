package bacnet

import (
	"encoding/binary"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
)

// Server is an in-memory BACnet/IP device. It answers Who-Is,
// ReadProperty and WriteProperty for the present value (and object name)
// of the objects it holds. It stands in for a controller in tests and in
// smedge's simulator. Requests addressed to another network through it
// are answered as if it were the router and the device behind it.
type Server struct {
	Instance uint32 // device instance
	// MaxAPDU caps the answers it sends (default 1476); longer ones are
	// segmented for clients that accept that, refused for others.
	MaxAPDU int
	// NoRPM makes it reject ReadPropertyMultiple, like older devices.
	NoRPM bool
	// Requests counts confirmed requests, for tests.
	Requests atomic.Int64

	mu      sync.Mutex
	values  map[ObjectID]any
	names   map[ObjectID]string
	readers map[ObjectID]bool // read-only objects (inputs)
	segs    map[string]*segTransfer

	conn      *net.UDPConn
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewServer makes a device with the given instance number.
func NewServer(instance uint32) *Server {
	return &Server{Instance: instance, values: map[ObjectID]any{}, names: map[ObjectID]string{},
		readers: map[ObjectID]bool{}, segs: map[string]*segTransfer{}}
}

// Set stores an object's present value (float64 or bool). Input objects
// cannot be written over the network.
func (s *Server) Set(o ObjectID, name string, v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[o] = v
	if name != "" {
		s.names[o] = name
	}
	if o.Type == AnalogInput || o.Type == BinaryInput || o.Type == MultiStateInput {
		s.readers[o] = true
	}
}

// Get returns an object's present value.
func (s *Server) Get(o ObjectID) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[o]
}

// Listen starts serving on addr (":0" picks a free port; see Addr).
func (s *Server) Listen(addr string) error {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", ua)
	if err != nil {
		return err
	}
	s.conn = conn
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		buf := make([]byte, maxResponseLength)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if reply := s.handle(buf[:n], from.String()); reply != nil {
				conn.WriteToUDP(reply, from)
			}
		}
	}()
	return nil
}

// Addr is the address the server listens on.
func (s *Server) Addr() string { return s.conn.LocalAddr().String() }

// Close stops the server.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.conn.Close()
		s.wg.Wait()
	})
	return err
}

// reply frames an answer, adding the source network when the request was
// routed, as a router would.
func reply(dest Route, apdu []byte) []byte {
	npdu := []byte{npduVersion, 0}
	if !dest.zero() {
		npdu[1] |= npduSource
		npdu = binary.BigEndian.AppendUint16(npdu, dest.Network)
		npdu = append(npdu, byte(len(dest.MAC)))
		npdu = append(npdu, dest.MAC...)
	}
	msg := append([]byte{bvlcType, bvlcUnicast, 0, 0}, npdu...)
	msg = append(msg, apdu...)
	binary.BigEndian.PutUint16(msg[2:], uint16(len(msg)))
	return msg
}

// destination reads the destination network of a request, if any.
func destination(b []byte) Route {
	if len(b) < 9 || b[4] != npduVersion || b[5]&npduDest == 0 {
		return Route{}
	}
	dlen := int(b[8])
	if len(b) < 9+dlen {
		return Route{}
	}
	return Route{Network: binary.BigEndian.Uint16(b[6:]), MAC: append([]byte(nil), b[9:9+dlen]...)}
}

// segTransfer is a segmented answer being sent.
type segTransfer struct {
	dest   Route
	id     byte
	svc    byte
	chunks [][]byte
}

func (t *segTransfer) segment(seq int) []byte {
	b0 := byte(pduComplexAck<<4 | pduSegmented)
	if seq < len(t.chunks)-1 {
		b0 |= pduMoreFollows
	}
	return reply(t.dest, append([]byte{b0, t.id, byte(seq), 1, t.svc}, t.chunks[seq]...))
}

// readProp returns a property's value and how to encode it, or an error
// code (31 unknown object, 32 unknown property). Call with s.mu held.
func (s *Server) readProp(o ObjectID, prop uint32) (any, byte, byte) {
	v, ok := s.values[o]
	if o.Type == Device && o.Instance == s.Instance {
		ok = true
	}
	if !ok {
		return nil, 0, 31
	}
	var val any
	switch prop {
	case PresentValue:
		if o.Type == Device {
			return nil, 0, 32
		}
		val = v
	case 77:
		val = s.names[o]
	default:
		return nil, 0, 32
	}
	kind := byte(tagReal)
	if o.Binary() {
		kind = tagEnumerated
	} else if o.Type == MultiStateInput || o.Type == MultiStateOutput || o.Type == MultiStateValue {
		kind = tagUnsigned
	}
	if prop == 77 {
		kind = tagCharString
	}
	return val, kind, 0
}

// readMultiple answers ReadPropertyMultiple. Call with s.mu held.
func (s *Server) readMultiple(data []byte) ([]byte, bool) {
	var ack []byte
	for i := 0; i < len(data); {
		t, n, err := readTag(data[i:])
		if err != nil || !t.context || t.num != 0 || t.length != 4 || len(data) < i+n+4 {
			return nil, false
		}
		o := decodeObjectID(binary.BigEndian.Uint32(data[i+n:]))
		i += n + 4
		if i >= len(data) || data[i] != opening(1) {
			return nil, false
		}
		i++
		ack = appendContextObject(ack, 0, o)
		ack = append(ack, opening(1))
		for i < len(data) && data[i] != closing(1) {
			prop, m, err := readContextUint(data[i:], 0)
			if err != nil {
				return nil, false
			}
			i += m
			if _, m, err := readContextUint(data[i:], 1); err == nil {
				i += m
			}
			ack = appendContextUint(ack, 2, prop)
			val, kind, code := s.readProp(o, prop)
			if code == 0 {
				var enc []byte
				if enc, err = appendValue(nil, val, kind); err != nil {
					code = 9
				} else {
					ack = append(ack, opening(4))
					ack = append(ack, enc...)
					ack = append(ack, closing(4))
				}
			}
			if code != 0 {
				ack = append(ack, opening(5))
				ack = appendTag(ack, tagEnumerated, false, []byte{1})
				ack = appendTag(ack, tagEnumerated, false, []byte{code})
				ack = append(ack, closing(5))
			}
		}
		if i >= len(data) {
			return nil, false
		}
		i++
		ack = append(ack, closing(1))
	}
	return ack, true
}

func (s *Server) handle(b []byte, from string) []byte {
	p, err := parse(b)
	if err != nil || len(p.apdu) < 2 {
		return nil
	}
	dest := destination(b)
	a := p.apdu
	switch a[0] >> 4 {
	case pduSegmentAck:
		if len(a) < 4 {
			return nil
		}
		key := from + "/" + strconv.Itoa(int(a[1]))
		s.mu.Lock()
		defer s.mu.Unlock()
		t := s.segs[key]
		if t == nil {
			return nil
		}
		next := int(a[2]) + 1
		if a[0]&0x02 != 0 { // NAK: resend after the last one received
			next = int(a[2]) + 1
		}
		if next >= len(t.chunks) {
			delete(s.segs, key)
			return nil
		}
		return t.segment(next)
	case pduUnconfirmed:
		if a[1] != svcWhoIs {
			return nil
		}
		if len(a) > 2 {
			low, n, err1 := readContextUint(a[2:], 0)
			high, _, err2 := readContextUint(a[2+n:], 1)
			if err1 == nil && err2 == nil && (s.Instance < low || s.Instance > high) {
				return nil
			}
		}
		iam := []byte{pduUnconfirmed << 4, svcIAm}
		iam = appendTag(iam, tagObjectID, false, binary.BigEndian.AppendUint32(nil, ObjectID{Device, s.Instance}.encode()))
		iam = appendTag(iam, tagUnsigned, false, uintBytes(1476))
		iam = appendTag(iam, tagEnumerated, false, []byte{3}) // no segmentation
		iam = appendTag(iam, tagUnsigned, false, uintBytes(999))
		return reply(dest, iam)
	case pduConfirmed:
		if len(a) < 4 {
			return nil
		}
		s.Requests.Add(1)
		id, svc, data := a[2], a[3], a[4:]
		fail := func(code byte) []byte {
			e := []byte{pduError << 4, id, svc}
			e = appendTag(e, tagEnumerated, false, []byte{1}) // class: object
			e = appendTag(e, tagEnumerated, false, []byte{code})
			return reply(dest, e)
		}
		if svc == svcReadPropMulti {
			if s.NoRPM {
				return reply(dest, []byte{pduReject << 4, id, 9})
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			body, ok := s.readMultiple(data)
			if !ok {
				return reply(dest, []byte{pduReject << 4, id, 0})
			}
			limit := apduSizes[min(int(a[1]&0x0F), len(apduSizes)-1)]
			if s.MaxAPDU > 0 {
				limit = min(limit, s.MaxAPDU)
			}
			if len(body)+3 <= limit {
				return reply(dest, append([]byte{pduComplexAck << 4, id, svc}, body...))
			}
			if a[0]&pduSegAccepted == 0 {
				return reply(dest, []byte{pduAbort<<4 | 0x01, id, 4}) // segmentation not supported
			}
			t := &segTransfer{dest: dest, id: id, svc: svc}
			for size := limit - 5; len(body) > 0; {
				n := min(size, len(body))
				t.chunks = append(t.chunks, body[:n])
				body = body[n:]
			}
			s.segs[from+"/"+strconv.Itoa(int(id))] = t
			return t.segment(0)
		}
		t, n, err := readTag(data)
		if err != nil || !t.context || t.num != 0 || t.length != 4 || len(data) < n+4 {
			return reply(dest, []byte{pduReject << 4, id, 0})
		}
		o := decodeObjectID(binary.BigEndian.Uint32(data[n:]))
		i := n + 4
		prop, m, err := readContextUint(data[i:], 1)
		if err != nil {
			return reply(dest, []byte{pduReject << 4, id, 0})
		}
		i += m
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.values[o]; !ok && !(o.Type == Device && o.Instance == s.Instance) {
			return fail(31)
		}
		switch svc {
		case svcReadProperty:
			val, kind, code := s.readProp(o, prop)
			if code != 0 {
				return fail(code)
			}
			ack := []byte{pduComplexAck << 4, id, svc}
			ack = appendContextObject(ack, 0, o)
			ack = appendContextUint(ack, 1, prop)
			ack = append(ack, opening(3))
			ack, err = appendValue(ack, val, kind)
			if err != nil {
				return fail(9)
			}
			ack = append(ack, closing(3))
			return reply(dest, ack)
		case svcWriteProperty:
			if prop != PresentValue {
				return fail(40)
			}
			if s.readers[o] {
				return fail(40)
			}
			if i >= len(data) || data[i] != opening(3) {
				return reply(dest, []byte{pduReject << 4, id, 0})
			}
			nv, _, err := decodeValue(data[i+1:])
			if err != nil {
				return fail(9)
			}
			if o.Binary() {
				if f, ok := nv.(float64); ok {
					nv = f != 0
				}
			}
			s.values[o] = nv
			return reply(dest, []byte{pduSimpleAck << 4, id, svc})
		}
		return reply(dest, []byte{pduReject << 4, id, 9}) // unrecognized service
	}
	return nil
}
