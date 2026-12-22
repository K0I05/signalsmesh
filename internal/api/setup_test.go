package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

// env is a running API on a fresh database with an install admin.
type env struct {
	t    *testing.T
	db   *store.Store
	eng  *engine.Engine
	srv  *httptest.Server
	root client
}

func newEnv(t *testing.T, name string) *env { return newEnvWith(t, name, Options{}) }

func newEnvWith(t *testing.T, name string, opts Options) *env {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ := db.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	token, _ := db.CreateAPIToken(ctx, admin.ID, "t")
	eng := engine.New(db)
	srv := httptest.NewServer(NewWithOptions(db, eng, nil, opts))
	t.Cleanup(srv.Close)
	return &env{t: t, db: db, eng: eng, srv: srv, root: client{t: t, base: srv.URL, auth: "Bearer " + token}}
}

func (e *env) workspace(name, slug string) string {
	return e.root.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": name, "slug": slug})["id"].(string)
}

func (e *env) device(ws, name string, labels map[string]string, typeID string) (id, token string) {
	body := map[string]any{"workspaceId": ws, "name": name, "labels": labels}
	if typeID != "" {
		body["deviceTypeId"] = typeID
	}
	out := e.root.must(201, "POST", "/api/v1/devices", body)
	return out["device"].(map[string]any)["id"].(string), out["token"].(string)
}

func (e *env) as(auth string) client { return client{t: e.t, base: e.srv.URL, auth: auth} }

// member adds a new user with a role on a workspace and signs in as them.
func (e *env) member(ws, role string) client {
	e.t.Helper()
	email := role + "-" + ws + "@test"
	u, err := e.db.CreateUser(e.t.Context(), store.User{Email: email})
	if err != nil {
		e.t.Fatal(err)
	}
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": email, "role": role})
	token, err := e.db.CreateAPIToken(e.t.Context(), u.ID, "t")
	if err != nil {
		e.t.Fatal(err)
	}
	return e.as("Bearer " + token)
}
