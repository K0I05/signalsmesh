package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/K0I05/signalsmesh/internal/secrets"
)

func (e *env) dbQueryRow(sql string, dest ...any) error {
	return e.db.Pool().QueryRow(e.t.Context(), sql).Scan(dest...)
}

func (e *env) dbExec(sql string, args ...any) (pgconn.CommandTag, error) {
	return e.db.Pool().Exec(e.t.Context(), sql, args...)
}

func (e *env) vaultForTest() *secrets.Vault {
	return &secrets.Vault{DB: e.db, Sealer: testSealer(e.t)}
}

func newHTTPServer(t *testing.T, h http.Handler) string {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func stringify(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
