package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Integration test: runs only when SIGNALSMESH_TEST_DATABASE_URL points at a
// disposable Postgres (CI provides one).
func TestWorkspacesIntegration(t *testing.T) {
	url := os.Getenv("SIGNALSMESH_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SIGNALSMESH_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // second run must be a no-op
		if err := s.Migrate(ctx); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	parent, err := s.CreateWorkspace(ctx, model.Workspace{Name: "Installer", Slug: "installer"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateWorkspace(ctx, model.Workspace{Name: "Acme", Slug: "acme", ParentID: &parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(ctx, model.Workspace{Name: "Dup", Slug: "acme"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	bad := "00000000-0000-0000-0000-000000000000"
	if _, err := s.CreateWorkspace(ctx, model.Workspace{Name: "Orphan", Slug: "orphan", ParentID: &bad}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found for bad parent, got %v", err)
	}
	got, err := s.GetWorkspace(ctx, child.ID)
	if err != nil || got.ParentID == nil || *got.ParentID != parent.ID {
		t.Fatalf("get child: %+v %v", got, err)
	}
	if _, err := s.GetWorkspace(ctx, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	list, err := s.ListWorkspaces(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v %v", list, err)
	}
	var hyper bool
	_ = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM timescaledb_information.hypertables WHERE hypertable_name = 'stream_points')`).Scan(&hyper)
	t.Logf("stream_points is a hypertable: %v", hyper)
}
