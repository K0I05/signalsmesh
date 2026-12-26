package onvif

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Found is a camera that answered a search.
type Found struct {
	Address string // of its device service
	Name    string
	Model   string
}

// Discover searches the local network for cameras (WS-Discovery) on every
// network interface, and lists those that answer in time.
func Discover(ctx context.Context, wait time.Duration) ([]Found, error) {
	group := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702}
	var conns []net.PacketConn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	probe := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:n="http://www.onvif.org/ver10/network/wsdl"><s:Header><a:Action s:mustUnderstand="1">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</a:Action><a:MessageID>uuid:` + id + `</a:MessageID><a:ReplyTo><a:Address>http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous</a:Address></a:ReplyTo><a:To s:mustUnderstand="1">urn:schemas-xmlsoap-org:ws:2005:04:discovery</a:To></s:Header><s:Body><d:Probe><d:Types>n:NetworkVideoTransmitter</d:Types></d:Probe></s:Body></s:Envelope>`)
	answers := make(chan []byte, 256)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.To4() == nil {
			continue
		}
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip.IP})
		if err != nil {
			continue
		}
		conns = append(conns, conn)
		conn.WriteTo(probe, group)
		go func() {
			buf := make([]byte, 64<<10)
			for {
				n, _, err := conn.ReadFrom(buf)
				if err != nil {
					return
				}
				select {
				case answers <- slices.Clone(buf[:n]):
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	out := []Found{}
	for {
		select {
		case <-ctx.Done():
			slices.SortFunc(out, func(a, b Found) int { return strings.Compare(a.Address, b.Address) })
			return out, nil
		case b := <-answers:
			for _, f := range matches(b, id) {
				if !slices.ContainsFunc(out, func(o Found) bool { return o.Address == f.Address }) {
					out = append(out, f)
				}
			}
		}
	}
}

// matches reads the cameras in an answer to the search with an ID.
func matches(b []byte, id string) []Found {
	var env struct {
		RelatesTo string `xml:"Header>RelatesTo"`
		Matches   []struct {
			Scopes string
			XAddrs string
		} `xml:"Body>ProbeMatches>ProbeMatch"`
	}
	if xml.Unmarshal(b, &env) != nil || !strings.HasSuffix(strings.TrimSpace(env.RelatesTo), id) {
		return nil
	}
	var out []Found
	for _, m := range env.Matches {
		var f Found
		for _, a := range strings.Fields(m.XAddrs) { // IPv4 rather than IPv6
			if f.Address == "" || strings.Contains(f.Address, "[") {
				f.Address = a
			}
		}
		for _, s := range strings.Fields(m.Scopes) {
			if v, ok := strings.CutPrefix(s, "onvif://www.onvif.org/name/"); ok {
				f.Name, _ = url.PathUnescape(v)
			} else if v, ok := strings.CutPrefix(s, "onvif://www.onvif.org/hardware/"); ok {
				f.Model, _ = url.PathUnescape(v)
			}
		}
		if f.Address != "" {
			out = append(out, f)
		}
	}
	return out
}
