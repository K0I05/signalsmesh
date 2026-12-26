package trafficsim

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// ServeFTP gives out the station's data files until the context ends: the
// few commands of FTP (RFC 959, and 2428 for EPSV) that reading a file
// takes, in passive mode.
func (s *Station) ServeFTP(ctx context.Context, l net.Listener) error {
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go s.session(ctx, conn)
	}
}

func (s *Station) session(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	say := func(format string, args ...any) { fmt.Fprintf(conn, format+"\r\n", args...) }
	s.mu.Lock()
	silent, off := s.silent, s.ftpOff
	user, pass := s.cfg.FTPUser, s.cfg.FTPPass
	s.mu.Unlock()
	if silent {
		return
	}
	if off {
		say("421 No files today.")
		return
	}
	if user == "" {
		user = "anonymous"
	}
	say("220 Simulated data collection station.")
	given, in := "", false
	var data net.Listener
	defer func() {
		if data != nil {
			data.Close()
		}
	}()
	lines := bufio.NewScanner(io.LimitReader(conn, 1<<20))
	for {
		conn.SetDeadline(time.Now().Add(time.Minute))
		if !lines.Scan() {
			return
		}
		verb, arg, _ := strings.Cut(strings.TrimSpace(lines.Text()), " ")
		switch verb = strings.ToUpper(verb); {
		case verb == "USER":
			given, in = arg, false
			say("331 Password?")
		case verb == "PASS":
			if in = given == user && (pass == "" || arg == pass); in {
				say("230 Logged in.")
			} else {
				say("530 Not logged in.")
			}
		case verb == "QUIT":
			say("221 Goodbye.")
			return
		case !in:
			say("530 Not logged in.")
		case verb == "TYPE":
			say("200 Type set.")
		case verb == "EPSV" || verb == "PASV":
			if data != nil {
				data.Close()
			}
			host, _, _ := net.SplitHostPort(conn.LocalAddr().String())
			var err error
			if data, err = net.Listen("tcp", net.JoinHostPort(host, "0")); err != nil {
				data = nil
				say("425 No port.")
				continue
			}
			port := data.Addr().(*net.TCPAddr).Port
			if verb == "EPSV" {
				say("229 Entering extended passive mode (|||%d|)", port)
				continue
			}
			ip := net.ParseIP(host).To4()
			if ip == nil {
				say("425 Not over IPv6.")
				continue
			}
			say("227 Entering passive mode (%d,%d,%d,%d,%d,%d)", ip[0], ip[1], ip[2], ip[3], port>>8, port&255)
		case verb == "RETR":
			var b []byte
			s.mu.Lock()
			s.catchUp()
			for _, f := range s.files {
				if f.name(s) == "/"+strings.TrimPrefix(arg, "/") {
					b = s.encoded(f)
				}
			}
			s.mu.Unlock()
			switch {
			case b == nil:
				say("550 No such file.")
			case data == nil:
				say("425 Ask for passive mode first.")
			default:
				data.(*net.TCPListener).SetDeadline(time.Now().Add(10 * time.Second))
				say("150 Here it comes.")
				c, err := data.Accept()
				if err == nil {
					c.SetDeadline(time.Now().Add(time.Minute))
					_, err = c.Write(b)
					c.Close()
				}
				data.Close()
				data = nil
				if err != nil {
					say("426 Interrupted.")
					continue
				}
				say("226 Done.")
			}
		default:
			say("502 Not implemented.")
		}
	}
}
