// Package egress makes the HTTP client for addresses that people of a
// workspace choose, such as webhooks. The server can reach more than they
// can, so some addresses are refused.
package egress

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrRefused is the reason a request was not sent.
var ErrRefused = errors.New("requests to this address are not allowed")

// never holds what no webhook needs: addresses where cloud providers hand
// out credentials of the machine. Link-local ones are refused as well.
var never = []netip.Addr{
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("fd20:ce::254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("168.63.129.16"),
}

var shared = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT, also used inside clouds

// Allowed reports whether a request may go to an address. private allows
// those of the server itself and of the networks it is in.
func Allowed(a netip.Addr, private bool) bool {
	a = a.Unmap().WithZone("")
	if !a.IsValid() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	for _, n := range never {
		if a == n {
			return false
		}
	}
	return private || !a.IsLoopback() && !a.IsPrivate() && !shared.Contains(a)
}

// Client returns an HTTP client that only connects to allowed addresses. It
// looks at the address a name turned out to have, for redirects too. Behind
// a proxy (HTTPS_PROXY) that is the proxy's address, and the proxy has to
// decide the rest.
func Client(timeout time.Duration, private bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !Allowed(ap.Addr(), private) {
				return ErrRefused
			}
			return nil
		}}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = d.DialContext
	return &http.Client{Timeout: timeout, Transport: t}
}
