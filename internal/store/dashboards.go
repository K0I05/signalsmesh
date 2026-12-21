package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

const dashCols = resourceCols + `, spec, updated_at`

func scanDashboard(r pgx.Row) (model.Dashboard, error) {
	var d model.Dashboard
	var labels, spec []byte
	err := r.Scan(&d.ID, &d.Kind, &d.OwnerWorkspace, &d.Name, &labels, &d.DeviceTypeID, &d.CreatedAt, &spec, &d.UpdatedAt)
	if err != nil {
		return d, mapErr(err)
	}
	_ = json.Unmarshal(labels, &d.Labels)
	if err := json.Unmarshal(spec, &d.Spec); err != nil {
		return d, err
	}
	if d.Spec.Widgets == nil {
		d.Spec.Widgets = []model.Widget{}
	}
	return d, nil
}

// CreateDashboard inserts a dashboard.
func (s *Store) CreateDashboard(ctx context.Context, d model.Dashboard) (model.Dashboard, error) {
	spec, _ := json.Marshal(d.Spec)
	return scanDashboard(s.db.QueryRow(ctx, `
		INSERT INTO resources (kind, owner_workspace, name, labels, spec) VALUES ('dashboard', $1, $2, $3, $4)
		RETURNING `+dashCols, d.OwnerWorkspace, d.Name, labelsJSON(d.Labels), spec))
}

// UpdateDashboard replaces a dashboard's name, labels and layout. When
// ifUpdated is set, the update only applies if nobody saved since then.
func (s *Store) UpdateDashboard(ctx context.Context, d model.Dashboard, ifUpdated *time.Time) (model.Dashboard, error) {
	spec, _ := json.Marshal(d.Spec)
	out, err := scanDashboard(s.db.QueryRow(ctx, `
		UPDATE resources SET name = $2, labels = $3, spec = $4, updated_at = now()
		WHERE id::text = $1 AND kind = 'dashboard' AND ($5::timestamptz IS NULL OR date_trunc('milliseconds', updated_at) = date_trunc('milliseconds', $5::timestamptz))
		RETURNING `+dashCols, d.ID, d.Name, labelsJSON(d.Labels), spec, ifUpdated))
	if errors.Is(err, ErrNotFound) && ifUpdated != nil {
		if _, gerr := s.GetDashboard(ctx, d.ID); gerr == nil {
			return out, ErrStale
		}
	}
	return out, err
}

// GetDashboard returns one dashboard.
func (s *Store) GetDashboard(ctx context.Context, id string) (model.Dashboard, error) {
	return scanDashboard(s.db.QueryRow(ctx, `SELECT `+dashCols+` FROM resources WHERE id::text = $1 AND kind = 'dashboard'`, id))
}

// ListDashboards lists dashboards owned by the workspaces or with the IDs.
func (s *Store) ListDashboards(ctx context.Context, workspaces, ids []string) ([]model.Dashboard, error) {
	rows, err := s.db.Query(ctx, `SELECT `+dashCols+` FROM resources
		WHERE kind = 'dashboard' AND (owner_workspace::text = ANY($1) OR id::text = ANY($2))
		ORDER BY name, id LIMIT 5000`, workspaces, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Dashboard, error) { return scanDashboard(r) })
}

// Bucket is one downsampled interval of a numeric stream.
type Bucket struct {
	TS    time.Time `json:"ts"`
	Value float64   `json:"value"`
	Min   float64   `json:"min"`
	Max   float64   `json:"max"`
	Count int64     `json:"count"`
}

// BucketFns are the functions Buckets accepts for Value.
var BucketFns = map[string]string{
	"avg": "avg(num)", "min": "min(num)", "max": "max(num)", "sum": "sum(num)",
	"count": "count(num)::double precision", "last": "(array_agg(num ORDER BY ts DESC))[1]",
}

// Buckets downsamples numeric samples in [from, to) into fixed intervals.
func (s *Store) Buckets(ctx context.Context, resourceID, stream string, from, to time.Time, every time.Duration, fn string) ([]Bucket, error) {
	expr, ok := BucketFns[fn]
	if !ok {
		expr = BucketFns["avg"]
	}
	rows, err := s.db.Query(ctx, `
		SELECT date_bin($5::interval, ts, 'epoch'::timestamptz) AS b, `+expr+`, min(num), max(num), count(num)
		FROM stream_points
		WHERE resource_id::text = $1 AND stream = $2 AND ts >= $3 AND ts < $4 AND num IS NOT NULL
		GROUP BY b ORDER BY b`, resourceID, stream, from, to, every)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Bucket, error) {
		var b Bucket
		err := r.Scan(&b.TS, &b.Value, &b.Min, &b.Max, &b.Count)
		return b, err
	})
}
