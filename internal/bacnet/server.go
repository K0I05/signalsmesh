package bacnet

import (
	"encoding/binary"
	"net"
	"sync"
)

// Server is an in-memory BACnet/IP device. It answers Who-Is,
// ReadProperty and WriteProperty for the present value (and object name)
// of the objects it holds. It stands in for a controller in tests and in
// smedge's simulator. Requests addressed to another network through it
// are answered as if it were the router and the device behind it.
type Server struct {
	Instance uint32 // device instance

	mu      sync.Mutex
	values  map[ObjectID]any
	names   map[ObjectID]string
	readers map[ObjectID]bool // read-only objects (inputs)

	conn      *net.UDPConn
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewServer makes a device with the given instance number.
func NewServer(instance uint32) *Server {
	return &Server{Instance: instance, values: map[ObjectID]any{}, names: map[ObjectID]string{},
		readers: map[ObjectID]bool{}}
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
			if reply := s.handle(buf[:n]); reply != nil {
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

func (s *Server) handle(b []byte) []byte {
	p, err := parse(b)
	if err != nil || len(p.apdu) < 2 {
		return nil
	}
	dest := destination(b)
	a := p.apdu
	switch a[0] >> 4 {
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
		id, svc, data := a[2], a[3], a[4:]
		fail := func(code byte) []byte {
			e := []byte{pduError << 4, id, svc}
			e = appendTag(e, tagEnumerated, false, []byte{1}) // class: object
			e = appendTag(e, tagEnumerated, false, []byte{code})
			return reply(dest, e)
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
		v, ok := s.values[o]
		if o.Type == Device && o.Instance == s.Instance {
			ok = true
		}
		if !ok {
			return fail(31)
		}
		switch svc {
		case svcReadProperty:
			var val any
			switch prop {
			case PresentValue:
				if o.Type == Device {
					return fail(32)
				}
				val = v
			case 77:
				val = s.names[o]
			default:
				return fail(32)
			}
			kind := byte(tagReal)
			if o.Binary() {
				kind = tagEnumerated
			} else if o.Type == MultiStateInput || o.Type == MultiStateOutput || o.Type == MultiStateValue {
				kind = tagUnsigned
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
