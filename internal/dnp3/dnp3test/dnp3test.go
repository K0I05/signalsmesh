// Package dnp3test is a DNP3 outstation for tests that gives prepared
// answers. It makes its frames with its own code, so that a mistake in the
// client does not hide itself.
package dnp3test

import (
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
)

// Outstation has the DNP3 address 10 and answers the master 1.
type Outstation struct {
	Addr string

	mu      sync.Mutex
	answers map[string][]string
	asked   []string
	conns   []net.Conn
}

func crc(b []byte) []byte {
	c := uint32(0)
	for _, x := range b {
		for i := range 8 {
			bit := uint32(x)>>i&1 ^ c&1
			c >>= 1
			if bit == 1 {
				c ^= 0xA6BC
			}
		}
	}
	return binary.LittleEndian.AppendUint16(nil, ^uint16(c))
}

// New starts an outstation.
func New(t testing.TB) *Outstation {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o := &Outstation{Addr: l.Addr().String(), answers: map[string][]string{}}
	t.Cleanup(func() { l.Close(); o.Hangup() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			o.mu.Lock()
			o.conns = append(o.conns, conn)
			o.mu.Unlock()
			go o.serve(conn)
		}
	}()
	// What a master sends first: no messages without being asked, please.
	o.On("15 3c0206 3c0306 3c0406", "00 00")
	return o
}

func clean(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }

// On prepares answers to a request, both in hex. A request is the function
// and the objects; an answer the two bytes of indications and the objects.
// The first is for the first time and so on, the last for ever after.
//
// An answer may begin with "confirm", to ask for a confirmation, "more", for
// one that goes on with the next, sent after the confirmation, or "unasked",
// for a message that is sent before the next one. "nothing" sends none.
func (o *Outstation) On(request string, answers ...string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answers[clean(request)] = answers
}

// Asked returns the requests since the last time. A confirmation is "00".
func (o *Outstation) Asked() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.asked
	o.asked = nil
	return out
}

// Hangup ends the connections.
func (o *Outstation) Hangup() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range o.conns {
		c.Close()
	}
	o.conns = nil
}

func (o *Outstation) serve(conn net.Conn) {
	defer conn.Close()
	var tseq byte
	send := func(control byte, data []byte) {
		b := []byte{0x05, 0x64, byte(len(data) + 5), control, 1, 0, 10, 0}
		b = append(b, crc(b)...)
		for len(data) > 0 {
			n := min(16, len(data))
			b = append(append(b, data[:n]...), crc(data[:n])...)
			data = data[n:]
		}
		conn.Write(b)
	}
	// Small segments, so that putting them together is tried too.
	fragment := func(b []byte) {
		for first := true; len(b) > 0; first = false {
			n := min(20, len(b))
			head := tseq & 0x3F
			tseq++
			if first {
				head |= 0x40
			}
			if n == len(b) {
				head |= 0x80
			}
			send(0x44, append([]byte{head}, b[:n]...))
			b = b[n:]
		}
	}
	var pending func()
	for {
		head := make([]byte, 10)
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		if string(head[:2]) != "\x05\x64" || string(head[4:8]) != "\x0a\x00\x01\x00" || string(crc(head[:8])) != string(head[8:]) {
			return // not from our master
		}
		var data []byte
		for left := int(head[2]) - 5; left > 0; left -= 16 {
			block := make([]byte, min(16, left)+2)
			if _, err := io.ReadFull(conn, block); err != nil {
				return
			}
			n := len(block) - 2
			if string(crc(block[:n])) != string(block[n:]) {
				return
			}
			data = append(data, block[:n]...)
		}
		if head[3] == 0xC9 {
			send(0x0B, nil)
			continue
		}
		if head[3] != 0xC4 || len(data) < 3 || data[0]&0xC0 != 0xC0 {
			continue
		}
		seq, request := data[1]&0x0F, hex.EncodeToString(data[2:])
		o.mu.Lock()
		o.asked = append(o.asked, request)
		var answers []string
		if list := o.answers[request]; len(list) > 0 {
			n := 1
			for n < len(list) && (strings.HasPrefix(list[n-1], "more") || strings.HasPrefix(list[n-1], "unasked")) {
				n++
			}
			answers = list[:n]
			if n < len(list) {
				o.answers[request] = list[n:]
			}
		}
		o.mu.Unlock()
		if request == "00" {
			if data[1]&0x10 == 0 && pending != nil {
				next := pending
				pending = nil
				next()
			}
			continue
		}
		first := byte(0x80)
		var step func()
		step = func() {
			if len(answers) == 0 {
				fragment([]byte{0xC0 | seq, 0x81, 0, 1}) // no such function
				return
			}
			kind, text, ok := strings.Cut(answers[0], " ")
			if !ok || len(kind) == 2 {
				kind, text = "", answers[0]
			}
			answers = answers[1:]
			body, _ := hex.DecodeString(clean(text))
			switch kind {
			case "":
				fragment(append([]byte{first | 0x40 | seq, 0x81}, body...))
			case "confirm":
				fragment(append([]byte{first | 0x60 | seq, 0x81}, body...))
			case "more":
				fragment(append([]byte{first | 0x20 | seq, 0x81}, body...))
				seq, first, pending = (seq+1)&0x0F, 0, step
			case "unasked":
				fragment(append([]byte{0xF0, 0x82}, body...))
				step()
			}
		}
		step()
	}
}
