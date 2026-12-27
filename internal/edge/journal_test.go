package edge

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A command is not carried out again after a restart, whether the node
// stopped before it could report the result or while carrying it out.
func TestCommandOnceAfterRestart(t *testing.T) {
	down, got := true, []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			io.WriteString(w, `{"items": [{"id": "1", "name": "write"}]}`)
		case down:
			w.WriteHeader(http.StatusBadGateway)
		default:
			b, _ := io.ReadAll(r.Body)
			got = append(got, string(b))
		}
	}))
	defer server.Close()
	cfg := &Config{Server: server.URL, DataDir: t.TempDir()}
	did := 0
	start := func(execute func(command) error) {
		t.Helper()
		a, err := New(cfg, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		defer func() { _ = recover() }()
		a.commandsFor(t.Context(), target{"sign", "token", execute})
	}
	write := func(command) error { did++; return nil }

	start(write)
	down = false
	start(write)
	if did != 1 || len(got) != 1 || got[0] != `{"ok":true}` {
		t.Fatalf("carried out %d times, reported %q", did, got)
	}
	// Reported, so the same ID would be a new command.
	start(func(command) error { did++; panic("power cut") })
	start(write)
	if did != 2 || len(got) != 2 || !strings.Contains(got[1], "may or may not") {
		t.Errorf("carried out %d times, reported %q", did, got)
	}
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "commands.json"), []byte{0, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if start(write); did != 3 {
		t.Error("a damaged file stopped it")
	}
}
