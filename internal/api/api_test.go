package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

type fakeStore struct{ items []model.Workspace }

func (f *fakeStore) Ping(context.Context) error { return nil }
func (f *fakeStore) ListWorkspaces(context.Context) ([]model.Workspace, error) {
	return f.items, nil
}
func (f *fakeStore) GetWorkspace(_ context.Context, id string) (model.Workspace, error) {
	for _, w := range f.items {
		if w.ID == id {
			return w, nil
		}
	}
	return model.Workspace{}, store.ErrNotFound
}
func (f *fakeStore) CreateWorkspace(_ context.Context, w model.Workspace) (model.Workspace, error) {
	for _, e := range f.items {
		if e.Slug == w.Slug {
			return w, store.ErrConflict
		}
	}
	w.ID, w.CreatedAt = "ws-"+w.Slug, time.Now()
	f.items = append(f.items, w)
	return w, nil
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestWorkspaces(t *testing.T) {
	h := New(&fakeStore{}, nil)
	if rec := do(t, h, "GET", "/api/v1/workspaces", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty list: %d %s", rec.Code, rec.Body)
	}
	rec := do(t, h, "POST", "/api/v1/workspaces", `{"name":"Acme Facilities","slug":"acme"}`)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var got model.Workspace
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.ID != "ws-acme" {
		t.Fatalf("unexpected body %s", rec.Body)
	}
	if rec := do(t, h, "POST", "/api/v1/workspaces", `{"name":"Again","slug":"acme"}`); rec.Code != 409 {
		t.Fatalf("duplicate: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/api/v1/workspaces", `{"name":"Bad","slug":"Bad Slug"}`); rec.Code != 400 {
		t.Fatalf("bad slug: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/workspaces/ws-acme", ""); rec.Code != 200 {
		t.Fatalf("get: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/workspaces/nope", ""); rec.Code != 404 {
		t.Fatalf("missing: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/healthz", ""); rec.Code != 200 {
		t.Fatalf("health: %d", rec.Code)
	}
}
