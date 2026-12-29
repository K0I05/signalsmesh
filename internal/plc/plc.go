// Package plc reads and writes the memory of programmable logic controllers
// in the makers' own protocols: Siemens S7, EtherNet/IP with Logix tags
// (Rockwell, and Omron NJ and NX), MELSEC (Mitsubishi, the 3E frame that
// SLMP also uses) and FINS (Omron CS, CJ and CP).
//
// It only reads and writes values. It cannot stop a PLC or change its
// program.
package plc

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// Kinds of PLC.
const (
	S7        = "s7"         // Siemens S7-300, 400, 1200 and 1500
	Logix     = "logix"      // Rockwell ControlLogix and CompactLogix
	Micro800  = "micro800"   // Rockwell Micro800
	Melsec    = "melsec"     // Mitsubishi iQ-R, Q and L
	MelsecFX  = "melsec-fx"  // Mitsubishi iQ-F (FX5), which numbers X and Y in octal
	OmronFINS = "omron-fins" // Omron CS, CJ and CP
	OmronNJ   = "omron-nj"   // Omron NJ and NX
)

// Kinds lists them all.
var Kinds = []string{S7, Logix, Micro800, Melsec, MelsecFX, OmronFINS, OmronNJ}

// DefaultPort is the usual TCP port of a kind, or "" where each PLC has its
// own.
func DefaultPort(kind string) string {
	switch kind {
	case S7:
		return "102"
	case Logix, Micro800, OmronNJ:
		return "44818"
	case OmronFINS:
		return "9600"
	}
	return ""
}

// Error is an answer of the PLC that says no. The connection is fine.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

func refuse(format string, args ...any) error { return &Error{fmt.Sprintf(format, args...)} }

func isRefusal(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// Result is what reading one tag gave: a float64 or a bool, or an error.
type Result struct {
	Value any
	Err   error
}

// Client talks to one PLC. It connects when it has to, again after an error,
// and is safe for concurrent use; requests are sent one at a time.
type Client interface {
	// Read reads tags. The error is for when the PLC can't be reached; a tag
	// that it refuses has an error of its own.
	Read(tags []*Tag) ([]Result, error)
	// Write sets a tag to a float64 or a bool.
	Write(t *Tag, value any) error
	Close()
}

// Options are what some kinds need besides an address.
type Options struct {
	Rack, Slot int           // where the CPU is: S7 (rack and slot), Logix (slot)
	Timeout    time.Duration // for connecting and for each answer, default 3s
}

// New returns a client for a PLC at host:port.
func New(kind, addr string, o Options) (Client, error) {
	if o.Timeout <= 0 {
		o.Timeout = 3 * time.Second
	}
	l := link{addr: addr, timeout: o.Timeout}
	switch kind {
	case S7:
		return &memoryClient{driver: &s7Client{link: l, rack: o.Rack, slot: o.Slot}}, nil
	case Melsec, MelsecFX:
		return &memoryClient{driver: &melsecClient{link: l}}, nil
	case OmronFINS:
		return &memoryClient{driver: &finsClient{link: l}}, nil
	case Logix:
		return &cipClient{link: l, route: []byte{1, byte(o.Slot)}}, nil
	case Micro800, OmronNJ:
		return &cipClient{link: l}, nil
	}
	return nil, unknownKind(kind)
}

func unknownKind(kind string) error {
	return fmt.Errorf("unknown kind %q: use one of %s", kind, strings.Join(Kinds, ", "))
}

// link is a TCP connection that is opened when needed.
type link struct {
	addr    string
	timeout time.Duration
	conn    net.Conn
}

// open connects if there is no connection yet; hello greets the PLC on a new
// one.
func (l *link) open(hello func() error) error {
	if l.conn != nil {
		return nil
	}
	c, err := net.DialTimeout("tcp", l.addr, l.timeout)
	if err != nil {
		return err
	}
	l.conn = c
	if err := hello(); err != nil {
		l.drop()
		return err
	}
	return nil
}

func (l *link) drop() {
	if l.conn != nil {
		l.conn.Close()
		l.conn = nil
	}
}

// exchange sends a request and reads its answer. After a failure the
// connection is dropped, so that a late answer is not taken for the next one.
func (l *link) exchange(req []byte, read func(io.Reader) ([]byte, error)) ([]byte, error) {
	err := l.conn.SetDeadline(time.Now().Add(l.timeout))
	if err == nil {
		_, err = l.conn.Write(req)
	}
	var b []byte
	if err == nil {
		b, err = read(l.conn)
	}
	if err != nil {
		l.drop()
	}
	return b, err
}

// driver reads and writes a kind of PLC whose memory has areas of bytes or
// words.
type driver interface {
	// connect makes sure that there is a connection.
	connect() error
	// most is how many units one request can read, once connected.
	most() int
	// read returns the bytes of n units from start, in the PLC's own order.
	read(a *area, db, start, n int) ([]byte, error)
	write(t *Tag, raw []byte) error
	writeBit(t *Tag, on bool) error
	drop()
}

// memoryClient is a Client on top of a driver.
type memoryClient struct {
	mu     sync.Mutex
	driver driver
}

func (c *memoryClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.driver.drop()
}

func (c *memoryClient) Read(tags []*Tag) ([]Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.driver.connect(); err != nil {
		return nil, err
	}
	out := make([]Result, len(tags))
	for _, s := range spans(tags, c.driver.most()) {
		err := c.readSpan(s, tags, out)
		if isRefusal(err) && len(s.tags) > 1 {
			// One of them may be outside the memory; the others need not suffer.
			for _, i := range s.tags {
				one := span{tags: []int{i}, start: tags[i].start, count: tags[i].units}
				if err = c.readSpan(one, tags, out); err != nil && !isRefusal(err) {
					return nil, err
				}
			}
			continue
		}
		if err != nil && !isRefusal(err) {
			return nil, err
		}
	}
	return out, nil
}

// readSpan reads tags that lie together. A refusal is also noted with each.
func (c *memoryClient) readSpan(s span, tags []*Tag, out []Result) error {
	first := tags[s.tags[0]]
	size := first.area.unit
	b, err := c.driver.read(first.area, first.db, s.start, s.count)
	if err == nil && len(b) != s.count*size {
		err = refuse("the PLC sent %d bytes instead of %d", len(b), s.count*size)
	}
	for _, i := range s.tags {
		if err != nil {
			out[i] = Result{Err: err}
			continue
		}
		at := (tags[i].start - s.start) * size
		v, err := tags[i].decode(b[at : at+tags[i].units*size])
		out[i] = Result{Value: v, Err: err}
	}
	return err
}

func (c *memoryClient) Write(t *Tag, value any) error {
	if err := t.CanWrite(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.Type == Bool {
		on, ok := value.(bool)
		if !ok {
			return errors.New("this point takes true or false")
		}
		if err := c.driver.connect(); err != nil {
			return err
		}
		return c.driver.writeBit(t, on)
	}
	f, ok := value.(float64)
	if !ok {
		return errors.New("this point takes a number")
	}
	raw, err := t.encode(f)
	if err != nil {
		return err
	}
	if err := c.driver.connect(); err != nil {
		return err
	}
	return c.driver.write(t, raw)
}

// span is one read request covering several tags, by their index.
type span struct {
	start, count int
	tags         []int
}
