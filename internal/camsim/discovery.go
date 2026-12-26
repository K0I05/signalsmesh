package camsim

import (
	"context"
	"encoding/xml"
	"fmt"
	"net"
	"strings"
)

const (
	nsWSA       = "http://schemas.xmlsoap.org/ws/2004/08/addressing"
	nsDiscovery = "http://schemas.xmlsoap.org/ws/2005/04/discovery"
	nsNetwork   = "http://www.onvif.org/ver10/network/wsdl"
)

// Announce answers searches for cameras (WS-Discovery) until ctx ends. ports
// are where the cameras' services are.
func Announce(ctx context.Context, conn net.PacketConn, cameras []*Camera, ports []int) {
	context.AfterFunc(ctx, func() { conn.Close() })
	buf := make([]byte, 64<<10)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		id, ok := probe(buf[:n])
		if !ok {
			continue
		}
		local := "127.0.0.1" // the address that the sender can reach
		if c, err := net.Dial("udp", from.String()); err == nil {
			local, _, _ = net.SplitHostPort(c.LocalAddr().String())
			c.Close()
		}
		for i, c := range cameras {
			if c.offline() {
				continue
			}
			c.note(from.String(), "Probe", "", "ok")
			conn.WriteTo([]byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<env:Envelope xmlns:env="%s" xmlns:wsa="%s" xmlns:d="%s" xmlns:dn="%s"><env:Header><wsa:MessageID>urn:uuid:%s</wsa:MessageID><wsa:RelatesTo>%s</wsa:RelatesTo><wsa:To>%s/role/anonymous</wsa:To><wsa:Action>%s/ProbeMatches</wsa:Action></env:Header><env:Body><d:ProbeMatches><d:ProbeMatch><wsa:EndpointReference><wsa:Address>urn:uuid:%s</wsa:Address></wsa:EndpointReference><d:Types>dn:NetworkVideoTransmitter</d:Types><d:Scopes>%s</d:Scopes><d:XAddrs>http://%s:%d/onvif/device_service</d:XAddrs><d:MetadataVersion>1</d:MetadataVersion></d:ProbeMatch></d:ProbeMatches></env:Body></env:Envelope>`,
				nsSOAP, nsWSA, nsDiscovery, nsNetwork, uuidFor(id, i), esc(id), nsWSA, nsDiscovery, c.uuid, strings.Join(c.scopes(), " "), local, ports[i])), from)
		}
	}
}

// probe reads a search and tells whether it is for cameras.
func probe(b []byte) (id string, ok bool) {
	var env node
	if xml.Unmarshal(b, &env) != nil || env.XMLName != (xml.Name{Space: nsSOAP, Local: "Envelope"}) {
		return "", false
	}
	p := env.child(nsSOAP, "Body").child(nsDiscovery, "Probe")
	if p == nil {
		return "", false
	}
	types := p.child(nsDiscovery, "Types").text()
	return env.child(nsSOAP, "Header").child(nsWSA, "MessageID").text(),
		types == "" || strings.Contains(types, "NetworkVideoTransmitter") || strings.Contains(types, "Device")
}
