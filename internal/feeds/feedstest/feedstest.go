// Package feedstest stands in for the public sources of stations in tests.
package feedstest

import (
	"io"
	"net/http"
	"strings"
	"sync"
)

// Net answers requests from what tests put in it, and with 404 otherwise.
type Net struct {
	mu    sync.Mutex
	pages map[string]string // part of an address -> answer
	down  map[string]int    // host -> status
	Asked []string          // addresses, in order
}

// Set gives the answer to addresses that contain a text.
func (n *Net) Set(part, answer string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pages == nil {
		n.pages = map[string]string{}
	}
	n.pages[part] = answer
}

// Down makes a host answer with a status, or work again with 0.
func (n *Net) Down(host string, status int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.down == nil {
		n.down = map[string]int{}
	}
	n.down[host] = status
}

// Count returns how many addresses with a text were asked for.
func (n *Net) Count(part string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, a := range n.Asked {
		if strings.Contains(a, part) {
			c++
		}
	}
	return c
}

// RoundTrip answers a request; of several matches, the longest wins.
func (n *Net) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	address := r.URL.String()
	n.Asked = append(n.Asked, address)
	status, body, best := http.StatusNotFound, "", ""
	for part, answer := range n.pages {
		if strings.Contains(address, part) && len(part) > len(best) {
			status, body, best = http.StatusOK, answer, part
		}
	}
	if s := n.down[r.URL.Host]; s != 0 {
		status, body = s, ""
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// Client returns an HTTP client that only asks this net.
func (n *Net) Client() *http.Client { return &http.Client{Transport: n} }
