package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/api"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func TestSync(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "smctl_sync"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ := db.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	token, _ := db.CreateAPIToken(ctx, admin.ID, "t")
	sm := httptest.NewServer(api.New(db, engine.New(db), nil))
	defer sm.Close()
	c := &client{cfg: config{Server: sm.URL, Token: token}, http: http.DefaultClient}
	for _, b := range []string{`{"name":"A","slug":"site-a"}`, `{"name":"B","slug":"site-b"}`} {
		if _, err := c.call("POST", "/api/v1/workspaces", "", strings.NewReader(b), "application/json"); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	var out bytes.Buffer
	if err := runSync(c, []string{"pull", dir}, &out); err != nil || !strings.Contains(out.String(), "Wrote 2") {
		t.Fatalf("pull: %v %s", err, out.String())
	}
	// Add a device type to site-a's file, as someone would in Git.
	f := filepath.Join(dir, "site-a.yaml")
	_ = os.WriteFile(f, []byte("apiVersion: signalsmesh/v1\ndeviceTypes:\n- name: Sensor\n  spec:\n    streams: [{name: temp, type: number}]\n    strict: false\n"), 0o644)
	out.Reset()
	if err := runSync(c, []string{"push", dir, "--dry-run"}, &out); !errors.Is(err, errChanges) || !regexp.MustCompile(`site-a +create +deviceType +Sensor`).MatchString(out.String()) {
		t.Fatalf("dry push: %v\n%s", err, out.String())
	}
	// A broken file stops the whole push before anything changes.
	_ = os.WriteFile(filepath.Join(dir, "site-b.yaml"), []byte("apiVersion: nope\n"), 0o644)
	if err := runSync(c, []string{"push", dir}, &out); err == nil || !strings.Contains(err.Error(), "site-b.yaml") {
		t.Fatalf("broken file: %v", err)
	}
	if err := runSync(c, []string{"push", dir, "--workspaces", "site-a"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runSync(c, []string{"push", dir, "--dry-run", "--workspaces", "site-a"}, &out); err != nil || !strings.Contains(out.String(), "0 change(s)") {
		t.Fatalf("after push: %v %s", err, out.String())
	}
}
