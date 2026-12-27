package edge

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A reading that the server refuses does not take others with it.
func TestRefusedReading(t *testing.T) {
	got := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "bad") {
			http.Error(w, `{"error": "no"}`, http.StatusBadRequest)
			return
		}
		var items []any
		if err := json.Unmarshal(b, &items); err != nil {
			t.Error(err)
		}
		got += len(items)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	a, err := New(&Config{Server: server.URL, DataDir: t.TempDir(), MaxBufferMB: 1}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	qs, err := a.queue("token", "meter")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1500 {
		v := "good"
		if i == 0 || i == 700 || i == 701 {
			v = "bad"
		}
		if err := qs.q.Append([]byte(fmt.Sprintf(`{"%s":%d}`, v, i))); err != nil {
			t.Fatal(err)
		}
	}
	a.Forward(t.Context())
	if got != 1497 || qs.dropped != 3 || qs.q.Size() != 0 {
		t.Errorf("sent %d, dropped %d, %d bytes left", got, qs.dropped, qs.q.Size())
	}
}
