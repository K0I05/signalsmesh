package camsim

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxRTP is the most data in one RTP packet.
const maxRTP = 1400

// ServeRTSP plays the camera's video to RTSP clients (RFC 2326) until ctx
// ends, over UDP or in the RTSP connection.
func (c *Camera) ServeRTSP(ctx context.Context, l net.Listener) error {
	context.AfterFunc(ctx, func() { l.Close() })
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if c.offline() {
			conn.Close()
			continue
		}
		s := &rtspConn{c: c, conn: conn}
		go s.serve(ctx)
	}
}

type rtspConn struct {
	c    *Camera
	conn net.Conn

	write sync.Mutex // answers and packets share the connection

	profile *profile
	session string
	channel int // for packets in the connection, or -1
	udp     net.PacketConn
	udpTo   net.Addr
	stop    context.CancelFunc
}

func (s *rtspConn) serve(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	context.AfterFunc(ctx, func() { s.conn.Close() })
	defer s.pause()
	defer func() {
		if s.udp != nil {
			s.udp.Close()
		}
	}()
	in := bufio.NewReader(s.conn)
	for {
		s.conn.SetReadDeadline(time.Now().Add(75 * time.Second)) // sessions end after 60 without a word
		first, err := in.Peek(1)
		if err != nil {
			return
		}
		if first[0] == '$' { // the client's reports
			var h [4]byte
			if _, err := io.ReadFull(in, h[:]); err != nil {
				return
			}
			if _, err := in.Discard(int(binary.BigEndian.Uint16(h[2:]))); err != nil {
				return
			}
			continue
		}
		tr := textproto.NewReader(in)
		line, err := tr.ReadLine()
		if err != nil {
			return
		}
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		h, err := tr.ReadMIMEHeader()
		if err != nil || len(parts) != 3 || parts[2] != "RTSP/1.0" {
			return
		}
		if n, _ := strconv.Atoi(h.Get("Content-Length")); n > 0 {
			if _, err := in.Discard(n); err != nil {
				return
			}
		}
		status, extra, body := s.handle(ctx, parts[0], parts[1], h)
		s.c.note(s.conn.RemoteAddr().String(), "RTSP "+parts[0], h.Get("Transport"), status)
		out := "RTSP/1.0 " + status + "\r\nCSeq: " + h.Get("CSeq") + "\r\n" + extra
		if body != "" {
			out += fmt.Sprintf("Content-Length: %d\r\n", len(body))
		}
		s.write.Lock()
		_, err = io.WriteString(s.conn, out+"\r\n"+body)
		s.write.Unlock()
		if err != nil || parts[0] == "TEARDOWN" {
			return
		}
		if parts[0] == "PLAY" && status == "200 OK" {
			s.play(ctx)
		}
	}
}

func (s *rtspConn) handle(ctx context.Context, method, uri string, h textproto.MIMEHeader) (status, extra, body string) {
	if method == "OPTIONS" {
		return "200 OK", "Public: OPTIONS, DESCRIBE, SETUP, PLAY, PAUSE, TEARDOWN, GET_PARAMETER, SET_PARAMETER\r\n", ""
	}
	if !s.c.digestOK(method, h.Get("Authorization")) {
		return "401 Unauthorized", "WWW-Authenticate: " + s.c.challenge() + "\r\n", ""
	}
	u, err := url.Parse(uri)
	if err != nil {
		return "400 Bad Request", "", ""
	}
	path := strings.Split(strings.Trim(u.Path, "/"), "/")
	p := findProfile(path[0])
	if id, _, _ := strings.Cut(h.Get("Session"), ";"); method != "DESCRIBE" && method != "SETUP" && (s.session == "" || id != s.session) {
		return "454 Session Not Found", "", ""
	}
	session := "Session: " + s.session + "\r\n"
	switch method {
	case "DESCRIBE":
		if p == nil {
			return "404 Not Found", "", ""
		}
		k := s.c.cast(p)
		body = "v=0\r\no=- 1 1 IN IP4 0.0.0.0\r\ns=" + s.c.cfg.Name + "\r\nc=IN IP4 0.0.0.0\r\nt=0 0\r\na=control:*\r\na=range:npt=now-\r\n" +
			"m=video 0 RTP/AVP 96\r\na=rtpmap:96 H264/90000\r\n" +
			fmt.Sprintf("a=fmtp:96 packetization-mode=1;profile-level-id=%X;sprop-parameter-sets=%s,%s\r\n", k.sps[1:4],
				base64.StdEncoding.EncodeToString(k.sps), base64.StdEncoding.EncodeToString(k.pps)) +
			fmt.Sprintf("a=framerate:%d\r\na=control:track1\r\n", s.c.cfg.FPS)
		return "200 OK", "Content-Base: " + strings.TrimRight(uri, "/") + "/\r\nContent-Type: application/sdp\r\n", body
	case "SETUP":
		if p == nil || len(path) != 2 || path[1] != "track1" {
			return "404 Not Found", "", ""
		}
		if s.session != "" {
			return "455 Method Not Valid in This State", "", ""
		}
		how, err := s.transport(h.Get("Transport"))
		if err != nil {
			return "461 Unsupported Transport", "", ""
		}
		s.profile, s.session = p, fmt.Sprintf("%08X", rand.Uint32())
		return "200 OK", "Transport: " + how + "\r\nSession: " + s.session + ";timeout=60\r\n", ""
	case "PLAY":
		return "200 OK", session + "Range: npt=now-\r\n", ""
	case "PAUSE":
		s.pause()
		return "200 OK", session, ""
	case "TEARDOWN", "GET_PARAMETER", "SET_PARAMETER":
		return "200 OK", session, ""
	}
	return "501 Not Implemented", "", ""
}

// transport takes the first way to send packets that the client offers and
// the camera has.
func (s *rtspConn) transport(offers string) (string, error) {
	for offer := range strings.SplitSeq(offers, ",") {
		parts := strings.Split(strings.TrimSpace(offer), ";")
		value := func(name string) (low, high int, ok bool) {
			for _, p := range parts {
				if v, found := strings.CutPrefix(p, name+"="); found {
					a, b, _ := strings.Cut(v, "-")
					low, err := strconv.Atoi(a)
					if high, err2 := strconv.Atoi(b); err == nil && err2 == nil {
						return low, high, true
					}
					return low, low + 1, err == nil
				}
			}
			return 0, 1, false
		}
		switch parts[0] {
		case "RTP/AVP/TCP":
			low, high, _ := value("interleaved")
			if low < 0 || low > 254 {
				continue
			}
			s.channel = low
			return fmt.Sprintf("RTP/AVP/TCP;unicast;interleaved=%d-%d", low, high), nil
		case "RTP/AVP", "RTP/AVP/UDP":
			low, high, ok := value("client_port")
			if !ok || strings.Contains(offer, "multicast") {
				continue
			}
			local, _, _ := net.SplitHostPort(s.conn.LocalAddr().String())
			remote, _, _ := net.SplitHostPort(s.conn.RemoteAddr().String())
			udp, err := net.ListenPacket("udp", net.JoinHostPort(local, "0"))
			if err != nil {
				return "", err
			}
			to, err := net.ResolveUDPAddr("udp", net.JoinHostPort(remote, strconv.Itoa(low)))
			if err != nil {
				udp.Close()
				return "", err
			}
			s.udp, s.udpTo, s.channel = udp, to, -1
			port := udp.LocalAddr().(*net.UDPAddr).Port
			return fmt.Sprintf("RTP/AVP;unicast;client_port=%d-%d;server_port=%d-%d", low, high, port, port+1), nil
		}
	}
	return "", errors.New("no transport")
}

func (s *rtspConn) pause() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

func (s *rtspConn) play(ctx context.Context) {
	if s.stop != nil {
		return
	}
	ctx, s.stop = context.WithCancel(ctx)
	k := s.c.cast(s.profile)
	ch := k.join()
	go func() {
		defer k.leave(ch)
		seq, ssrc, base := uint16(rand.Uint32()), rand.Uint32(), rand.Uint32()
		start := time.Now()
		for {
			var nal []byte
			var ok bool
			select {
			case <-ctx.Done():
				return
			case nal, ok = <-ch:
			}
			if !ok { // the camera hung up
				s.conn.Close()
				return
			}
			ts := base + uint32(time.Since(start)*90000/time.Second)
			nals := [][]byte{nal}
			if nal[0]&31 == 5 {
				nals = [][]byte{k.sps, k.pps, nal}
			}
			for i, n := range nals {
				if s.send(n, i == len(nals)-1, &seq, ts, ssrc) != nil {
					s.conn.Close()
					return
				}
			}
		}
	}()
}

// send puts a NAL unit into RTP packets (RFC 6184), in pieces if need be.
func (s *rtspConn) send(nal []byte, last bool, seq *uint16, ts, ssrc uint32) error {
	packet := func(marker bool, parts ...[]byte) error {
		b := make([]byte, 16, 16+maxRTP+2)
		h := b[4:]
		h[0], h[1] = 0x80, 96
		if marker {
			h[1] |= 0x80
		}
		binary.BigEndian.PutUint16(h[2:], *seq)
		binary.BigEndian.PutUint32(h[4:], ts)
		binary.BigEndian.PutUint32(h[8:], ssrc)
		*seq++
		for _, p := range parts {
			b = append(b, p...)
		}
		if s.udp != nil {
			_, err := s.udp.WriteTo(b[4:], s.udpTo)
			return err
		}
		b[0], b[1] = '$', byte(s.channel)
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)-4))
		s.write.Lock()
		defer s.write.Unlock()
		s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, err := s.conn.Write(b)
		return err
	}
	if len(nal) <= maxRTP {
		return packet(last, nal)
	}
	header, rest := nal[0], nal[1:]
	for first := true; len(rest) > 0; first = false {
		n := min(len(rest), maxRTP-2)
		fu := header & 31
		if first {
			fu |= 0x80
		}
		if n == len(rest) {
			fu |= 0x40
		}
		if err := packet(last && n == len(rest), []byte{header&0xe0 | 28, fu}, rest[:n]); err != nil {
			return err
		}
		rest = rest[n:]
	}
	return nil
}
