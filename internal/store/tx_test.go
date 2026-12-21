package store

import (
	"context"
	"errors"
	"testing"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func TestInTx(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, testdb.URL(t, "store_tx"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err = s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.CreateWorkspace(ctx, model.Workspace{Name: "Gone", Slug: "gone"}); err != nil {
			return err
		}
		// Nested writes (which begin their own transaction) join this one.
		ws, _ := tx.WorkspaceBySlug(ctx, "gone")
		if _, _, err := tx.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "d"}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := s.WorkspaceBySlug(ctx, "gone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rolled-back workspace still there: %v", err)
	}
	if err := s.InTx(ctx, func(tx *Store) error {
		_, err := tx.CreateWorkspace(ctx, model.Workspace{Name: "Kept", Slug: "kept"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WorkspaceBySlug(ctx, "kept"); err != nil {
		t.Fatal(err)
	}
}
