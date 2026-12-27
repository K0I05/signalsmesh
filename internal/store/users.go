package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// User is a person who signs in with a password, single sign-on or API tokens.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	IsAdmin   bool      `json:"isAdmin"`
	CreatedAt time.Time `json:"createdAt"`
}

// Membership ties a user to a workspace with a role.
type Membership struct {
	WorkspaceID string `json:"workspaceId"`
	UserID      string `json:"userId"`
	Email       string `json:"email,omitempty"`
	Role        string `json:"role"`
}

// NewToken returns a random secret with the given prefix and its hash.
func NewToken(prefix string) (token string, hash []byte) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token)
}

// HashToken returns the stored form of a token.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func mapErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return ErrConflict
		case "23503", "22P02":
			return ErrNotFound
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// CountUsers returns how many users exist.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser inserts a user.
func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	err := s.db.QueryRow(ctx,
		`INSERT INTO users (email, name, is_admin) VALUES (lower($1), $2, $3) RETURNING id, email, created_at`,
		u.Email, u.Name, u.IsAdmin).Scan(&u.ID, &u.Email, &u.CreatedAt)
	return u, mapErr(err)
}

// UserByEmail looks a user up by email.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := s.db.QueryRow(ctx, `SELECT id, email, name, is_admin, created_at FROM users WHERE email = lower($1)`, email).
		Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.CreatedAt)
	return u, mapErr(err)
}

// TokenDays is how long an API token lasts when nobody says otherwise.
const TokenDays = 365

// CreateAPIToken issues a new token for a user, good for TokenDays, and
// returns the secret once.
func (s *Store) CreateAPIToken(ctx context.Context, userID, name string) (string, error) {
	token, _, err := s.CreateAPITokenFor(ctx, userID, name, TokenDays)
	return token, err
}

// CreateAPITokenFor is CreateAPIToken for a number of days; 0 is until it is
// revoked.
func (s *Store) CreateAPITokenFor(ctx context.Context, userID, name string, days int) (token string, expires *time.Time, err error) {
	token, hash := NewToken("smu_")
	err = s.db.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, token_hash, expires_at)
		VALUES ($1, $2, $3, CASE WHEN $4::int > 0 THEN now() + make_interval(days => $4::int) END) RETURNING expires_at`,
		userID, name, hash, days).Scan(&expires)
	return token, expires, mapErr(err)
}

// UserByToken resolves a live API token to its user.
func (s *Store) UserByToken(ctx context.Context, token string) (User, error) {
	var u User
	err := s.db.QueryRow(ctx, `
		UPDATE api_tokens t SET last_used_at = now()
		FROM users u
		WHERE t.token_hash = $1 AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > now())
			AND u.id = t.user_id AND NOT u.disabled
		RETURNING u.id, u.email, u.name, u.is_admin, u.created_at`, HashToken(token)).
		Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.CreatedAt)
	return u, mapErr(err)
}

// SetMember adds or updates a workspace membership.
func (s *Store) SetMember(ctx context.Context, m Membership) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
		m.WorkspaceID, m.UserID, m.Role)
	return mapErr(err)
}

// Memberships lists a user's workspace memberships.
func (s *Store) Memberships(ctx context.Context, userID string) ([]Membership, error) {
	rows, err := s.db.Query(ctx, `SELECT workspace_id::text, user_id::text, role FROM memberships WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Membership, error) {
		var m Membership
		err := r.Scan(&m.WorkspaceID, &m.UserID, &m.Role)
		return m, err
	})
}

// Members lists the members of a workspace.
func (s *Store) Members(ctx context.Context, workspaceID string) ([]Membership, error) {
	rows, err := s.db.Query(ctx, `
		SELECT m.workspace_id, m.user_id, u.email, m.role
		FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id::text = $1 ORDER BY u.email`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Membership, error) {
		var m Membership
		err := r.Scan(&m.WorkspaceID, &m.UserID, &m.Email, &m.Role)
		return m, err
	})
}

// TeamIDs lists the teams a user belongs to.
func (s *Store) TeamIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT team_id::text FROM team_members WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// WorkspaceParents returns every workspace's parent, for ancestor lookups.
func (s *Store) WorkspaceParents(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, parent_id::text FROM workspaces WHERE parent_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, parent string
		if err := rows.Scan(&id, &parent); err != nil {
			return nil, err
		}
		out[id] = parent
	}
	return out, rows.Err()
}

// Audit appends an audit log entry. Failures are returned but callers
// usually log and continue.
func (s *Store) Audit(ctx context.Context, workspaceID, actorID, action, target string, grantID *string, detail any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO audit_log (workspace_id, actor_id, action, target, grant_id, detail)
		VALUES (NULLIF($1, '')::uuid, NULLIF($2, '')::uuid, $3, $4, $5, $6)`,
		workspaceID, actorID, action, target, grantID, detail)
	return err
}

// AuditEntry is one audit log row.
type AuditEntry struct {
	At      time.Time      `json:"at"`
	ActorID *string        `json:"actorId"`
	Action  string         `json:"action"`
	Target  string         `json:"target"`
	GrantID *string        `json:"grantId"`
	Detail  map[string]any `json:"detail"`
}

// AuditLog returns a workspace's newest audit entries.
func (s *Store) AuditLog(ctx context.Context, workspaceID string, limit int) ([]AuditEntry, error) {
	rows, err := s.db.Query(ctx, `
		SELECT at, actor_id::text, action, target, grant_id::text, detail FROM audit_log
		WHERE workspace_id::text = $1 ORDER BY at DESC, id DESC LIMIT $2`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditEntry, error) {
		var e AuditEntry
		err := r.Scan(&e.At, &e.ActorID, &e.Action, &e.Target, &e.GrantID, &e.Detail)
		return e, err
	})
}
