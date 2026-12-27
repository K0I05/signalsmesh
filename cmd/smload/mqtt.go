package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// conn is a small MQTT 3.1.1 client: just enough to publish with QoS 1 and
// time the acknowledgements, and light enough to hold many thousands open.
// The server acknowledges a sample after storing it, so the time measured
// is the time to a durable write.
type conn struct {
	net  net.Conn
	mu   sync.Mutex
	next uint16
	sent map[uint16]time.Time
	dead bool
}

func mqttString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

func packet(first byte, body []byte) []byte {
	out := []byte{first}
	n := len(body)
	for {
		b := byte(n % 128)
		if n /= 128; n > 0 {
			b |= 128
		}
		out = append(out, b)
		if n == 0 {
			return append(out, body...)
		}
	}
}

func dial(d *net.Dialer, addr, clientID, token string) (*conn, *bufio.Reader, error) {
	nc, err := d.Dial("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	body := mqttString(nil, "MQTT")
	body = append(body, 4, 0x82, 0, 0) // version 3.1.1, user name and clean session, no keep-alive
	body = mqttString(body, clientID)
	body = mqttString(body, token)
	_ = nc.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := nc.Write(packet(0x10, body)); err != nil {
		nc.Close()
		return nil, nil, err
	}
	r := bufio.NewReaderSize(nc, 64)
	var ack [4]byte
	if _, err := io.ReadFull(r, ack[:]); err != nil {
		nc.Close()
		return nil, nil, err
	}
	if ack[0] != 0x20 || ack[3] != 0 {
		nc.Close()
		return nil, nil, fmt.Errorf("connection refused (code %d)", ack[3])
	}
	_ = nc.SetDeadline(time.Time{})
	return &conn{net: nc, sent: map[uint16]time.Time{}}, r, nil
}

func (c *conn) subscribe(topic string) error {
	body := append(mqttString([]byte{0xff, 0xff}, topic), 1)
	_, err := c.net.Write(packet(0x82, body))
	return err
}

func (c *conn) publish(topic string, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead {
		return errors.New("disconnected")
	}
	c.next = c.next%60000 + 1
	body := binary.BigEndian.AppendUint16(mqttString(nil, topic), c.next)
	c.sent[c.next] = time.Now()
	_ = c.net.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.net.Write(packet(0x32, append(body, payload...)))
	if err != nil {
		c.dead = true
		delete(c.sent, c.next)
	}
	return err
}

// read reports each acknowledgement until the connection ends.
func (c *conn) read(r *bufio.Reader, acked func(time.Duration)) {
	defer func() {
		c.mu.Lock()
		c.dead = true
		c.mu.Unlock()
	}()
	for {
		first, err := r.ReadByte()
		if err != nil {
			return
		}
		n, shift := 0, 0
		for {
			b, err := r.ReadByte()
			if err != nil {
				return
			}
			n |= int(b&127) << shift
			if shift += 7; b < 128 {
				break
			}
		}
		if first>>4 != 4 || n != 2 {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return
			}
			continue
		}
		var id [2]byte
		if _, err := io.ReadFull(r, id[:]); err != nil {
			return
		}
		k := binary.BigEndian.Uint16(id[:])
		c.mu.Lock()
		at, ok := c.sent[k]
		delete(c.sent, k)
		c.mu.Unlock()
		if ok {
			acked(time.Since(at))
		}
	}
}

// forget drops what is still unanswered and returns how many there were.
func (c *conn) forget() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.sent)
	clear(c.sent)
	return n
}

// waiting counts messages without an answer yet.
func (c *conn) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sent)
}
