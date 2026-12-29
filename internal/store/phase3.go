package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Ancestors returns a workspace and its ancestors, nearest first.
func (s *Store) Ancestors(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, 0 AS depth FROM workspaces WHERE id = $1
			UNION ALL
			SELECT w.id, w.parent_id, up.depth + 1 FROM workspaces w JOIN up ON w.id = up.parent_id
		) SELECT id::text FROM up ORDER BY depth`, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Descendants returns a workspace and every workspace under it.
func (s *Store) Descendants(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM workspaces WHERE id = $1
			UNION ALL
			SELECT w.id FROM workspaces w JOIN tree ON w.parent_id = tree.id
		) SELECT id::text FROM tree`, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ---- Secrets ----

// Secret describes a stored secret; the value is never returned.
type Secret struct {
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// PutSecret stores a sealed secret value, replacing any with the same name.
func (s *Store) PutSecret(ctx context.Context, ws, name, sealed string) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO workspace_secrets (workspace_id, name, sealed) VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, name) DO UPDATE SET sealed = EXCLUDED.sealed, updated_at = now()`, ws, name, sealed)
	return mapErr(err)
}

// DeleteSecret removes a secret.
func (s *Store) DeleteSecret(ctx context.Context, ws, name string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM workspace_secrets WHERE workspace_id = $1 AND name = $2`, ws, name)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// Secrets lists the secrets of a workspace without values.
func (s *Store) Secrets(ctx context.Context, ws string) ([]Secret, error) {
	rows, err := s.db.Query(ctx, `SELECT workspace_id::text, name, created_at, updated_at FROM workspace_secrets
		WHERE workspace_id = $1 ORDER BY name`, ws)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Secret, error) {
		var x Secret
		return x, r.Scan(&x.WorkspaceID, &x.Name, &x.CreatedAt, &x.UpdatedAt)
	})
}

// FindSecret returns the sealed value of the nearest secret with this name
// in chain (a workspace then its ancestors) and the workspace that holds it.
func (s *Store) FindSecret(ctx context.Context, chain []string, name string) (sealed, ws string, err error) {
	err = s.db.QueryRow(ctx, `
		SELECT sealed, workspace_id::text FROM workspace_secrets
		WHERE name = $2 AND workspace_id::text = ANY($1)
		ORDER BY array_position($1, workspace_id::text) LIMIT 1`, chain, name).Scan(&sealed, &ws)
	return sealed, ws, mapErr(err)
}

// ---- Integrations ----

// Integration receives data from another system over HTTP.
type Integration struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	Received    int64           `json:"received"`
	LastSeenAt  *time.Time      `json:"lastSeenAt"`
	LastError   string          `json:"lastError"`
	CreatedAt   time.Time       `json:"createdAt"`
}

const integrationCols = `id::text, workspace_id::text, name, spec, enabled, received, last_seen_at, last_error, created_at`

func scanIntegration(r pgx.Row) (Integration, error) {
	var i Integration
	err := r.Scan(&i.ID, &i.WorkspaceID, &i.Name, &i.Spec, &i.Enabled, &i.Received, &i.LastSeenAt, &i.LastError, &i.CreatedAt)
	return i, mapErr(err)
}

// CreateIntegration inserts an integration and returns its URL token once.
func (s *Store) CreateIntegration(ctx context.Context, in Integration) (Integration, string, error) {
	token, hash := NewToken("smi_")
	out, err := scanIntegration(s.db.QueryRow(ctx, `
		INSERT INTO integrations (workspace_id, name, spec, enabled, token_hash) VALUES ($1, $2, $3, $4, $5)
		RETURNING `+integrationCols, in.WorkspaceID, in.Name, in.Spec, in.Enabled, hash))
	if err != nil {
		return out, "", err
	}
	return out, token, nil
}

// UpdateIntegration changes an integration's name, converter and switch.
func (s *Store) UpdateIntegration(ctx context.Context, in Integration) (Integration, error) {
	return scanIntegration(s.db.QueryRow(ctx, `
		UPDATE integrations SET name = $2, spec = $3, enabled = $4, updated_at = now(), due = now(), fails = 0 WHERE id::text = $1
		RETURNING `+integrationCols, in.ID, in.Name, in.Spec, in.Enabled))
}

// RotateIntegrationToken replaces an integration's URL token.
func (s *Store) RotateIntegrationToken(ctx context.Context, id string) (string, error) {
	token, hash := NewToken("smi_")
	tag, err := s.db.Exec(ctx, `UPDATE integrations SET token_hash = $2 WHERE id::text = $1`, id, hash)
	if err == nil && tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	return token, mapErr(err)
}

// GetIntegration returns one integration.
func (s *Store) GetIntegration(ctx context.Context, id string) (Integration, error) {
	return scanIntegration(s.db.QueryRow(ctx, `SELECT `+integrationCols+` FROM integrations WHERE id::text = $1`, id))
}

// IntegrationByToken resolves an integration URL token.
func (s *Store) IntegrationByToken(ctx context.Context, token string) (Integration, error) {
	return scanIntegration(s.db.QueryRow(ctx, `SELECT `+integrationCols+` FROM integrations WHERE token_hash = $1`, HashToken(token)))
}

// Integrations lists a workspace's integrations.
func (s *Store) Integrations(ctx context.Context, ws string) ([]Integration, error) {
	rows, err := s.db.Query(ctx, `SELECT `+integrationCols+` FROM integrations WHERE workspace_id = $1 ORDER BY name`, ws)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Integration, error) { return scanIntegration(r) })
}

// DeleteIntegration removes an integration.
func (s *Store) DeleteIntegration(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM integrations WHERE id::text = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// IntegrationSeen records a delivery and its error ("" when it worked).
func (s *Store) IntegrationSeen(ctx context.Context, id string, n int, errMsg string) error {
	_, err := s.db.Exec(ctx, `UPDATE integrations SET received = received + $2, last_seen_at = now(), last_error = $3 WHERE id = $1`,
		id, n, errMsg)
	return err
}

// DeviceByName finds a device by name in one workspace.
func (s *Store) DeviceByName(ctx context.Context, ws, name string) (model.Resource, error) {
	return scanResource(s.db.QueryRow(ctx, `SELECT `+resourceCols+` FROM resources
		WHERE kind = 'device' AND owner_workspace = $1 AND name = $2`, ws, name))
}

// DeviceByLabel finds the device with a label value among workspaces.
// It reports ErrConflict when more than one device matches.
func (s *Store) DeviceByLabel(ctx context.Context, workspaces []string, key, value string) (model.Resource, error) {
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+` FROM resources
		WHERE kind = 'device' AND owner_workspace::text = ANY($1) AND labels @> $2 LIMIT 2`,
		workspaces, labelsJSON(map[string]string{key: value}))
	if err != nil {
		return model.Resource{}, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
	switch {
	case err != nil:
		return model.Resource{}, err
	case len(found) == 0:
		return model.Resource{}, ErrNotFound
	case len(found) > 1:
		return model.Resource{}, ErrConflict
	}
	return found[0], nil
}

// ---- Reports ----

// Report emails a data summary on a schedule.
type Report struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	NextRunAt   time.Time       `json:"nextRunAt"`
	LastRunAt   *time.Time      `json:"lastRunAt"`
	LastError   string          `json:"lastError"`
	CreatedAt   time.Time       `json:"createdAt"`
}

const reportCols = `id::text, workspace_id::text, name, spec, enabled, next_run_at, last_run_at, last_error, created_at`

func scanReport(r pgx.Row) (Report, error) {
	var x Report
	err := r.Scan(&x.ID, &x.WorkspaceID, &x.Name, &x.Spec, &x.Enabled, &x.NextRunAt, &x.LastRunAt, &x.LastError, &x.CreatedAt)
	return x, mapErr(err)
}

// CreateReport inserts a report.
func (s *Store) CreateReport(ctx context.Context, x Report) (Report, error) {
	return scanReport(s.db.QueryRow(ctx, `
		INSERT INTO reports (workspace_id, name, spec, enabled, next_run_at) VALUES ($1, $2, $3, $4, $5)
		RETURNING `+reportCols, x.WorkspaceID, x.Name, x.Spec, x.Enabled, x.NextRunAt))
}

// UpdateReport changes a report and its next run.
func (s *Store) UpdateReport(ctx context.Context, x Report) (Report, error) {
	return scanReport(s.db.QueryRow(ctx, `
		UPDATE reports SET name = $2, spec = $3, enabled = $4, next_run_at = $5, updated_at = now() WHERE id::text = $1
		RETURNING `+reportCols, x.ID, x.Name, x.Spec, x.Enabled, x.NextRunAt))
}

// GetReport returns one report.
func (s *Store) GetReport(ctx context.Context, id string) (Report, error) {
	return scanReport(s.db.QueryRow(ctx, `SELECT `+reportCols+` FROM reports WHERE id::text = $1`, id))
}

// Reports lists a workspace's reports.
func (s *Store) Reports(ctx context.Context, ws string) ([]Report, error) {
	rows, err := s.db.Query(ctx, `SELECT `+reportCols+` FROM reports WHERE workspace_id = $1 ORDER BY name`, ws)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Report, error) { return scanReport(r) })
}

// DueReports returns enabled reports whose next run has come. Of parts, it
// looks at the reports of one, so that servers can share them.
func (s *Store) DueReports(ctx context.Context, now time.Time, part, parts, limit int) ([]Report, error) {
	rows, err := s.db.Query(ctx, `SELECT `+reportCols+` FROM reports WHERE enabled AND next_run_at <= $1
		AND get_byte(uuid_send(id), 15) % $3 = $4 ORDER BY next_run_at LIMIT $2`, now, limit, parts, part)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Report, error) { return scanReport(r) })
}

// ReportRan records a run and schedules the next one.
func (s *Store) ReportRan(ctx context.Context, id string, at, next time.Time, errMsg string) error {
	_, err := s.db.Exec(ctx, `UPDATE reports SET last_run_at = $2, next_run_at = $3, last_error = $4 WHERE id = $1`, id, at, next, errMsg)
	return err
}

// DeleteReport removes a report.
func (s *Store) DeleteReport(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM reports WHERE id::text = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// StreamStat summarizes one stream of one resource over a period.
type StreamStat struct {
	ResourceID string
	Stream     string
	Count      int64
	Min, Avg   *float64
	Max, Last  *float64
	LastText   *string
}

// StreamStats summarizes streams of resources in [from, to), without bad
// samples.
func (s *Store) StreamStats(ctx context.Context, ids, streams []string, from, to time.Time) ([]StreamStat, error) {
	rows, err := s.db.Query(ctx, `
		SELECT resource_id::text, stream, count(*), min(num), avg(num), max(num),
			(array_agg(num ORDER BY ts DESC))[1], (array_agg(txt ORDER BY ts DESC))[1]
		FROM stream_points
		WHERE resource_id = ANY($1::uuid[]) AND ($2::text[] IS NULL OR stream = ANY($2)) AND ts >= $3 AND ts < $4 AND `+notBad+`
		GROUP BY resource_id, stream ORDER BY resource_id, stream`, uids(ids), streams, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (StreamStat, error) {
		var x StreamStat
		return x, r.Scan(&x.ResourceID, &x.Stream, &x.Count, &x.Min, &x.Avg, &x.Max, &x.Last, &x.LastText)
	})
}

// Fetching is an integration that is due to fetch its data.
type Fetching struct {
	Integration
	Fails int
	Seen  map[string]time.Time // newest message of each device key
}

// DueFetches returns the integrations that are to fetch their data now.
func (s *Store) DueFetches(ctx context.Context, now time.Time, most int) ([]Fetching, error) {
	rows, err := s.db.Query(ctx, `SELECT `+integrationCols+`, fails, seen FROM integrations
		WHERE enabled AND spec ? 'fetch' AND due <= $1 ORDER BY due, id LIMIT $2`, now, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Fetching, error) {
		var x Fetching
		i := &x.Integration
		err := r.Scan(&i.ID, &i.WorkspaceID, &i.Name, &i.Spec, &i.Enabled, &i.Received, &i.LastSeenAt, &i.LastError, &i.CreatedAt, &x.Fails, &x.Seen)
		return x, err
	})
}

// Fetched keeps how a fetch went, and when the next one is due.
func (s *Store) Fetched(ctx context.Context, x Fetching, due time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE integrations SET fails = $2, seen = $3, due = $4 WHERE id::text = $1`, x.ID, x.Fails, x.Seen, due)
	return err
}
