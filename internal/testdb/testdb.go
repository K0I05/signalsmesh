// Package testdb gives each test package its own fresh database.
package testdb

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// URL creates (or recreates) a database named sm_test_<name> on the server in
// SIGNALSMESH_TEST_DATABASE_URL and returns its URL. The test is skipped when
// that variable is not set.
func URL(t *testing.T, name string) string {
	t.Helper()
	base := os.Getenv("SIGNALSMESH_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("SIGNALSMESH_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	db := pgx.Identifier{"sm_test_" + name}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+db+" WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/sm_test_" + name
	return u.String()
}
