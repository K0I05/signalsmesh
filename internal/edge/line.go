package edge

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

// A line is a serial line with one or more sensors that send messages between
// STX and ETX, on a port of this computer or behind a converter on the
// network. Whoever reads a sensor on it shares it: a port can be open only
// once, and a test from the app must not take it away from the readings.
type lineKey struct {
	at   string // the port, or host:port
	baud int    // 0 on the network, where the converter knows
}

type lineConn struct {
	key  lineKey
	refs int // under linesMu

	ask sync.Mutex // one question at a time

	mu     sync.Mutex
	conn   io.ReadWriteCloser
	heard  map[int]message // the newest of each sensor
	garble error           // the last thing that was no message, since the last connection
	news   chan struct{}   // closed when something came
	closed bool
}

type message struct {
	text string
	at   time.Time
}

var (
	linesMu sync.Mutex
	lines   = map[string]*lineConn{}
)

// maxMessage is far more than any sensor sends.
const maxMessage = 1024

// serialPort is what may be opened as a port: setups come from the app too,
// and must not open any file.
var serialPort = regexp.MustCompile(`^(/dev/(tty|cu\.)[A-Za-z0-9._-]+|/dev/serial/by-(id|path)/[A-Za-z0-9._:+-]+|COM[0-9]{1,3})$`)

func openLine(key lineKey) (*lineConn, error) {
	linesMu.Lock()
	defer linesMu.Unlock()
	l := lines[key.at]
	if l == nil {
		l = &lineConn{key: key, heard: map[int]message{}, news: make(chan struct{})}
		lines[key.at] = l
	} else if l.key != key {
		return nil, fmt.Errorf("%s is already in use at %d bits per second", key.at, l.key.baud)
	}
	l.refs++
	return l, nil
}

func (l *lineConn) release() {
	linesMu.Lock()
	defer linesMu.Unlock()
	if l.refs--; l.refs > 0 {
		return
	}
	delete(lines, l.key.at)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	l.drop(l.conn)
}

// connect opens the line if it is not.
func (l *lineConn) connect(timeout time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		return nil
	}
	if l.closed {
		return net.ErrClosed
	}
	var c io.ReadWriteCloser
	var err error
	if l.key.baud == 0 {
		c, err = net.DialTimeout("tcp", l.key.at, timeout)
	} else {
		c, err = serial.Open(l.key.at, &serial.Mode{BaudRate: l.key.baud, DataBits: 8, Parity: serial.NoParity, StopBits: serial.OneStopBit})
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", l.key.at, err)
	}
	l.conn, l.garble = c, nil
	go l.listen(c)
	return nil
}

// drop closes a connection so that the next question opens another. The
// caller holds mu.
func (l *lineConn) drop(c io.Closer) {
	if l.conn != nil && c == l.conn {
		l.conn.Close()
		l.conn = nil
	}
}

func (l *lineConn) listen(c io.ReadWriteCloser) {
	var part []byte
	in := false
	buf := make([]byte, 256)
	for {
		n, err := c.Read(buf)
		for _, b := range buf[:n] {
			switch {
			case b == 0x02 || b == 0x01: // one manual has SOH for some messages
				part, in = part[:0], true
			case b == 0x03 && in:
				in = false
				l.hear(string(bytes.TrimSpace(part)))
			case in && len(part) < maxMessage:
				part = append(part, b)
			case in:
				in = false
			}
		}
		if n > 0 && !in {
			l.noise(buf[:n])
		}
		if err != nil || n == 0 { // a port that is gone reads nothing
			l.mu.Lock()
			l.drop(c)
			l.mu.Unlock()
			return
		}
	}
}

// noise remembers that something came that makes no sense, which mostly means
// a wrong speed.
func (l *lineConn) noise(b []byte) {
	if len(bytes.Trim(b, "\r\n \x03\x04")) == 0 || bytes.IndexByte(b, 0x03) >= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.garble = fmt.Errorf("something comes in that is no message (%.20q): look at the speed of the line and the wiring", b)
}

func (l *lineConn) hear(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.heard[cs125ID(text)] = message{text, time.Now()}
	l.garble = nil
	close(l.news)
	l.news = make(chan struct{})
}

// get waits for a message of one sensor that came after a moment. With a
// question it asks for one first.
func (l *lineConn) get(id int, question string, after time.Time, timeout time.Duration) (message, error) {
	l.ask.Lock()
	defer l.ask.Unlock()
	if err := l.connect(timeout); err != nil {
		return message{}, err
	}
	start := time.Now()
	if question != "" {
		l.mu.Lock()
		c := l.conn
		l.mu.Unlock()
		if c == nil {
			return message{}, fmt.Errorf("%s: the connection was lost", l.key.at)
		}
		if n, ok := c.(net.Conn); ok {
			n.SetWriteDeadline(start.Add(timeout))
		}
		if _, err := io.WriteString(c, question); err != nil {
			l.mu.Lock()
			l.drop(c)
			l.mu.Unlock()
			return message{}, fmt.Errorf("%s: %w", l.key.at, err)
		}
	} else {
		start = after
	}
	limit := time.NewTimer(timeout)
	defer limit.Stop()
	for {
		l.mu.Lock()
		m, news := l.heard[id], l.news
		l.mu.Unlock()
		if m.at.After(start) {
			return m, nil
		}
		select {
		case <-news:
			continue
		case <-limit.C:
		}
		if question != "" && m.at.After(after) {
			return m, nil // it sends by itself and takes no questions
		}
		l.mu.Lock()
		garble := l.garble
		if question != "" && l.conn != nil {
			// A converter may have forgotten the connection without a word.
			l.drop(l.conn)
		}
		l.mu.Unlock()
		if garble != nil {
			return message{}, garble
		}
		for other := range 10 {
			if l.from(other).After(start) {
				return message{}, fmt.Errorf("only the sensor with the ID %d is heard, not %d", other, id)
			}
		}
		return message{}, errSilent
	}
}

// from is when a sensor was last heard.
func (l *lineConn) from(id int) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.heard[id].at
}

var errSilent = fmt.Errorf("no answer from the sensor")

// lineOf makes the key of a line from a setup.
func lineOf(port, address string, baud int) lineKey {
	if port != "" {
		return lineKey{port, baud}
	}
	return lineKey{at: strings.ToLower(address)}
}
