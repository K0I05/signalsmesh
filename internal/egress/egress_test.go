package egress

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	for addr, want := range map[string][2]bool{ // public only, private too
		"93.184.216.34":          {true, true},
		"2606:4700::1111":        {true, true},
		"192.168.1.20":           {false, true},
		"10.0.0.5":               {false, true},
		"127.0.0.1":              {false, true},
		"::1":                    {false, true},
		"fd12::1":                {false, true},
		"100.64.1.1":             {false, true},
		"::ffff:10.0.0.5":        {false, true},
		"169.254.169.254":        {false, false},
		"::ffff:169.254.169.254": {false, false},
		"fe80::1":                {false, false},
		"fd00:ec2::254":          {false, false},
		"100.100.100.200":        {false, false},
		"0.0.0.0":                {false, false},
		"224.0.0.1":              {false, false},
	} {
		a := netip.MustParseAddr(addr)
		if got := [2]bool{Allowed(a, false), Allowed(a, true)}; got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

func TestClient(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
		}
	}))
	defer srv.Close()
	if res, err := Client(time.Second, true).Get(srv.URL); err != nil || res.StatusCode != 200 {
		t.Fatalf("private allowed: %v", err)
	}
	if _, err := Client(time.Second, true).Get(srv.URL + "/away"); !errors.Is(err, ErrRefused) {
		t.Fatalf("redirect: %v", err)
	}
	if _, err := Client(time.Second, false).Get(srv.URL); !errors.Is(err, ErrRefused) || hits != 2 {
		t.Fatalf("private refused: %v, %d requests", err, hits)
	}
}
