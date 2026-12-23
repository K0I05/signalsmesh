package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/api"
	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func TestPacksAndSecrets(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "smctl_extras"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ := db.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	token, _ := db.CreateAPIToken(ctx, admin.ID, "t")
	sealer, _ := auth.NewSealer(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	sm := httptest.NewServer(api.NewWithOptions(db, engine.New(db), nil, api.Options{Sealer: sealer}))
	defer sm.Close()
	c := &client{cfg: config{Server: sm.URL, Token: token}, http: http.DefaultClient}
	if _, err := c.call("POST", "/api/v1/workspaces", "", strings.NewReader(`{"name":"A","slug":"site-a"}`), "application/json"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmdPacks(c, nil, &out); err != nil || !strings.Contains(out.String(), "kind=cold-storage") {
		t.Fatalf("list: %v %s", err, out.String())
	}
	out.Reset()
	if err := cmdPacks(c, []string{"install", "cold-chain", "site-a", "--dry-run"}, &out); err != nil || !strings.Contains(out.String(), "Dry run: 8 change(s)") {
		t.Fatalf("dry install: %v %s", err, out.String())
	}
	out.Reset()
	if err := cmdSecrets(c, []string{"set", "site-a", "api-key"}, strings.NewReader("hunter2\n"), &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := cmdSecrets(c, []string{"site-a"}, nil, &out); err != nil || !strings.Contains(out.String(), "api-key") || strings.Contains(out.String(), "hunter2") {
		t.Fatalf("list secrets: %v %s", err, out.String())
	}
	if err := cmdSecrets(c, []string{"rm", "site-a", "api-key"}, nil, &out); err != nil {
		t.Fatal(err)
	}
}
