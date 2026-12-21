package bacnet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

// Error is a BACnet Error PDU: the device understood the request and
// refused it.
type Error struct {
	Class uint32
	Code  uint32
}

var errorCodes = map[uint32]string{
	2: "configuration in progress", 9: "invalid data type", 25: "operational problem",
	31: "unknown object", 32: "unknown property", 37: "value out of range", 40: "write access denied",
	42: "invalid array index", 44: "not cov property", 47: "datatype not supported",
	50: "property is not an array",
}

func (e *Error) Error() string {
	if s, ok := errorCodes[e.Code]; ok {
		return "bacnet: " + s
	}
	return fmt.Sprintf("bacnet: error class %d code %d", e.Class, e.Code)
}

// IsUnknown reports whether the device said the object or property does
// not exist.
func IsUnknown(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == 31 || e.Code == 32)
}

// Client talks to one BACnet device. It is safe for concurrent use; one
// request is outstanding at a time.
type Client struct {
	addr    string
	route   Route
	Timeout time.Duration // per try, default 3s
	Retries int           // extra tries after a timeout, default 2

	mu     sync.Mutex
	conn   *net.UDPConn
	invoke byte
}

// WithPort adds the default BACnet port when addr has none.
func WithPort(addr string) string {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return net.JoinHostPort(addr, strconv.Itoa(DefaultPort))
	}
	return addr
}

// NewClient makes a client for the device at addr (host or host:port).
// route is the zero Route unless the device sits behind a BACnet router.
func NewClient(addr string, route Route) *Client {
	return &Client{addr: WithPort(addr), route: route, Timeout: 3 * time.Second, Retries: 2}
}

// Close drops the socket; the next request opens a new one.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// ReadProperty reads one property (use PresentValue for most points).
// Binary objects come back as bool, numbers as float64.
func (c *Client) ReadProperty(o ObjectID, prop uint32) (any, error) {
	req := appendContextObject(nil, 0, o)
	req = appendContextUint(req, 1, prop)
	ack, err := c.confirmed(svcReadProperty, req)
	if err != nil {
		return nil, err
	}
	// ack: object id (ctx 0), property (ctx 1), [array index (ctx 2)], value in ctx 3
	t, n, err := readTag(ack)
	if err != nil || !t.context || t.num != 0 || t.length != 4 || len(ack) < n+4 {
		return nil, errors.New("bacnet: bad ReadProperty answer")
	}
	i := n + 4
	if _, m, err := readContextUint(ack[i:], 1); err == nil {
		i += m
	} else {
		return nil, errors.New("bacnet: bad ReadProperty answer")
	}
	if _, m, err := readContextUint(ack[i:], 2); err == nil {
		i += m
	}
	if i >= len(ack) || ack[i] != opening(3) {
		return nil, errors.New("bacnet: bad ReadProperty answer")
	}
	i++
	v, m, err := decodeValue(ack[i:])
	if err != nil {
		return nil, err
	}
	if i+m >= len(ack) || ack[i+m] != closing(3) {
		// a list (status flags, a priority array); only single values are supported
		return nil, errors.New("bacnet: the property holds more than one value")
	}
	if o.Binary() && prop == PresentValue {
		if f, ok := v.(float64); ok {
			return f != 0, nil
		}
	}
	return v, nil
}

// WriteProperty sets one property at a priority from 1 (highest) to 16;
// 0 sends none, for properties without a priority array. A nil value
// relinquishes the priority slot.
func (c *Client) WriteProperty(o ObjectID, prop uint32, v any, priority int) error {
	kind := byte(tagReal)
	if prop == PresentValue {
		switch o.Type {
		case BinaryInput, BinaryOutput, BinaryValue:
			kind = tagEnumerated
			if f, ok := v.(float64); ok {
				if f != 0 && f != 1 {
					return errors.New("a binary object takes true/false or 1/0")
				}
				v = f == 1
			}
		case MultiStateInput, MultiStateOutput, MultiStateValue:
			kind = tagUnsigned
		}
	}
	if priority < 0 || priority > 16 {
		return errors.New("priority must be 1 to 16")
	}
	req := appendContextObject(nil, 0, o)
	req = appendContextUint(req, 1, prop)
	req = append(req, opening(3))
	req, err := appendValue(req, v, kind)
	if err != nil {
		return err
	}
	req = append(req, closing(3))
	if priority > 0 {
		req = appendContextUint(req, 4, uint32(priority))
	}
	_, err = c.confirmed(svcWriteProperty, req)
	return err
}

// confirmed sends a confirmed request and returns the service data of the
// answer (empty for a Simple-ACK).
func (c *Client) confirmed(service byte, data []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		raddr, err := net.ResolveUDPAddr("udp", c.addr)
		if err != nil {
			return nil, err
		}
		conn, err := net.DialUDP("udp", nil, raddr)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	c.invoke++
	id := c.invoke
	apdu := append([]byte{pduConfirmed << 4, maxAPDUAccepted, id, service}, data...)
	msg := frame(bvlcUnicast, c.route, true, apdu)
	buf := make([]byte, maxResponseLength)
	for try := 0; try <= c.Retries; try++ {
		if _, err := c.conn.Write(msg); err != nil {
			c.conn.Close()
			c.conn = nil
			return nil, err
		}
		deadline := time.Now().Add(c.Timeout)
		for {
			c.conn.SetReadDeadline(deadline)
			n, err := c.conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break // try again
				}
				c.conn.Close()
				c.conn = nil
				return nil, err
			}
			p, err := parse(buf[:n])
			if err != nil || len(p.apdu) < 3 {
				continue
			}
			a := p.apdu
			kind := a[0] >> 4
			if a[1] != id {
				continue // an answer to an earlier try
			}
			switch kind {
			case pduSimpleAck:
				return nil, nil
			case pduComplexAck:
				if a[0]&0x08 != 0 {
					return nil, errors.New("bacnet: segmented answers are not supported")
				}
				if len(a) < 3 || a[2] != service {
					continue
				}
				return append([]byte(nil), a[3:]...), nil
			case pduError:
				if len(a) < 4 {
					return nil, errors.New("bacnet: bad error answer")
				}
				cls, m, err1 := decodeValue(a[3:])
				code, _, err2 := decodeValue(a[3+m:])
				if err1 != nil || err2 != nil {
					return nil, errors.New("bacnet: the device refused the request")
				}
				cf, _ := cls.(float64)
				df, _ := code.(float64)
				return nil, &Error{Class: uint32(cf), Code: uint32(df)}
			case pduReject:
				return nil, fmt.Errorf("bacnet: request rejected (reason %d)", a[2])
			case pduAbort:
				return nil, fmt.Errorf("bacnet: request aborted (reason %d)", a[2])
			}
		}
	}
	return nil, fmt.Errorf("bacnet: no answer from %s", c.addr)
}

// IAm is a device's answer to Who-Is.
type IAm struct {
	Device   uint32 `json:"device"`
	Address  string `json:"address"`
	Network  uint16 `json:"network,omitempty"`
	MAC      string `json:"mac,omitempty"` // hex, for devices behind a router
	MaxAPDU  uint32 `json:"maxApdu"`
	VendorID uint32 `json:"vendorId"`
}

// WhoIs broadcasts Who-Is to target (like 192.168.1.255:47808) from local
// (like ":47808"; many devices answer to the standard port only) and
// collects I-Am answers for wait. low and high limit the device instances
// asked for; -1 asks every device.
func WhoIs(local, target string, low, high int, wait time.Duration) ([]IAm, error) {
	laddr, err := net.ResolveUDPAddr("udp", local)
	if err != nil {
		return nil, err
	}
	taddr, err := net.ResolveUDPAddr("udp", WithPort(target))
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	apdu := []byte{pduUnconfirmed << 4, svcWhoIs}
	if low >= 0 && high >= low {
		apdu = appendContextUint(apdu, 0, uint32(low))
		apdu = appendContextUint(apdu, 1, uint32(high))
	}
	fn := byte(bvlcBroadcast)
	if ip := taddr.IP.To4(); ip != nil && ip[3] != 255 && !ip.Equal(net.IPv4bcast) {
		fn = bvlcUnicast
	}
	if _, err := conn.WriteToUDP(frame(fn, Route{}, false, apdu), taddr); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []IAm
	buf := make([]byte, maxResponseLength)
	conn.SetReadDeadline(time.Now().Add(wait))
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return out, nil
			}
			return out, err
		}
		p, err := parse(buf[:n])
		if err != nil || len(p.apdu) < 2 || p.apdu[0]>>4 != pduUnconfirmed || p.apdu[1] != svcIAm {
			continue
		}
		ia, ok := decodeIAm(p.apdu[2:])
		if !ok {
			continue
		}
		addr := from
		if p.forward != nil { // came through a BBMD: the original sender is in the header
			addr = &net.UDPAddr{IP: net.IP(p.forward[:4]), Port: int(binary.BigEndian.Uint16(p.forward[4:]))}
		}
		ia.Address = addr.String()
		if !p.source.zero() {
			ia.Network = p.source.Network
			ia.MAC = fmt.Sprintf("%x", p.source.MAC)
		}
		key := fmt.Sprintf("%d/%s", ia.Device, ia.Address)
		if !seen[key] {
			seen[key] = true
			out = append(out, ia)
		}
	}
}

func decodeIAm(b []byte) (IAm, bool) {
	var ia IAm
	t, n, err := readTag(b)
	if err != nil || t.context || t.num != tagObjectID || t.length != 4 || len(b) < n+4 {
		return ia, false
	}
	o := decodeObjectID(binary.BigEndian.Uint32(b[n:]))
	if o.Type != Device {
		return ia, false
	}
	ia.Device = o.Instance
	i := n + 4
	if v, m, err := decodeValue(b[i:]); err == nil {
		f, _ := v.(float64)
		ia.MaxAPDU = uint32(f)
		i += m
		if _, m, err := decodeValue(b[i:]); err == nil { // segmentation
			i += m
			if v, _, err := decodeValue(b[i:]); err == nil {
				f, _ := v.(float64)
				ia.VendorID = uint32(f)
			}
		}
	}
	return ia, true
}
