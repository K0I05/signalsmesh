package edge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testNode(t *testing.T, server string) *node {
	t.Helper()
	cfg, err := ParseConfig([]byte("server: " + server + "\ntoken: smd_n\ndataDir: " + t.TempDir() + "\napp: {allowWrites: true}\n"))
	if err != nil {
		t.Fatal(err)
	}
	main, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(main.Close)
	return newNode(cfg, main, main.log)
}

func modbusSetup(revision string, ids ...string) Setup {
	s := Setup{Revision: revision}
	for _, id := range ids {
		s.Devices = append(s.Devices, SetupDevice{ID: id, Section: "modbus", Name: id,
			Spec: json.RawMessage(`{"address": "127.0.0.1:1", "points": [{"stream": "a", "table": "holding"}]}`)})
	}
	return s
}

func (n *node) names() string {
	var out []string
	if a := n.agent(); a != nil {
		for _, s := range a.Status().Sources {
			out = append(out, s.Name)
		}
	}
	return strings.Join(out, " ")
}

// An edge node that dies of new settings, again and again, goes back to those
// that worked.
func TestNodeGoesBackAfterCrashes(t *testing.T) {
	n := testNode(t, "http://127.0.0.1:1")
	ctx := t.Context()
	n.begin(ctx)
	n.use(ctx, modbusSetup("one", "a"))
	n.since = time.Now().Add(-time.Hour)
	n.settle()
	n.use(ctx, modbusSetup("two", "a", "b"))
	if n.names() != "a b" {
		t.Fatalf("in use: %s", n.names())
	}
	again := func() {
		n.halt()
		main := n.main
		n = newNode(n.cfg, main, n.log)
		n.begin(ctx)
	}
	for range maxStarts - 1 {
		if again(); n.names() != "a b" {
			t.Fatalf("gave up too early: %s", n.names())
		}
	}
	if again(); n.names() != "a" || n.refused != "two" || n.report().Revision != "one" || !strings.Contains(n.report().Problem, "kept stopping") {
		t.Fatalf("in use: %s, %+v", n.names(), n.report())
	}
	if again(); n.names() != "a" {
		t.Fatalf("after one more start: %s", n.names())
	}
	n.halt()
}

// Settings that can't be started with leave the ones before in use.
func TestNodeStaysWithWhatWorks(t *testing.T) {
	n := testNode(t, "http://127.0.0.1:1")
	ctx := t.Context()
	n.begin(ctx)
	n.use(ctx, modbusSetup("one", "a"))
	// A file where the buffer of the new device has to go.
	blocked := QueueDir(filepath.Join(n.cfg.DataDir, "app"), "smd_n~b")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	n.use(ctx, modbusSetup("two", "a", "b"))
	if r := n.report(); n.names() != "a" || r.Revision != "one" || n.refused != "two" || r.Problem == "" {
		t.Fatalf("in use: %s, %+v", n.names(), r)
	}
	n.use(ctx, modbusSetup("three", "c"))
	if r := n.report(); n.names() != "c" || r.Problem != "" {
		t.Fatalf("in use: %s, %+v", n.names(), r)
	}
	if _, err := os.Stat(QueueDir(filepath.Join(n.cfg.DataDir, "app"), "smd_n~a")); !os.IsNotExist(err) {
		t.Errorf("the buffer of a device that is gone stays: %v", err)
	}
	n.halt()
}

// A beacon that is taken away while it flashes is switched off first.
func TestNodeRetiresBeacons(t *testing.T) {
	var mu sync.Mutex
	on, off := 0, 0
	beacon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/on":
			on++
		case "/off":
			off++
		}
	}))
	defer beacon.Close()
	count := func() (int, int) { mu.Lock(); defer mu.Unlock(); return on, off }
	n := testNode(t, "http://127.0.0.1:1")
	ctx := t.Context()
	setup := func(revision, more string) Setup {
		return Setup{Revision: revision, Devices: []SetupDevice{{ID: "b", Section: "beacons", Name: "b",
			Spec: json.RawMessage(`{"writable": true, ` + more + `"switchOn": {"url": "` + beacon.URL + `/on"}, "switchOff": {"url": "` + beacon.URL + `/off"}}`)}}}
	}
	n.begin(ctx)
	n.use(ctx, setup("one", ""))
	src := func() Source {
		for _, ps := range n.agent().polls {
			return ps.src
		}
		return nil
	}
	if err := src().Write("beacon", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	n.use(ctx, setup("two", `"every": "20s", `))
	if a, b := count(); a != 1 || b != 0 {
		t.Fatalf("a change that has nothing to do with it: on %d, off %d", a, b)
	}
	if values, _ := src().Read(); values["wanted"] != true {
		t.Fatalf("the edge node forgot that it flashes: %v", values)
	}
	n.use(ctx, Setup{Revision: "three"})
	if _, b := count(); b != 1 {
		t.Fatalf("the beacon flashes on: off %d", b)
	}
	n.halt()
}

// Run goes on without a server that knows of this, and stops when told to.
func TestRunWithOldServer(t *testing.T) {
	asked := make(chan string, 100)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Path
		http.NotFound(w, r)
	}))
	defer old.Close()
	n := testNode(t, old.URL)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, n.cfg, n.log) }()
	for p := ""; p != setupPath; {
		select {
		case p = <-asked:
		case <-time.After(10 * time.Second):
			t.Fatal("it never asked")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it does not stop")
	}
}
