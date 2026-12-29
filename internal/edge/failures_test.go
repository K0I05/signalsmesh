package edge

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type brokenSource struct {
	Source
	values map[string]any
	err    error
}

func (s *brokenSource) Name() string                    { return "station" }
func (s *brokenSource) Kind() string                    { return "test" }
func (s *brokenSource) Token() string                   { return "token" }
func (s *brokenSource) Read() (map[string]any, []error) { return s.values, []error{s.err} }

// What could not be read waits for the server and is told to it.
func TestFailuresReported(t *testing.T) {
	online := false
	got := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got[r.URL.Path] += string(b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	a, err := New(&Config{Server: server.URL, DataDir: t.TempDir(), MaxBufferMB: 1}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.openFailures("token", "station"); err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) }
	src := &brokenSource{err: errors.New("dial tcp 10.1.2.3:502: connection refused")}
	ps := &pollState{src: src}
	a.Poll(ps)
	a.Forward(t.Context())
	online = true
	src.values, src.err = map[string]any{"a": 1.0}, os.ErrDeadlineExceeded
	a.Poll(ps)
	a.Forward(t.Context())
	want := `{"reason":"The edge node could not read the device: it refused the connection","ts":"2026-11-01T00:00:00Z"}
{"reason":"The edge node could not read all of the device: no answer","ts":"2026-11-01T00:00:00Z"}`
	if s := strings.TrimSpace(got[failuresPath]); s != want {
		t.Error(s)
	}
	if !strings.Contains(got["/api/v1/ingest"], `"a":1`) {
		t.Error(got)
	}
}

func TestFailureText(t *testing.T) {
	for text, want := range map[string]string{
		"request timeout (after 1 retries): max retries exceeded": "no answer",
		"dial tcp 10.1.2.3:502: i/o timeout":                      "no answer",
		"read udp 10.1.2.3:161: connect: network is unreachable":  "its network can't be reached",
		"noSuchName at 10.1.2.3":                                  "noSuchName at its address",
	} {
		if s := failureText(false, []error{errors.New(text)}); s != "The edge node could not read the device: "+want {
			t.Error(s)
		}
	}
}
