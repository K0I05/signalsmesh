package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/access"
)

const grantCols = `id::text, owner_workspace::text, COALESCE(resource_id::text, ''), selector,
	grantee_kind, COALESCE(grantee_id::text, ''), permissions, streams, data_from, expires_at, revoked_at, reshare,
	COALESCE(parent_grant_id::text, ''), granted_by_workspace::text, COALESCE(link_token, '')`

func scanGrant(r pgx.Row) (access.Grant, error) {
	var g access.Grant
	var sel []byte
	var perms []string
	err := r.Scan(&g.ID, &g.OwnerWorkspace, &g.ResourceID, &sel, &g.GranteeKind, &g.GranteeID,
		&perms, &g.Streams, &g.DataFrom, &g.ExpiresAt, &g.RevokedAt, &g.Reshare, &g.ParentGrantID, &g.GrantedBy, &g.LinkToken)
	if err != nil {
		return g, mapErr(err)
	}
	for _, p := range perms {
		g.Permissions = append(g.Permissions, access.Permission(p))
	}
	if len(sel) > 0 {
		g.Selector = &access.Selector{}
		if err := json.Unmarshal(sel, g.Selector); err != nil {
			return g, err
		}
	}
	return g, nil
}

func collectGrants(rows pgx.Rows, err error) ([]access.Grant, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (access.Grant, error) { return scanGrant(r) })
}

// CreateGrant inserts a grant.
func (s *Store) CreateGrant(ctx context.Context, g access.Grant, createdBy string) (access.Grant, error) {
	var sel []byte
	if g.Selector != nil {
		sel, _ = json.Marshal(g.Selector)
	}
	perms := make([]string, len(g.Permissions))
	for i, p := range g.Permissions {
		perms[i] = string(p)
	}
	if g.Streams == nil {
		g.Streams = []string{}
	}
	if g.GrantedBy == "" {
		g.GrantedBy = g.OwnerWorkspace
	}
	if g.LinkToken = ""; g.GranteeKind == access.GranteePublic {
		g.LinkToken, _ = NewToken("sml_")
	}
	return scanGrant(s.db.QueryRow(ctx, `
		INSERT INTO grants (owner_workspace, resource_id, selector, grantee_kind, grantee_id,
			permissions, streams, data_from, expires_at, reshare, created_by, parent_grant_id, granted_by_workspace, link_token)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4, NULLIF($5, '')::uuid, $6, $7, $8, $9, $10, NULLIF($11, '')::uuid,
			NULLIF($12, '')::uuid, $13, NULLIF($14, ''))
		RETURNING `+grantCols,
		g.OwnerWorkspace, g.ResourceID, sel, g.GranteeKind, g.GranteeID,
		perms, g.Streams, g.DataFrom, g.ExpiresAt, g.Reshare, createdBy, g.ParentGrantID, g.GrantedBy, g.LinkToken))
}

// GetGrant returns one grant.
func (s *Store) GetGrant(ctx context.Context, id string) (access.Grant, error) {
	return scanGrant(s.db.QueryRow(ctx, `SELECT `+grantCols+` FROM grants WHERE id::text = $1`, id))
}

// GrantByLink returns the public grant a link token opens, live or not.
func (s *Store) GrantByLink(ctx context.Context, token string) (access.Grant, error) {
	return scanGrant(s.db.QueryRow(ctx, `SELECT `+grantCols+` FROM grants WHERE link_token = $1 AND grantee_kind = 'public'`, token))
}

// HasPublicLink reports whether a live public link opens the resource itself.
func (s *Store) HasPublicLink(ctx context.Context, resourceID string, now time.Time) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM grants WHERE resource_id::text = $1 AND grantee_kind = 'public'
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $2))`, resourceID, now).Scan(&ok)
	return ok, err
}

// RevokeGrant marks a grant and every re-share made from it revoked now.
// Revoking twice is a no-op.
func (s *Store) RevokeGrant(ctx context.Context, id string) (access.Grant, error) {
	_, err := s.db.Exec(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM grants WHERE id::text = $1
			UNION ALL
			SELECT g.id FROM grants g JOIN tree t ON g.parent_grant_id = t.id
		)
		UPDATE grants SET revoked_at = COALESCE(revoked_at, now()) WHERE id IN (SELECT id FROM tree)`, id)
	if err != nil {
		return access.Grant{}, mapErr(err)
	}
	return s.GetGrant(ctx, id)
}

// GrantsByOwner lists grants on a workspace's resources plus grants the
// workspace passed on from shares it received, newest first.
func (s *Store) GrantsByOwner(ctx context.Context, workspaceID string) ([]access.Grant, error) {
	gs, err := collectGrants(s.db.Query(ctx, `SELECT `+grantCols+` FROM grants
		WHERE owner_workspace::text = $1 OR granted_by_workspace::text = $1 ORDER BY created_at DESC`, workspaceID))
	if err != nil {
		return nil, err
	}
	var users []string
	for _, g := range gs {
		if g.GranteeKind == access.GranteeUser {
			users = append(users, g.GranteeID)
		}
	}
	if len(users) == 0 {
		return gs, nil
	}
	rows, err := s.db.Query(ctx, `SELECT id::text, email FROM users WHERE id::text = ANY($1)`, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	emails := map[string]string{}
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		emails[id] = email
	}
	for i := range gs {
		gs[i].GranteeEmail = emails[gs[i].GranteeID]
	}
	return gs, rows.Err()
}

// GrantsFor returns the live grants a principal can use, optionally limited
// to one owner workspace.
func (s *Store) GrantsFor(ctx context.Context, p access.Principal, ownerWorkspace string, now time.Time) ([]access.Grant, error) {
	return collectGrants(s.db.Query(ctx, `
		SELECT `+grantCols+` FROM grants
		WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $5)
		  AND ($4 = '' OR owner_workspace::text = $4)
		  AND ( ($6 AND grantee_kind = 'public')
		     OR (NOT $6 AND grantee_kind = 'user' AND grantee_id::text = $1)
		     OR (NOT $6 AND grantee_kind = 'workspace' AND grantee_id::text = ANY($2))
		     OR (NOT $6 AND grantee_kind = 'team' AND grantee_id::text = ANY($3)) )
		ORDER BY created_at`,
		p.UserID, p.Workspaces, p.Teams, ownerWorkspace, now, p.Public))
}
