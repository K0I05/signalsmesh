package ascsim

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeb(t *testing.T) {
	c, err := New(Config{Name: "signal-1", Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	h := Web([]*Controller{c}, []string{":1165"}, true)
	ask := func(method, path, host, body string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const actions = "/api/controllers/1/actions"
	if w := ask("GET", "/", "localhost:8205", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Simulated signal controller") {
		t.Errorf("the page: %d", w.Code)
	}
	if w := ask("GET", "/", "signals.example.com", ""); w.Code != http.StatusForbidden {
		t.Errorf("another name for this computer: %d", w.Code)
	}
	if w := ask("POST", actions, "localhost:8205", `{"do":"preempt","value":1,"on":true}`, "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
		t.Errorf("a request from another site: %d", w.Code)
	}
	if w := ask("GET", "/api/controllers/2", "localhost", ""); w.Code != http.StatusNotFound {
		t.Errorf("a controller there isn't: %d", w.Code)
	}
	for _, a := range []string{`{"do":"power","on":false}`, `{"do":"power","on":true}`, `{"do":"communications"}`, `{"do":"localFlash","on":true}`,
		`{"do":"mmuFlash"}`, `{"do":"stopTime"}`, `{"do":"lowBattery","on":true}`, `{"do":"alarm","on":true}`, `{"do":"portFault","on":true}`,
		`{"do":"loss","value":5}`, `{"do":"delay","value":5}`, `{"do":"traffic","value":0}`, `{"do":"skip","value":60}`,
		`{"do":"detector","value":3,"text":"stuck"}`, `{"do":"preempt","value":1,"on":true}`, `{"do":"button","value":2}`, `{"do":"bus","value":1}`} {
		if w := ask("POST", actions, "127.0.0.1:8205", a); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", a, w.Code, w.Body)
		}
	}
	for _, a := range []string{`{"do":"dance"}`, `{"do":"button","value":3}`, `{"do":"detector","value":3,"text":"sad"}`, `{"do":"preempt","value":9}`, `{`} {
		if w := ask("POST", actions, "localhost", a); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", a, w.Code)
		}
	}
	var s State
	if err := json.Unmarshal(ask("GET", "/api/controllers/1", "localhost", "").Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if !s.PowerOn || s.Communicating || !s.LowBattery || !s.Inputs[0] || len(s.Requests) != 1 || len(s.Rings) != 2 || len(s.Phases) != 8 {
		t.Errorf("state %+v", s)
	}
}
