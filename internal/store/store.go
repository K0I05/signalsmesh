// Package store persists SignalsMesh data in PostgreSQL.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/K0I05/signalsmesh/internal/model"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique constraint is violated.
var ErrConflict = errors.New("already exists")

// ErrStale reports an update based on an outdated copy.
var ErrStale = errors.New("changed since it was loaded")

// Unavailable reports whether err is about the database or the connection to
// it, and not about what it was asked: the same may work a moment later.
func Unavailable(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		// 08 connection, 53 resources, 57 shut down or cancelled, 40 deadlock.
		return slices.Contains([]string{"08", "40", "53", "57"}, pg.Code[:2])
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || pgconn.SafeToRetry(err)
}

// dbtx is what queries run on: the pool, or a transaction inside InTx.
type dbtx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Store wraps a connection pool.
type Store struct {
	db         dbtx
	pool       *pgxpool.Pool
	quotaCache *quotaCache
	typeCache  *typeCache
	quality    *qualityCache
	live       *liveBuf
	ingest     *ingester  // nil inside InTx
	sent       *sentCache // nil inside InTx, which may be rolled back
	refused    *refusals
	vias       *viaNotes
}

// InTx runs fn with a Store whose every call is part of one transaction,
// committed when fn returns nil and rolled back otherwise. Inside another
// InTx it uses a savepoint. When ctx carries work of the engine (see
// WithWork), it fails with ErrTaken if another server has taken that over.
func (s *Store) InTx(ctx context.Context, fn func(tx *Store) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if s.ingest != nil { // not inside another InTx, which has checked
			if err := holds(ctx, tx); err != nil {
				return err
			}
		}
		return fn(&Store{db: tx, pool: s.pool, quotaCache: s.quotaCache, typeCache: s.typeCache, quality: s.quality, live: s.live, refused: s.refused, vias: s.vias})
	})
}

// minPool is the least number of database connections a server may use when
// its address does not set pool_max_conns. pgx's own default follows the
// number of processors, but these connections mostly wait for the database,
// and two of them are always taken: one tells the other servers that this
// one is there and one listens for live changes.
const minPool = 20

// sessionSettings make Postgres notice a server that is gone without closing
// its connections, for example when its computer loses power, or that hangs
// inside a transaction. Otherwise its locks could stay for hours.
const sessionSettings = `SET idle_in_transaction_session_timeout = '30s'; SET tcp_keepalives_idle = 10;
	SET tcp_keepalives_interval = 5; SET tcp_keepalives_count = 3; SET tcp_user_timeout = '30s'`

// Open connects to Postgres and checks the connection.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = max(cfg.MaxConns, minPool)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, sessionSettings)
		return err
	}
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	s := &Store{db: db, pool: db, quotaCache: &quotaCache{}, typeCache: &typeCache{}, quality: &qualityCache{}, sent: &sentCache{known: map[sentStream]bool{}}, vias: &viaNotes{}}
	s.startLive()
	s.startIngest()
	s.startRefusals()
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() {
	s.stopIngest()
	s.stopRefusals()
	s.stopLive()
	s.pool.Close()
}

// Ping checks the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies every embedded migration that has not run yet, in name order.
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, path := range names {
		name := strings.TrimPrefix(path, "migrations/")
		var done bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		sql, err := migrations.ReadFile(path)
		if err != nil {
			return err
		}
		err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name)
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// CreateWorkspace inserts a workspace.
func (s *Store) CreateWorkspace(ctx context.Context, w model.Workspace) (model.Workspace, error) {
	err := s.db.QueryRow(ctx,
		`INSERT INTO workspaces (parent_id, name, slug) VALUES ($1, $2, $3) RETURNING id, created_at`,
		w.ParentID, w.Name, w.Slug).Scan(&w.ID, &w.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return w, ErrConflict
		case "23503", "22P02":
			return w, ErrNotFound // unknown or malformed parent
		}
	}
	return w, err
}

// ListWorkspaces returns all workspaces ordered by name.
func (s *Store) ListWorkspaces(ctx context.Context) ([]model.Workspace, error) {
	rows, err := s.db.Query(ctx, `SELECT id, parent_id, name, slug, created_at FROM workspaces ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Workspace, error) {
		var w model.Workspace
		err := r.Scan(&w.ID, &w.ParentID, &w.Name, &w.Slug, &w.CreatedAt)
		return w, err
	})
}

// GetWorkspace returns one workspace by ID.
func (s *Store) GetWorkspace(ctx context.Context, id string) (model.Workspace, error) {
	var w model.Workspace
	err := s.db.QueryRow(ctx, `SELECT id, parent_id, name, slug, created_at FROM workspaces WHERE id::text = $1`, id).
		Scan(&w.ID, &w.ParentID, &w.Name, &w.Slug, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, ErrNotFound
	}
	return w, err
}

// WorkspaceBySlug returns one workspace by slug.
func (s *Store) WorkspaceBySlug(ctx context.Context, slug string) (model.Workspace, error) {
	var w model.Workspace
	err := s.db.QueryRow(ctx, `SELECT id, parent_id, name, slug, created_at FROM workspaces WHERE slug = $1`, slug).
		Scan(&w.ID, &w.ParentID, &w.Name, &w.Slug, &w.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, ErrNotFound
	}
	return w, err
}

// setupLockKey serializes start-up work (migrations, the first admin)
// when several servers start at once.
const setupLockKey = 0x534d5345545550 // "SMSETUP"

// Exclusive runs fn while holding the start-up lock, waiting for any other
// server that holds it.
func (s *Store) Exclusive(ctx context.Context, fn func() error) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, setupLockKey); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, setupLockKey) //nolint:errcheck
	return fn()
}

// Pool exposes the connection pool, for tests and maintenance tools.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }
