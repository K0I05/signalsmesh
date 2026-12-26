package dmssim

import (
	"bufio"
	"encoding/base64"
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
	srv := httptest.NewServer(Web([]*Sign{s}, []string{":1161"}, true))
	defer srv.Close()
	send := func(method, path, body string, change func(*http.Request)) int {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if change != nil {
			change(r)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	const actions = "/api/signs/1/actions"
	for _, c := range []struct {
		method, path, body string
		change             func(*http.Request)
		want               int
	}{
		{"GET", "/", "", nil, 200},
		{"GET", "/api/signs", "", nil, 200},
		{"GET", "/api/signs/2", "", nil, 404},
		{"POST", actions, `{"do":"door","on":true}`, nil, 200},
		{"POST", actions, `{"do":"loss","value":200}`, nil, 400},
		{"POST", actions, `nonsense`, nil, 400},
		{"POST", actions, `{"do":"power"}`, func(r *http.Request) { r.Header.Set("Origin", "http://elsewhere.example") }, 403},
		{"GET", "/", "", func(r *http.Request) { r.Host = "elsewhere.example" }, 403},
	} {
		if got := send(c.method, c.path, c.body, c.change); got != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.method, c.path, c.body, got, c.want)
		}
	}
	if st := s.State(); !st.Door || !st.PowerOn {
		t.Errorf("the sign is %+v", st)
	}
	res, err := http.Get(srv.URL + "/api/signs/1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Picture string
		State   State
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil {
		t.Fatal(err)
	}
	if b, _ := base64.StdEncoding.DecodeString(m.Picture); len(b) != 3*125*27 || !m.State.Door {
		t.Errorf("got %d pixels, %+v", len(b), m.State)
	}
}
