package esssim

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeb(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Web([]*Station{s}, []string{":11204"}, true))
	defer srv.Close()
	const actions = "/api/stations/1/actions"
	for _, c := range []struct {
		method, path, body string
		change             func(*http.Request)
		want               int
	}{
		{"GET", "/", "", nil, 200},
		{"GET", "/api/stations", "", nil, 200},
		{"GET", "/api/stations/2", "", nil, 404},
		{"POST", actions, `{"do":"door","on":true}`, nil, 200},
		{"POST", actions, `{"do":"loss","value":200}`, nil, 400},
		{"POST", actions, `{"do":"spray"}`, nil, 400}, // version 1 has no sprayer
		{"POST", actions, `nonsense`, nil, 400},
		{"POST", actions, `{"do":"power"}`, func(r *http.Request) { r.Header.Set("Origin", "http://elsewhere.example") }, 403},
		{"GET", "/", "", func(r *http.Request) { r.Host = "elsewhere.example" }, 403},
	} {
		r, _ := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
		if c.change != nil {
			c.change(r)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.method, c.path, c.body, res.StatusCode, c.want)
		}
	}
	if st := s.State(); !st.Door || !st.PowerOn {
		t.Errorf("the station is %+v", st)
	}
	res, err := http.Get(srv.URL + "/api/stations/1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ State State }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil || !m.State.Door {
		t.Errorf("got %s, %v", line, err)
	}
}
