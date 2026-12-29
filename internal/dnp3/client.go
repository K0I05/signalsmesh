// Package dnp3 is a DNP3 (IEEE 1815) master over TCP, for remote terminal
// units (RTUs), protection relays and controllers of water and power sites. It
// fetches events, with the times at which they happened, reads present
// values, operates outputs and sets the clock.
//
// It has no secure authentication and no TLS, and it does not take messages
// that an outstation sends without being asked: it asks them not to.
package dnp3

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"time"
)

// The functions of the application layer.
const (
	fnConfirm     = 0
	fnRead        = 1
	fnWrite       = 2
	fnSelect      = 3
	fnOperate     = 4
	fnDirect      = 5
	fnDisable     = 21
	fnResponse    = 129
	fnUnsolicited = 130
)

// The internal indications of an outstation, the first byte low.
const (
	iinEvents     = 0x000E // of class 1, 2 or 3
	iinNeedTime   = 0x0010
	iinRestart    = 0x0080
	iinNoFunction = 0x0100
	iinNoObject   = 0x0200
	iinParameter  = 0x0400
	iinOverflow   = 0x0800
	iinWrong      = iinNoFunction | iinNoObject | iinParameter
)

// Error is an answer of the outstation that says no. The connection is fine.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

// ErrLost says that the outstation dropped events before they were fetched.
var ErrLost = &Error{"the RTU lost events, because its memory for them was full"}

// Options of a Client.
type Options struct {
	Outstation, Master uint16        // the DNP3 addresses of both
	Timeout            time.Duration // for connecting and for each answer
	KeepClock          bool          // don't set the clock when the outstation asks for it
	Direct             bool          // operate without a select before it
}

// Client is a master for one outstation. It connects when it has to, and is
// safe for concurrent use.
type Client struct {
	addr string
	o    Options

	mu    sync.Mutex
	conn  net.Conn
	in    *bufio.Reader
	parts assembler
	seq   byte // of the application layer
	tseq  byte // of the transport function
	lost  bool // events were lost, and that was said
	now   func() time.Time
}

// NewClient makes a client. Nothing is dialled until it is used.
func NewClient(addr string, o Options) *Client {
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	return &Client{addr: addr, o: o, now: time.Now}
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
}

func (c *Client) drop() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) connect() error {
	if c.conn != nil {
		return nil
	}
	conn, err := net.DialTimeout("tcp", c.addr, c.o.Timeout)
	if err != nil {
		return err
	}
	c.conn, c.in, c.parts = conn, bufio.NewReader(conn), assembler{}
	return c.quiet()
}

// quiet asks the outstation to send nothing by itself. Those that never do
// may say that they don't know the function.
func (c *Client) quiet() error {
	_, _, err := c.ask(fnDisable, []byte{60, 2, 6, 60, 3, 6, 60, 4, 6}, nil)
	return err
}

// use runs f with a connection. If one that was open turns out to be closed
// by the other side, it starts over once; f must only read.
func (c *Client) use(f func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for old := c.conn != nil; ; old = false {
		err := c.connect()
		if err == nil {
			err = f()
		}
		var timeout net.Error
		if old && c.conn == nil && err != nil && !(errors.As(err, &timeout) && timeout.Timeout()) {
			continue
		}
		return err
	}
}

func (c *Client) sendFrame(control byte, data []byte) error {
	c.conn.SetWriteDeadline(time.Now().Add(c.o.Timeout))
	_, err := c.conn.Write(frame{control: fromMaster | control, to: c.o.Outstation, from: c.o.Master, data: data}.encode())
	return err
}

// sendFragment sends a request; all of ours fit into one segment.
func (c *Client) sendFragment(control, function byte, objects []byte) error {
	segment := append([]byte{0xC0 | c.tseq, control, function}, objects...)
	c.tseq = (c.tseq + 1) & 0x3F
	return c.sendFrame(primary|linkData, segment)
}

// receive waits for the next fragment, and answers what the data link layer
// of the outstation asks meanwhile. With alive, any frame will do.
func (c *Client) receive(until time.Time, alive bool) ([]byte, error) {
	c.conn.SetReadDeadline(until)
	var other *frame
	for {
		f, err := readFrame(c.in)
		if err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() && other != nil {
				return nil, fmt.Errorf("the answer came from DNP3 address %d to %d, not from %d to %d as set up", other.from, other.to, c.o.Outstation, c.o.Master)
			}
			return nil, err
		}
		if f.from != c.o.Outstation || f.to != c.o.Master {
			other = &f
			continue
		}
		if alive {
			return nil, nil
		}
		if f.control&primary == 0 {
			continue
		}
		switch f.control & 0x0F {
		case linkReset, linkTest:
			err = c.sendFrame(linkAck, nil)
		case linkStatus:
			err = c.sendFrame(linkHere, nil)
		case linkConfirmed, linkData:
			if f.control&0x0F == linkConfirmed {
				err = c.sendFrame(linkAck, nil)
			}
			if fragment := c.parts.add(f.data); fragment != nil && err == nil {
				return fragment, nil
			}
		}
		if err != nil {
			return nil, err
		}
	}
}

// ask sends a request and collects its answer. Events are given to keep, and
// the outstation forgets them only once keep has returned without an error.
// After an error of the connection it is closed.
func (c *Client) ask(function byte, objects []byte, keep func([]Value) error) ([]object, uint16, error) {
	all, iin, err := c.exchange(function, objects, keep)
	if err != nil {
		c.drop()
	}
	return all, iin, err
}

func (c *Client) exchange(function byte, objects []byte, keep func([]Value) error) (all []object, iin uint16, err error) {
	c.seq = (c.seq + 1) & 0x0F
	if err := c.sendFragment(0xC0|c.seq, function, objects); err != nil {
		return nil, 0, err
	}
	until, seq := time.Now().Add(c.o.Timeout), c.seq
	for first := true; ; {
		b, err := c.receive(until, false)
		if err != nil {
			return nil, 0, err
		}
		if len(b) < 4 {
			continue
		}
		control, wantsConfirm := b[0], b[0]&0x20 != 0
		if b[1] == fnUnsolicited {
			// One without objects only says that the outstation is there. The
			// events in others stay there until we ask for them.
			if len(b) == 4 && wantsConfirm {
				if err := c.sendFragment(0xD0|control&0x0F, fnConfirm, nil); err != nil {
					return nil, 0, err
				}
			}
			continue
		}
		if b[1] != fnResponse || control&0x0F != seq || control&0x80 != 0 != first {
			continue // the answer to a request that we gave up
		}
		first = false
		iin |= le.Uint16(b[2:])
		got, err := parse(b[4:])
		if err != nil {
			return nil, 0, err
		}
		if keep != nil && len(got) > 0 {
			if err := keep(values(got)); err != nil {
				return nil, 0, err
			}
		}
		all = append(all, got...)
		if wantsConfirm {
			if err := c.sendFragment(0xC0|seq, fnConfirm, nil); err != nil {
				return nil, 0, err
			}
		}
		if control&0x40 != 0 { // the last fragment
			return all, iin, nil
		}
		seq = (seq + 1) & 0x0F
		c.seq = seq
		until = time.Now().Add(c.o.Timeout)
		if len(all) > 1<<20 {
			return nil, 0, errors.New("the answer does not end")
		}
	}
}

// tidy does what the outstation asks for in an answer: to know that its
// restart was noticed, and to have its clock set.
func (c *Client) tidy(iin uint16) error {
	if iin&iinRestart != 0 {
		if _, _, err := c.ask(fnWrite, []byte{80, 1, 0, 7, 7, 0}, nil); err != nil {
			return err
		}
		if err := c.quiet(); err != nil {
			return err
		}
	}
	if iin&iinNeedTime != 0 && !c.o.KeepClock {
		_, _, err := c.ask(fnWrite, append([]byte{50, 1, 7, 1}, fromTime(c.now())...), nil)
		return err
	}
	return nil
}

// Events fetches what has changed since the last time. The outstation
// forgets events once keep has returned nil for them, so keep must have
// stored them; if the connection breaks just then, they come once more. It
// returns ErrLost, after fetching the others, if some were lost.
func (c *Client) Events(keep func([]Value) error) error {
	return c.use(func() error {
		lost := false
		// An outstation with more events than fit into an answer says so. The
		// limit is for one where they come faster than they are fetched.
		for range 100 {
			_, iin, err := c.ask(fnRead, []byte{60, 2, 6, 60, 3, 6, 60, 4, 6}, keep)
			if err != nil {
				return err
			}
			if err := c.tidy(iin); err != nil {
				return err
			}
			overflow := iin&iinOverflow != 0
			lost, c.lost = lost || overflow && !c.lost, overflow
			if iin&iinEvents == 0 || iin&iinWrong != 0 {
				break
			}
		}
		if lost {
			return ErrLost
		}
		return nil
	})
}

// Read reads the present values of points. Those that the outstation does
// not have are left out.
func (c *Client) Read(points []Point) (map[Point]Value, error) {
	out := map[Point]Value{}
	err := c.use(func() error {
		clear(out)
		read := func(objects []byte) error {
			all, _, err := c.ask(fnRead, objects, nil)
			for _, v := range values(all) {
				out[v.Point] = v
			}
			return err
		}
		if err := read([]byte{60, 1, 6}); err != nil { // everything in class 0
			return err
		}
		// Outstations may keep points out of class 0.
		for _, p := range points {
			if _, ok := out[p]; ok {
				continue
			}
			o := []byte{kinds[p.Kind].group, 0, 1}
			o = le.AppendUint16(le.AppendUint16(o, p.Index), p.Index)
			if err := read(o); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Relay is how a binary output is operated.
type Relay struct {
	Code byte          // one of the below
	On   time.Duration // how long a pulse is
}

const (
	PulseOn  = 0x01
	LatchOn  = 0x03
	LatchOff = 0x04
	Close    = 0x41 // a pulse to the coil that closes
	Trip     = 0x81 // a pulse to the coil that opens
)

// Operate operates a binary output.
func (c *Client) Operate(index uint16, r Relay) error {
	o := []byte{r.Code, 1}
	o = le.AppendUint32(o, uint32(r.On.Milliseconds()))
	o = le.AppendUint32(o, 0)
	return c.command(12, 1, index, append(o, 0))
}

// Number is how an analog output is sent.
type Number byte

const (
	Int32 Number = iota + 1
	Int16
	Single
	Double
)

// Numbers are their names.
var Numbers = map[string]Number{"int32": Int32, "int16": Int16, "float": Single, "double": Double}

// Set sets an analog output.
func (c *Client) Set(index uint16, v float64, as Number) error {
	var o []byte
	low, high := -math.MaxFloat64, math.MaxFloat64
	switch as {
	case Int32:
		v, low, high = math.Round(v), math.MinInt32, math.MaxInt32
		o = le.AppendUint32(nil, uint32(int32(max(low, min(high, v)))))
	case Int16:
		v, low, high = math.Round(v), math.MinInt16, math.MaxInt16
		o = le.AppendUint16(nil, uint16(int16(max(low, min(high, v)))))
	case Single:
		low, high = -math.MaxFloat32, math.MaxFloat32
		o = le.AppendUint32(nil, math.Float32bits(float32(v)))
	default:
		as, o = Double, le.AppendUint64(nil, math.Float64bits(v))
	}
	if !(v >= low && v <= high) {
		return &Error{fmt.Sprintf("%v does not fit into the number that the point takes", v)}
	}
	return c.command(41, byte(as), index, append(o, 0))
}

// refusals are what an outstation says to a command.
var refusals = map[byte]string{1: "it waited too long after the select", 2: "it wants a select first", 3: "it does not understand the command",
	4: "it does not support this for the point", 5: "the point is still busy with another command", 6: "its hardware has a fault", 7: "it is switched to local",
	8: "too many commands at once", 9: "it is not allowed", 10: "its automation inhibits it", 11: "it is too busy", 12: "the value is out of range",
	13: "the equipment behind it is switched to local", 14: "it was already done", 15: "it is blocked", 16: "it was cancelled",
	17: "another master has blocked it", 18: "the equipment behind it failed"}

func (c *Client) command(group, variation byte, index uint16, object []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A connection that has died in the meantime must not leave open whether
	// the command arrived.
	if c.conn != nil {
		err := c.sendFrame(primary|linkStatus, nil)
		if err == nil {
			_, err = c.receive(time.Now().Add(c.o.Timeout), true)
		}
		if err != nil {
			c.drop()
		}
	}
	if err := c.connect(); err != nil {
		return err
	}
	request := le.AppendUint16([]byte{group, variation, 0x28, 1, 0}, index)
	request = append(request, object...)
	step := func(function byte) error {
		echo, iin, err := c.ask(function, request, nil)
		if err != nil {
			return err
		}
		for _, o := range echo {
			if o.group != group || o.variation != variation || o.index != uint32(index) {
				continue
			}
			n := len(o.data) - 1
			if status := o.data[n] & 0x7F; status != 0 {
				why := refusals[status]
				if why == "" {
					why = fmt.Sprintf("status %d", status)
				}
				return &Error{"the RTU refused: " + why}
			}
			if !bytes.Equal(o.data[:n], object[:n]) {
				return &Error{"the RTU answered with another command than the one it got"}
			}
			return nil
		}
		if iin&iinWrong != 0 {
			return &Error{"the RTU refused: it does not know this function or point"}
		}
		return &Error{"the RTU did not say whether it took the command"}
	}
	last := byte(fnDirect)
	if !c.o.Direct {
		if err := step(fnSelect); err != nil {
			return err
		}
		last = fnOperate
	}
	err := step(last)
	var no *Error
	if err != nil && !errors.As(err, &no) {
		return fmt.Errorf("no answer to the command, so it may or may not have been carried out: %w", err)
	}
	return err
}
