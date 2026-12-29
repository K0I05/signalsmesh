package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Quota limits a top-level workspace and everything under it. Nil means no limit.
type Quota struct {
	WorkspaceID     string `json:"workspaceId"`
	MaxDevices      *int   `json:"maxDevices"`
	MaxDashboards   *int   `json:"maxDashboards"`
	MaxFlows        *int   `json:"maxFlows"`
	MaxPointsPerDay *int64 `json:"maxPointsPerDay"`
	MaxImageMB      *int64 `json:"maxImageMB"` // camera pictures, in MB
}

// UsageDay is one day of metered use for a top-level workspace.
type UsageDay struct {
	Day           string `json:"day"`
	PointsIn      int64  `json:"pointsIn"`
	Notifications int64  `json:"notifications"`
}

// QuotaError means a quota would be exceeded.
type QuotaError struct{ Msg string }

func (e *QuotaError) Error() string { return e.Msg }

// TopWorkspace returns the top-level ancestor of a workspace (itself if it has no parent).
func (s *Store) TopWorkspace(ctx context.Context, id string) (string, error) {
	var top string
	err := s.db.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id FROM workspaces WHERE id = $1
			UNION ALL
			SELECT w.id, w.parent_id FROM workspaces w JOIN up ON w.id = up.parent_id
		) SELECT id FROM up WHERE parent_id IS NULL`, id).Scan(&top)
	return top, mapErr(err)
}

// GetQuota returns the quota of a top-level workspace; no row means no limits.
func (s *Store) GetQuota(ctx context.Context, topID string) (Quota, error) {
	q := Quota{WorkspaceID: topID}
	err := s.db.QueryRow(ctx, `SELECT max_devices, max_dashboards, max_flows, max_points_per_day, max_image_mb
		FROM workspace_quotas WHERE workspace_id = $1`, topID).
		Scan(&q.MaxDevices, &q.MaxDashboards, &q.MaxFlows, &q.MaxPointsPerDay, &q.MaxImageMB)
	if err == pgx.ErrNoRows {
		return q, nil
	}
	return q, mapErr(err)
}

// SetQuota replaces the quota of a top-level workspace.
func (s *Store) SetQuota(ctx context.Context, q Quota) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO workspace_quotas (workspace_id, max_devices, max_dashboards, max_flows, max_points_per_day, max_image_mb)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id) DO UPDATE SET max_devices = EXCLUDED.max_devices,
			max_dashboards = EXCLUDED.max_dashboards, max_flows = EXCLUDED.max_flows,
			max_points_per_day = EXCLUDED.max_points_per_day, max_image_mb = EXCLUDED.max_image_mb, updated_at = now()`,
		q.WorkspaceID, q.MaxDevices, q.MaxDashboards, q.MaxFlows, q.MaxPointsPerDay, q.MaxImageMB)
	s.quotaCache.forget()
	return mapErr(err)
}

// CountInTree counts resources of a kind owned anywhere under a top-level workspace.
func (s *Store) CountInTree(ctx context.Context, topID, kind string) (int, error) {
	var n int
	count := `SELECT count(*) FROM resources WHERE kind = $2 AND owner_workspace IN (SELECT id FROM tree)`
	if kind == "flow" { // these live in their own tables and share one quota
		count = `SELECT count(*) FROM (SELECT workspace_id FROM flows UNION ALL SELECT workspace_id FROM calculations
			UNION ALL SELECT workspace_id FROM automations WHERE system_id IS NULL) f WHERE $2 = 'flow' AND workspace_id IN (SELECT id FROM tree)`
	}
	err := s.db.QueryRow(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM workspaces WHERE id = $1
			UNION ALL
			SELECT w.id FROM workspaces w JOIN tree ON w.parent_id = tree.id
		) `+count, topID, kind).Scan(&n)
	return n, err
}

// Remaining returns how many more resources of kind fit under workspace
// ws's top-level quota, or -1 when there is no limit.
func (s *Store) Remaining(ctx context.Context, ws, kind string) (int, error) {
	top, err := s.TopWorkspace(ctx, ws)
	if err != nil {
		return 0, err
	}
	q, err := s.GetQuota(ctx, top)
	if err != nil {
		return 0, err
	}
	var limit *int
	switch kind {
	case "device":
		limit = q.MaxDevices
	case "dashboard":
		limit = q.MaxDashboards
	case "flow":
		limit = q.MaxFlows
	}
	if limit == nil {
		return -1, nil
	}
	have, err := s.CountInTree(ctx, top, kind)
	if err != nil {
		return 0, err
	}
	return max(*limit-have, 0), nil
}

// CheckCapacity returns a QuotaError if adding n resources of kind under
// workspace ws would pass its top-level quota.
func (s *Store) CheckCapacity(ctx context.Context, ws, kind string, n int) error {
	left, err := s.Remaining(ctx, ws, kind)
	if err != nil || left < 0 || n <= left {
		return err
	}
	return &QuotaError{Msg: fmt.Sprintf("quota reached: room for %d more %ss", left, kind)}
}

// Usage returns the newest days of metered use, newest first.
func (s *Store) Usage(ctx context.Context, topID string, days int) ([]UsageDay, error) {
	rows, err := s.db.Query(ctx, `SELECT day::text, points_in, notifications FROM workspace_usage
		WHERE workspace_id = $1 AND day > (now() AT TIME ZONE 'utc')::date - $2::int ORDER BY day DESC`, topID, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (UsageDay, error) {
		var u UsageDay
		return u, r.Scan(&u.Day, &u.PointsIn, &u.Notifications)
	})
}

// CountNotification meters one notification sent for a workspace's tree.
func (s *Store) CountNotification(ctx context.Context, ws string) error {
	top, err := s.TopWorkspace(ctx, ws)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO workspace_usage (workspace_id, day, notifications) VALUES ($1, (now() AT TIME ZONE 'utc')::date, 1)
		ON CONFLICT (workspace_id, day) DO UPDATE SET notifications = workspace_usage.notifications + 1`, top)
	return err
}

// quotaCache remembers each owner workspace's top-level workspace and
// points limit briefly, so ingest does not look them up on every message.
type quotaCache struct {
	mu sync.Mutex
	m  map[string]quotaEntry
}

type quotaEntry struct {
	top     string
	limit   *int64
	expires time.Time
}

const quotaCacheTTL = 30 * time.Second

func (c *quotaCache) forget() {
	c.mu.Lock()
	c.m = nil
	c.mu.Unlock()
}

func (s *Store) pointsLimit(ctx context.Context, ownerWS string) (string, *int64, error) {
	c := s.quotaCache
	c.mu.Lock()
	e, ok := c.m[ownerWS]
	c.mu.Unlock()
	if ok && time.Now().Before(e.expires) {
		return e.top, e.limit, nil
	}
	top, err := s.TopWorkspace(ctx, ownerWS)
	if err != nil {
		return "", nil, err
	}
	q, err := s.GetQuota(ctx, top)
	if err != nil {
		return "", nil, err
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]quotaEntry{}
	}
	c.m[ownerWS] = quotaEntry{top: top, limit: q.MaxPointsPerDay, expires: time.Now().Add(quotaCacheTTL)}
	c.mu.Unlock()
	return top, q.MaxPointsPerDay, nil
}

// typeCache remembers device types briefly, so ingest does not read one on
// every message. Another server's change to a type is seen within typeCacheTTL.
type typeCache struct {
	mu sync.Mutex
	m  map[string]typeEntry
}

type typeEntry struct {
	t       model.DeviceType
	expires time.Time
}

const typeCacheTTL = 5 * time.Second

func (c *typeCache) forget() {
	c.mu.Lock()
	c.m = nil
	c.mu.Unlock()
}

// typeForIngest is GetDeviceType through the cache.
func (s *Store) typeForIngest(ctx context.Context, id string) (model.DeviceType, error) {
	c := s.typeCache
	c.mu.Lock()
	e, ok := c.m[id]
	c.mu.Unlock()
	if ok && time.Now().Before(e.expires) {
		return e.t, nil
	}
	t, err := s.GetDeviceType(ctx, id)
	if err != nil {
		return t, err
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]typeEntry{}
	}
	c.m[id] = typeEntry{t: t, expires: time.Now().Add(typeCacheTTL)}
	c.mu.Unlock()
	return t, nil
}
