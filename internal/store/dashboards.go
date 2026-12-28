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
	// How many samples the quality checks marked. Bad ones count nowhere else.
	Suspect int64 `json:"suspect,omitempty"`
	Bad     int64 `json:"bad,omitempty"`
}

// BucketFns are the functions Buckets accepts for Value.
var BucketFns = map[string]string{
	"avg": "avg(num)", "min": "min(num)", "max": "max(num)", "sum": "sum(num)",
	"count": "count(num)::double precision", "last": "(array_agg(num ORDER BY ts DESC) FILTER (WHERE num IS NOT NULL))[1]",
}

// Buckets downsamples numeric samples in [from, to) into fixed intervals
// that start at UTC midnight.
func (s *Store) Buckets(ctx context.Context, resourceID, stream string, from, to time.Time, every time.Duration, fn string) ([]Bucket, error) {
	return s.BucketsIn(ctx, resourceID, stream, from, to, every, fn, time.UTC)
}

// BucketsIn is Buckets with intervals that start at midnight in loc, so a
// daily bucket is a local day (23 or 25 hours when the clocks change) and
// a 7-day one starts on Monday.
func (s *Store) BucketsIn(ctx context.Context, resourceID, stream string, from, to time.Time, every time.Duration, fn string, loc *time.Location) ([]Bucket, error) {
	list, _, err := s.MarkedBuckets(ctx, resourceID, stream, from, to, every, fn, loc)
	return list, err
}

// LostBucket is an interval in which every sample was bad.
type LostBucket struct {
	TS  time.Time `json:"ts"`
	Bad int64     `json:"bad"`
}

// MarkedBuckets is BucketsIn, and also returns the intervals that have bad
// samples only.
func (s *Store) MarkedBuckets(ctx context.Context, resourceID, stream string, from, to time.Time, every time.Duration, fn string, loc *time.Location) ([]Bucket, []LostBucket, error) {
	expr, ok := BucketFns[fn]
	if !ok {
		expr = BucketFns["avg"]
	}
	// Up to an hour, bins are plain intervals counted from a local midnight.
	// Longer ones are binned on the local wall clock, which follows clock
	// changes; hours would be merged there when clocks go back.
	f := from.In(loc)
	origin := any(time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc))
	bin := `date_bin($5::interval, ts, $6::timestamptz)`
	if every > time.Hour {
		origin = loc.String()
		bin = `date_bin($5::interval, ts AT TIME ZONE $6::text, '2001-01-01'::timestamp) AT TIME ZONE $6::text`
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+bin+` AS b, COALESCE(`+expr+`, 0), COALESCE(min(num), 0), COALESCE(max(num), 0), count(num),
			count(*) FILTER (WHERE mark = 1), count(*) FILTER (WHERE mark = 2)
		FROM (SELECT ts, CASE WHEN `+notBad+` THEN num END AS num, mark FROM stream_points
			WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts < $4 AND num IS NOT NULL) x
		GROUP BY b ORDER BY b`, uid(resourceID), stream, from, to, every, origin)
	if err != nil {
		return nil, nil, err
	}
	var list []Bucket
	var lost []LostBucket
	var b Bucket
	_, err = pgx.ForEachRow(rows, []any{&b.TS, &b.Value, &b.Min, &b.Max, &b.Count, &b.Suspect, &b.Bad}, func() error {
		if b.Count == 0 {
			lost = append(lost, LostBucket{b.TS, b.Bad})
		} else {
			list = append(list, b)
		}
		return nil
	})
	return list, lost, err
}
