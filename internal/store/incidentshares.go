package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// IncidentShare lets another workspace follow an incident.
type IncidentShare struct {
	ID            string     `json:"id"`
	IncidentID    string     `json:"-"`
	WorkspaceID   string     `json:"workspaceId"`
	WorkspaceName string     `json:"workspaceName"`
	Response      bool       `json:"response"` // they see what was sent to devices
	Notes         bool       `json:"notes"`    // they may write notes
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	CreatedBy     string     `json:"createdBy"`
	EndedAt       *time.Time `json:"endedAt,omitempty"`
	EndedBy       string     `json:"endedBy,omitempty"`
}

const incidentShareCols = `h.id::text, h.incident_id::text, h.workspace_id::text, (SELECT w.name FROM workspaces w WHERE w.id = h.workspace_id),
	h.response, h.notes, h.expires_at, h.created_at, h.created_by_name, h.ended_at, h.ended_by_name`

// shareLive picks the shares h that count at the time in a parameter.
func shareLive(now string) string {
	return `h.ended_at IS NULL AND (h.expires_at IS NULL OR h.expires_at > ` + now + `)`
}

func (s *Store) incidentShares(ctx context.Context, sql string, args ...any) ([]IncidentShare, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IncidentShare])
}

// SharesOfIncident lists whom an incident is or was shared with, the oldest first.
func (s *Store) SharesOfIncident(ctx context.Context, id string) ([]IncidentShare, error) {
	return s.incidentShares(ctx, `SELECT `+incidentShareCols+` FROM incident_shares h WHERE h.incident_id = $1::uuid ORDER BY h.created_at, h.id`, uid(id))
}

// SharedIncident returns the shares through which any of the workspaces
// follows an incident now.
func (s *Store) SharedIncident(ctx context.Context, id string, workspaces []string, now time.Time) ([]IncidentShare, error) {
	return s.incidentShares(ctx, `SELECT `+incidentShareCols+` FROM incident_shares h
		WHERE h.incident_id = $1::uuid AND h.workspace_id = ANY($2::uuid[]) AND `+shareLive("$3")+` ORDER BY h.created_at, h.id`, uid(id), uids(workspaces), now)
}

// IncidentsSharedWith lists the incidents that the workspaces follow and do
// not have themselves, open or closed, the newest first.
func (s *Store) IncidentsSharedWith(ctx context.Context, workspaces []string, open bool, now time.Time, limit int) ([]Incident, error) {
	rows, err := s.db.Query(ctx, `SELECT `+incidentCols+` FROM incidents i WHERE (i.closed_at IS NULL) = $2 AND i.workspace_id <> ALL($1::uuid[])
		AND EXISTS (SELECT 1 FROM incident_shares h WHERE h.incident_id = i.id AND h.workspace_id = ANY($1::uuid[]) AND `+shareLive("$3")+`)
		ORDER BY i.created_at DESC, i.id LIMIT $4`, uids(workspaces), open, now, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Incident, error) { return scanIncident(r) })
}

// ShareIncident lets a workspace follow an incident, in place of the share it
// has if there is one.
func (s *Store) ShareIncident(ctx context.Context, h IncidentShare, partnerOf string) error {
	err := s.InTx(ctx, func(tx *Store) error {
		// One at a time.
		if _, err := tx.db.Exec(ctx, `SELECT 1 FROM incidents WHERE id = $1::uuid FOR NO KEY UPDATE`, h.IncidentID); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `UPDATE incident_shares SET ended_at = $3, ended_by_name = $4
			WHERE incident_id = $1::uuid AND workspace_id = $2::uuid AND ended_at IS NULL AND (expires_at IS NULL OR expires_at > $3)`, h.IncidentID, uid(h.WorkspaceID), h.CreatedAt, h.CreatedBy)
		if err != nil {
			return err
		}
		if _, err := tx.db.Exec(ctx, `UPDATE incident_shares SET ended_at = expires_at
			WHERE incident_id = $1::uuid AND workspace_id = $2::uuid AND ended_at IS NULL`, h.IncidentID, uid(h.WorkspaceID)); err != nil {
			return err
		}
		var name string
		if err := tx.db.QueryRow(ctx, `INSERT INTO incident_shares (incident_id, workspace_id, response, notes, expires_at, created_at, created_by_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING (SELECT name FROM workspaces WHERE id = $2)`,
			h.IncidentID, uid(h.WorkspaceID), h.Response, h.Notes, h.ExpiresAt, h.CreatedAt, h.CreatedBy).Scan(&name); err != nil {
			return mapErr(err)
		}
		if partnerOf != "" {
			if err := tx.AddIncidentPartner(ctx, partnerOf, h.WorkspaceID, h.CreatedBy); err != nil {
				return err
			}
		}
		text := "Shared with " + name
		if tag.RowsAffected() > 0 {
			text = "Changed what " + name + " sees"
		}
		return tx.log(ctx, h.IncidentID, h.CreatedAt, h.CreatedBy, LogShare, text)
	})
	if err == nil {
		s.touchIncident(h.IncidentID)
	}
	return err
}

// EndIncidentShare takes a share back. ErrNotFound means that it has ended.
func (s *Store) EndIncidentShare(ctx context.Context, incident, id, by string, now time.Time) error {
	err := s.InTx(ctx, func(tx *Store) error {
		var name string
		if err := tx.db.QueryRow(ctx, `UPDATE incident_shares h SET ended_at = $3, ended_by_name = $4
			WHERE h.id = $2::uuid AND h.incident_id = $1::uuid AND `+shareLive("$3")+` RETURNING (SELECT name FROM workspaces WHERE id = h.workspace_id)`,
			uid(incident), uid(id), now, by).Scan(&name); err != nil {
			return mapErr(err)
		}
		return tx.log(ctx, incident, now, by, LogShare, "No longer shared with "+name)
	})
	if err == nil {
		s.touchIncident(incident)
	}
	return err
}

// IncidentPartner is a workspace that editors may share incidents with.
type IncidentPartner struct {
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	AddedAt     time.Time `json:"addedAt"`
	AddedBy     string    `json:"addedBy"`
}

// IncidentPartners lists them by name.
func (s *Store) IncidentPartners(ctx context.Context, ws string) ([]IncidentPartner, error) {
	rows, err := s.db.Query(ctx, `SELECT w.id::text, w.name, p.added_at, p.added_by_name FROM incident_partners p JOIN workspaces w ON w.id = p.partner_id
		WHERE p.workspace_id = $1::uuid ORDER BY w.name, w.id`, uid(ws))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IncidentPartner])
}

// AddIncidentPartner lets editors share with a workspace.
func (s *Store) AddIncidentPartner(ctx context.Context, ws, partner, by string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO incident_partners (workspace_id, partner_id, added_by_name) VALUES ($1::uuid, $2::uuid, $3) ON CONFLICT DO NOTHING`, uid(ws), uid(partner), by)
	return mapErr(err)
}

// RemoveIncidentPartner takes that back. Shares there are stay.
func (s *Store) RemoveIncidentPartner(ctx context.Context, ws, partner string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM incident_partners WHERE workspace_id = $1::uuid AND partner_id = $2::uuid`, uid(ws), uid(partner))
	return err
}
