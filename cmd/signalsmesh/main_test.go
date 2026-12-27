package main

import (
	"context"
	"errors"
	"testing"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

// A password that is refused must leave no account behind, or the next start
// would skip the first admin and nobody could sign in.
func TestBootstrapAdminRefusesShortPassword(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "bootstrap"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bootstrapAdmin(ctx, db, "admin@example.com", "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatalf("got %v, want ErrWeakPassword", err)
	}
	if n, err := db.CountUsers(ctx); err != nil || n != 0 {
		t.Fatalf("%d users after a refused password (%v), want none", n, err)
	}
	if err := bootstrapAdmin(ctx, db, "admin@example.com", "long enough now"); err != nil {
		t.Fatal(err)
	}
	if n, err := db.CountUsers(ctx); err != nil || n != 1 {
		t.Fatalf("%d users after a good password (%v), want one", n, err)
	}
}
