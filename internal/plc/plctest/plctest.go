// Package plctest has small stand-ins for PLCs, for tests. They answer the
// requests that package plc makes and few others.
package plctest

import (
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
)

// PLC is a server with some memory.
type PLC struct {
	Addr string

	mu       sync.Mutex
	memory   map[Area][]byte
	tags     map[string]*Tag
	requests int
	refuse   bool
	mute     bool
	noMulti  bool
}

// Area is a part of the memory: its code in the protocol, and the number of
// the data block for S7. FINS and MELSEC areas are of words, in the PLC's own
// order; bits of MELSEC areas are packed in words.
type Area struct {
	Code byte
	DB   int
}

// Tag is a tag of a Logix or NJ PLC.
type Tag struct {
	Type uint16
	Data []byte
}

// Set changes memory. Reading or writing past its end is refused.
func (p *PLC) Set(a Area, b []byte) { p.do(func() { p.memory[a] = b }) }

// Get returns n bytes of memory.
func (p *PLC) Get(a Area, at, n int) (out []byte) {
	p.do(func() { out = append(out, p.memory[a][at:at+n]...) })
	return
}

// SetTag makes a tag. The name of a member or element is the whole path, such
// as "Tank[2].Level".
func (p *PLC) SetTag(name string, typ uint16, data ...byte) {
	p.do(func() { p.tags[name] = &Tag{typ, data} })
}

// GetTag returns the bytes of a tag.
func (p *PLC) GetTag(name string) (out []byte) {
	p.do(func() { out = append(out, p.tags[name].Data...) })
	return
}

// Requests is how many were answered since the last call.
func (p *PLC) Requests() (n int) {
	p.do(func() { n, p.requests = p.requests, 0 })
	return
}

// Refuse has an S7 PLC refuse everything, as without PUT/GET permission.
func (p *PLC) Refuse(on bool) { p.do(func() { p.refuse = on }) }

// Mute has the PLC take requests and answer none.
func (p *PLC) Mute(on bool) { p.do(func() { p.mute = on }) }

// OneByOne has a Logix PLC not know the Multiple Service Packet.
func (p *PLC) OneByOne() { p.do(func() { p.noMulti = true }) }

func (p *PLC) do(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn()
}

func start(t *testing.T, serve func(*PLC, net.Conn)) *PLC {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &PLC{Addr: ln.Addr().String(), memory: map[Area][]byte{}, tags: map[string]*Tag{}}
	var wg sync.WaitGroup
	done := make(chan struct{})
	t.Cleanup(func() { close(done); ln.Close(); wg.Wait() })
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				over := make(chan struct{})
				wg.Go(func() {
					select {
					case <-done:
					case <-over:
					}
					c.Close()
				})
				serve(p, c)
				close(over)
			})
		}
	})
	return p
}

// answer sends b unless the PLC is mute.
func (p *PLC) answer(c net.Conn, b []byte) bool {
	mute := false
	p.do(func() { p.requests++; mute = p.mute })
	if mute {
		return true
	}
	_, err := c.Write(b)
	return err == nil
}

func read(c net.Conn, n int) []byte {
	b := make([]byte, n)
	if _, err := io.ReadFull(c, b); err != nil {
		return nil
	}
	return b
}

func be16(b []byte) int { return int(binary.BigEndian.Uint16(b)) }
func le16(b []byte) int { return int(binary.LittleEndian.Uint16(b)) }

func putBit(b []byte, bit int, on bool) {
	if b[bit/8] &^= 1 << (bit % 8); on {
		b[bit/8] |= 1 << (bit % 8)
	}
}

// S7 starts a Siemens PLC in rack 0 and slot 1 that takes messages of pdu
// bytes.
func S7(t *testing.T, pdu int) *PLC {
	return start(t, func(p *PLC, c net.Conn) {
		for {
			h := read(c, 4)
			if h == nil {
				return
			}
			b := read(c, be16(h[2:])-4)
			if b == nil {
				return
			}
			var out []byte
			if b[1] == 0xE0 { // connect, to the slot at the end
				if b[len(b)-1] != 1 {
					return
				}
				out = []byte{6, 0xD0, 0, 1, 0, 1, 0}
			} else {
				out = append([]byte{2, 0xF0, 0x80}, p.s7(b[3:], pdu)...)
			}
			if !p.answer(c, append([]byte{3, 0, byte((len(out) + 4) >> 8), byte(len(out) + 4)}, out...)) {
				return
			}
		}
	})
}

func (p *PLC) s7(b []byte, pdu int) []byte {
	param := b[10 : 10+be16(b[6:])]
	data := b[10+len(param):]
	reply := func(class, code byte, param, data []byte) []byte {
		out := []byte{0x32, 3, 0, 0, b[4], b[5], 0, byte(len(param)), byte(len(data) >> 8), byte(len(data)), class, code}
		return append(append(out, param...), data...)
	}
	if param[0] == 0xF0 {
		return reply(0, 0, []byte{0xF0, 0, 0, 1, 0, 1, byte(pdu >> 8), byte(pdu)}, nil)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refuse {
		return reply(0x81, 4, nil, nil)
	}
	item := param[2:]
	bit := int(item[9])<<16 | be16(item[10:])
	n, at := be16(item[4:]), bit/8
	m, ok := p.memory[Area{item[8], be16(item[6:])}]
	switch {
	case !ok:
		return reply(0, 0, []byte{param[0], 1}, []byte{0x0A, 0, 0, 0}[:map[byte]int{4: 4, 5: 1}[param[0]]])
	case at+n > len(m):
		return reply(0, 0, []byte{param[0], 1}, []byte{5, 0, 0, 0}[:map[byte]int{4: 4, 5: 1}[param[0]]])
	case param[0] == 4:
		if 18+n > pdu {
			return reply(0x85, 0, nil, nil)
		}
		return reply(0, 0, []byte{4, 1}, append([]byte{0xFF, 4, byte(n * 8 >> 8), byte(n * 8)}, m[at:at+n]...))
	case item[3] == 1:
		putBit(m, bit, data[4] == 1)
	default:
		copy(m[at:at+n], data[4:])
	}
	return reply(0, 0, []byte{5, 1}, []byte{0xFF})
}

// Melsec starts a Mitsubishi PLC.
func Melsec(t *testing.T) *PLC {
	return start(t, func(p *PLC, c net.Conn) {
		for {
			h := read(c, 9)
			if h == nil {
				return
			}
			b := read(c, le16(h[7:]))
			if b == nil {
				return
			}
			end, data := p.melsec(b[2:])
			out := binary.LittleEndian.AppendUint16([]byte{0xD0, 0, 0, 0xFF, 0xFF, 3, 0}, uint16(2+len(data)))
			if !p.answer(c, append(binary.LittleEndian.AppendUint16(out, end), data...)) {
				return
			}
		}
	})
}

func (p *PLC) melsec(b []byte) (uint16, []byte) {
	command, sub := le16(b), le16(b[2:])
	at, code, n, data := int(b[4])|int(b[5])<<8|int(b[6])<<16, b[7], le16(b[8:]), b[10:]
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.memory[Area{Code: code}]
	if sub == 1 { // one bit
		if at/8 >= len(m) {
			return 0xC056, nil
		}
		putBit(m, at, data[0] == 0x10)
		return 0, nil
	}
	switch code {
	case 0x90, 0x91, 0x92, 0x93, 0x9C, 0x9D, 0xA0, 0xA1, 0xC1, 0xC4: // areas of bits
		at /= 16
	}
	if 2*(at+n) > len(m) {
		return 0xC056, nil
	}
	if command == 0x0401 {
		return 0, append([]byte{}, m[2*at:2*(at+n)]...)
	}
	copy(m[2*at:2*(at+n)], data)
	return 0, nil
}

// FINS starts an Omron PLC with node number 5.
func FINS(t *testing.T) *PLC {
	return start(t, func(p *PLC, c net.Conn) {
		for {
			h := read(c, 16)
			if h == nil {
				return
			}
			b := read(c, int(binary.BigEndian.Uint32(h[4:]))-8)
			if b == nil {
				return
			}
			command, out := byte(1), []byte{0, 0, 0, 9, 0, 0, 0, 5}
			if h[11] == 2 {
				if b[4] != 5 || b[7] != 9 {
					return
				}
				end, data := p.fins(b[10:])
				command = 2
				out = append([]byte{0xC0, 0, 2, 0, 9, 0, 0, 5, 0, b[9], b[10], b[11], byte(end >> 8), byte(end)}, data...)
			}
			f := append([]byte("FINS"), 0, 0, byte((8+len(out))>>8), byte(8+len(out)), 0, 0, 0, command, 0, 0, 0, 0)
			if !p.answer(c, append(f, out...)) {
				return
			}
		}
	})
}

func (p *PLC) fins(b []byte) (uint16, []byte) {
	code, at, bit, n, data := b[2], be16(b[3:]), int(b[5]), be16(b[6:]), b[8:]
	p.mu.Lock()
	defer p.mu.Unlock()
	if code < 0x80 { // one bit, in the words of the area
		m := p.memory[Area{Code: code + 0x80}]
		if 2*at >= len(m) {
			return 0x1103, nil
		}
		putBit(m, 16*at+bit^8, data[0] == 1)
		return 0, nil
	}
	m := p.memory[Area{Code: code}]
	if 2*(at+n) > len(m) {
		return 0x1104, nil
	}
	if b[1] == 1 {
		return 0x0040, append([]byte{}, m[2*at:2*(at+n)]...) // 0040: its battery is low, say
	}
	copy(m[2*at:2*(at+n)], data)
	return 0, nil
}

// Logix starts a Rockwell PLC in slot 2 of its chassis. Requests that are not
// for a slot reach the PLC too, as with Micro800 and Omron NJ.
func Logix(t *testing.T) *PLC {
	return start(t, func(p *PLC, c net.Conn) {
		for {
			h := read(c, 24)
			if h == nil {
				return
			}
			b := read(c, le16(h[2:]))
			if b == nil {
				return
			}
			out := b
			if h[0] == 0x65 {
				h[4] = 77 // the session
			} else {
				if h[4] != 77 {
					return
				}
				req := b[16:]
				if req[0] == 0x52 {
					n := le16(req[8:])
					route := req[10+n+n%2:]
					if route[3] == 2 {
						out = p.cip(req[10 : 10+n])
					} else {
						out = []byte{0xD2, 0, 1, 1, 0x12, 3}
					}
				} else {
					out = p.cip(req)
				}
				out = append([]byte{0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0xB2, 0, byte(len(out)), byte(len(out) >> 8)}, out...)
			}
			binary.LittleEndian.PutUint16(h[2:], uint16(len(out)))
			if !p.answer(c, append(h, out...)) {
				return
			}
		}
	})
}

func (p *PLC) cip(b []byte) []byte {
	path, data := b[2:2+2*int(b[1])], b[2+2*int(b[1]):]
	if b[0] == 0x0A {
		multi := true
		p.do(func() { multi = !p.noMulti })
		if !multi || len(b) > 500 {
			return []byte{0x8A, 0, 8, 0}
		}
		n := le16(data)
		list, all, status := binary.LittleEndian.AppendUint16(nil, uint16(n)), []byte{}, byte(0)
		for i := range n {
			from, to := le16(data[2+2*i:]), len(data)
			if i+1 < n {
				to = le16(data[4+2*i:])
			}
			a := p.cip(data[from:to])
			if a[2] != 0 {
				status = 0x1E
			}
			list = binary.LittleEndian.AppendUint16(list, uint16(2+2*n+len(all)))
			all = append(all, a...)
		}
		return append(append([]byte{0x8A, 0, status, 0}, list...), all...)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.tags[name(path)]
	switch {
	case t == nil:
		return []byte{b[0] | 0x80, 0, 4, 1, 0, 0}
	case b[0] == 0x4C:
		return append([]byte{0xCC, 0, 0, 0, byte(t.Type), byte(t.Type >> 8)}, t.Data...)
	case le16(data) != int(t.Type):
		return []byte{0xCD, 0, 0xFF, 1, 7, 0x21}
	}
	t.Data = append([]byte{}, data[4:]...)
	return []byte{0xCD, 0, 0, 0}
}

// name reads a path back into the way it is written.
func name(b []byte) string {
	s := ""
	for len(b) > 0 {
		switch b[0] {
		case 0x91:
			n := int(b[1])
			if s != "" {
				s += "."
			}
			s += string(b[2 : 2+n])
			b = b[2+n+n%2:]
		case 0x28:
			s += "[" + strconv.Itoa(int(b[1])) + "]"
			b = b[2:]
		case 0x29:
			s += "[" + strconv.Itoa(le16(b[2:])) + "]"
			b = b[4:]
		default:
			return "?"
		}
	}
	return s
}
