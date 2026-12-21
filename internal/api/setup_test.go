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
	srv  *httptest.Server
	root client
}

func newEnv(t *testing.T, name string) *env {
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
	srv := httptest.NewServer(New(db, engine.New(db), nil))
	t.Cleanup(srv.Close)
	return &env{t: t, db: db, srv: srv, root: client{t: t, base: srv.URL, auth: "Bearer " + token}}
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
