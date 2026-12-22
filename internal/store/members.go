package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrOwnerOnly means only an owner may change another owner.
var ErrOwnerOnly = errors.New("only owners can change or remove an owner")

// ErrLastOwner means a top-level workspace would be left without an owner.
var ErrLastOwner = errors.New("a top-level workspace needs at least one owner")

// guardOwner locks the workspace's membership and checks that taking the
// owner role from userID is allowed. A nested workspace may be left without
// an owner of its own, because its parent's owners also own it.
func guardOwner(ctx context.Context, tx pgx.Tx, ws, userID string, byOwner bool) (role string, err error) {
	var top bool
	if err := tx.QueryRow(ctx, `SELECT parent_id IS NULL FROM workspaces WHERE id::text = $1 FOR UPDATE`, ws).Scan(&top); err != nil {
		return "", mapErr(err)
	}
	err = tx.QueryRow(ctx, `SELECT role FROM memberships WHERE workspace_id::text = $1 AND user_id::text = $2`, ws, userID).Scan(&role)
	if err != nil || role != "owner" {
		return role, mapErr(err)
	}
	if !byOwner {
		return role, ErrOwnerOnly
	}
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memberships
		WHERE workspace_id::text = $1 AND role = 'owner' AND user_id::text <> $2`, ws, userID).Scan(&others); err != nil {
		return role, err
	}
	if top && others == 0 {
		return role, ErrLastOwner
	}
	return role, nil
}

// ChangeMember adds a member or changes their role. byOwner says whether the
// person doing it is an owner.
func (s *Store) ChangeMember(ctx context.Context, m Membership, byOwner bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if m.Role != "owner" {
			if _, err := guardOwner(ctx, tx, m.WorkspaceID, m.UserID, byOwner); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, $3)
			ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, m.WorkspaceID, m.UserID, m.Role)
		return mapErr(err)
	})
}

// RemoveMember takes a user out of a workspace and its teams.
func (s *Store) RemoveMember(ctx context.Context, ws, userID string, byOwner bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := guardOwner(ctx, tx, ws, userID, byOwner); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM team_members WHERE user_id::text = $2
			AND team_id IN (SELECT id FROM teams WHERE workspace_id::text = $1)`, ws, userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM memberships WHERE workspace_id::text = $1 AND user_id::text = $2`, ws, userID)
		return err
	})
}

// Invite is a pending invitation to a workspace.
type Invite struct {
	ID            string    `json:"id"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
	Email         string    `json:"email"`
	Role          string    `json:"role"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

const inviteSelect = `SELECT i.id::text, i.workspace_id::text, w.name, i.email, i.role, i.created_at, i.expires_at
	FROM invites i JOIN workspaces w ON w.id = i.workspace_id `

func scanInvite(r pgx.Row) (Invite, error) {
	var i Invite
	err := r.Scan(&i.ID, &i.WorkspaceID, &i.WorkspaceName, &i.Email, &i.Role, &i.CreatedAt, &i.ExpiresAt)
	return i, mapErr(err)
}

// CreateInvite records an invitation, replacing an earlier one for the same
// email, whose link stops working. It returns the secret for the link.
func (s *Store) CreateInvite(ctx context.Context, ws, email, role, by string, ttl time.Duration) (Invite, string, error) {
	token, hash := NewToken("smn_")
	var id string
	err := s.db.QueryRow(ctx, `
		INSERT INTO invites (workspace_id, email, role, token_hash, invited_by, expires_at)
		VALUES ($1, lower($2), $3, $4, $5, now() + $6::interval)
		ON CONFLICT (workspace_id, email) DO UPDATE SET role = EXCLUDED.role, token_hash = EXCLUDED.token_hash,
			invited_by = EXCLUDED.invited_by, created_at = now(), expires_at = EXCLUDED.expires_at
		RETURNING id::text`, ws, email, role, hash, by, ttl.String()).Scan(&id)
	if err != nil {
		return Invite{}, "", mapErr(err)
	}
	i, err := scanInvite(s.db.QueryRow(ctx, inviteSelect+`WHERE i.id::text = $1`, id))
	return i, token, err
}

// Invites lists a workspace's invitations that can still be accepted.
func (s *Store) Invites(ctx context.Context, ws string) ([]Invite, error) {
	rows, err := s.db.Query(ctx, inviteSelect+`WHERE i.workspace_id::text = $1 AND i.expires_at > now() ORDER BY i.email`, ws)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invite, error) { return scanInvite(r) })
}

// InviteByToken returns the live invitation a link opens.
func (s *Store) InviteByToken(ctx context.Context, token string) (Invite, error) {
	return scanInvite(s.db.QueryRow(ctx, inviteSelect+`WHERE i.token_hash = $1 AND i.expires_at > now()`, HashToken(token)))
}

// DeleteInvite withdraws an invitation.
func (s *Store) DeleteInvite(ctx context.Context, ws, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM invites WHERE workspace_id::text = $1 AND id::text = $2`, ws, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// AcceptInvite uses up an invitation: it creates the account if the email has
// none, and joins it to the workspace. It never lowers a role the person
// already has. created reports whether the account is new.
func (s *Store) AcceptInvite(ctx context.Context, token, name, passwordHash string) (u User, created bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var ws, email, role string
		if err := tx.QueryRow(ctx, `DELETE FROM invites WHERE token_hash = $1 AND expires_at > now()
			RETURNING workspace_id::text, email, role`, HashToken(token)).Scan(&ws, &email, &role); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id, email, name, is_admin, created_at FROM users WHERE email = $1`, email).
			Scan(&u.ID, &u.Email, &u.Name, &u.IsAdmin, &u.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			if passwordHash == "" {
				return ErrConflict
			}
			created = true
			u.Name = name
			err = tx.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, email_verified_at) VALUES ($1, $2, $3, now())
				RETURNING id, email, created_at`, email, name, passwordHash).Scan(&u.ID, &u.Email, &u.CreatedAt)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, $3)
			ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role
			WHERE array_position(ARRAY['viewer','editor','admin','owner'], EXCLUDED.role)
			    > array_position(ARRAY['viewer','editor','admin','owner'], memberships.role)`, ws, u.ID, role)
		return err
	})
	return u, created, mapErr(err)
}
