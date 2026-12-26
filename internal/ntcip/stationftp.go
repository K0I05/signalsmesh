package ntcip

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FileAccess is how to reach a station's data files over FTP.
type FileAccess struct {
	Address            string // host or host:port
	Username, Password string // default anonymous
	Timeout            time.Duration
}

// maxStationFile is the largest data file that is read.
const maxStationFile = 8 << 20

// ftpSession is an FTP connection (RFC 959) that only reads files.
type ftpSession struct {
	conn    net.Conn
	text    *textproto.Conn
	host    string
	timeout time.Duration
}

func (a FileAccess) open() (*ftpSession, error) {
	address := a.Address
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(strings.Trim(address, "[]"), "21")
	}
	if a.Timeout <= 0 {
		a.Timeout = 20 * time.Second
	}
	if a.Username == "" {
		a.Username = "anonymous"
		if a.Password == "" {
			a.Password = "smedge"
		}
	}
	conn, err := net.DialTimeout("tcp", address, a.Timeout)
	if err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(address)
	s := &ftpSession{conn: conn, text: textproto.NewConn(conn), host: host, timeout: a.Timeout}
	conn.SetDeadline(time.Now().Add(a.Timeout))
	if _, _, err = s.text.ReadResponse(220); err == nil {
		var code int
		if code, _, err = s.do(0, "USER %s", a.Username); err == nil && code/100 == 3 {
			_, _, err = s.do(2, "PASS %s", a.Password)
		} else if err == nil && code/100 != 2 {
			err = errors.New("the user is not let in")
		}
	}
	if err == nil {
		_, _, err = s.do(2, "TYPE I")
	}
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *ftpSession) close() {
	s.conn.SetDeadline(time.Now().Add(time.Second))
	s.text.PrintfLine("QUIT")
	s.text.Close()
}

// do sends a command and reads the reply, whose code must start with want,
// unless that is 0.
func (s *ftpSession) do(want int, format string, args ...any) (int, string, error) {
	line := fmt.Sprintf(format, args...)
	if strings.ContainsAny(line, "\r\n") {
		return 0, "", errors.New("a name with a line break")
	}
	s.conn.SetDeadline(time.Now().Add(s.timeout))
	if err := s.text.PrintfLine("%s", line); err != nil {
		return 0, "", err
	}
	return s.text.ReadResponse(want)
}

var (
	extendedPort = regexp.MustCompile(`\(\|\|\|(\d+)\|\)`)
	passivePort  = regexp.MustCompile(`\d+,\d+,\d+,\d+,(\d+),(\d+)`)
)

// passive asks for a port to read from. The address that comes with it is
// ignored: it is the same device, whatever name it has for itself.
func (s *ftpSession) passive() (net.Conn, error) {
	port := ""
	if code, text, err := s.do(0, "EPSV"); err != nil {
		return nil, err
	} else if m := extendedPort.FindStringSubmatch(text); code == 229 && m != nil {
		port = m[1]
	} else {
		if _, text, err = s.do(227, "PASV"); err != nil {
			return nil, err
		}
		m := passivePort.FindStringSubmatch(text)
		if m == nil {
			return nil, errors.New("the FTP server gives no port")
		}
		high, _ := strconv.Atoi(m[1])
		low, _ := strconv.Atoi(m[2])
		port = strconv.Itoa(high<<8 | low&255)
	}
	return net.DialTimeout("tcp", net.JoinHostPort(s.host, port), s.timeout)
}

func (s *ftpSession) read(name string) ([]byte, error) {
	data, err := s.passive()
	if err != nil {
		return nil, err
	}
	defer data.Close()
	if _, _, err = s.do(1, "RETR %s", name); err != nil {
		return nil, err
	}
	data.SetDeadline(time.Now().Add(s.timeout * 3))
	b, err := io.ReadAll(io.LimitReader(data, maxStationFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxStationFile {
		return nil, errors.New("the file is too large")
	}
	data.Close()
	s.conn.SetDeadline(time.Now().Add(s.timeout))
	_, _, err = s.text.ReadResponse(2)
	return b, err
}
