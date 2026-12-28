package store

import (
	"context"
	"encoding/json"
	"github.com/K0I05/signalsmesh/internal/quality"
	"time"

	"github.com/jackc/pgx/v5"
)

// Flow is a stored flow; Spec is kept as raw JSON for the engine to decode.
type Flow struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	Watermark   *time.Time      `json:"watermark"`
	LastRunAt   *time.Time      `json:"lastRunAt"`
	LastError   string          `json:"lastError"`
	CreatedAt   time.Time       `json:"createdAt"`
}

const flowCols = `id::text, workspace_id::text, name, spec, enabled, watermark, last_run_at, last_error, created_at`

func scanFlow(r pgx.Row) (Flow, error) {
	var f Flow
	err := r.Scan(&f.ID, &f.WorkspaceID, &f.Name, &f.Spec, &f.Enabled, &f.Watermark, &f.LastRunAt, &f.LastError, &f.CreatedAt)
	return f, mapErr(err)
}

func collectFlows(rows pgx.Rows, err error) ([]Flow, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Flow, error) { return scanFlow(r) })
}

// CreateFlow inserts a flow starting at watermark.
func (s *Store) CreateFlow(ctx context.Context, f Flow) (Flow, error) {
	return scanFlow(s.db.QueryRow(ctx, `
		INSERT INTO flows (workspace_id, name, spec, enabled, watermark) VALUES ($1, $2, $3, $4, $5)
		RETURNING `+flowCols, f.WorkspaceID, f.Name, f.Spec, f.Enabled, f.Watermark))
}

// UpdateFlow replaces a flow's name, spec and enabled flag.
func (s *Store) UpdateFlow(ctx context.Context, f Flow) (Flow, error) {
	return scanFlow(s.db.QueryRow(ctx, `
		UPDATE flows SET name = $2, spec = $3, enabled = $4, last_error = '', updated_at = now() WHERE id::text = $1
		RETURNING `+flowCols, f.ID, f.Name, f.Spec, f.Enabled))
}

// GetFlow returns one flow.
func (s *Store) GetFlow(ctx context.Context, id string) (Flow, error) {
	return scanFlow(s.db.QueryRow(ctx, `SELECT `+flowCols+` FROM flows WHERE id::text = $1`, id))
}

// DeleteFlow removes a flow (its output data stays).
func (s *Store) DeleteFlow(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM flows WHERE id::text = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Flows lists a workspace's flows.
func (s *Store) Flows(ctx context.Context, workspaceID string) ([]Flow, error) {
	return collectFlows(s.db.Query(ctx, `SELECT `+flowCols+` FROM flows WHERE workspace_id::text = $1 ORDER BY name`, workspaceID))
}

// EnabledFlows lists every enabled flow on the install.
func (s *Store) EnabledFlows(ctx context.Context) ([]Flow, error) {
	return collectFlows(s.db.Query(ctx, `SELECT `+flowCols+` FROM flows WHERE enabled ORDER BY created_at`))
}

// SetFlowWatermark moves a flow's watermark, for backfills.
func (s *Store) SetFlowWatermark(ctx context.Context, id string, watermark time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE flows SET watermark = $2 WHERE id::text = $1`, id, watermark)
	return err
}

// RawPoint is a stored sample with both value columns.
type RawPoint struct {
	TS   time.Time
	Num  *float64
	Txt  *string
	Mark *quality.Mark // what the quality checks made of it; nil: not checked
}

// Bad reports whether nothing should be worked out from the sample.
func (p RawPoint) Bad() bool { return p.Mark != nil && *p.Mark == quality.Bad }

// Suspect reports whether something may be wrong with the sample.
func (p RawPoint) Suspect() bool { return p.Mark != nil && *p.Mark == quality.Suspect }

// MaxRawPoints is the most samples RawPoints returns.
const MaxRawPoints = 1_000_000

// RawPoints returns samples of a stream in [from, to) plus the last sample
// before from (nil if none). It leaves out bad ones.
func (s *Store) RawPoints(ctx context.Context, resourceID, stream string, from, to time.Time) ([]RawPoint, *RawPoint, error) {
	var prev *RawPoint
	var p RawPoint
	err := s.db.QueryRow(ctx, `SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts < $3 AND `+notBad+`
		ORDER BY ts DESC LIMIT 1`, uid(resourceID), stream, from).Scan(&p.TS, &p.Num, &p.Txt, &p.Mark)
	if err == nil {
		prev = &p
	} else if err != pgx.ErrNoRows {
		return nil, nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = $1::uuid AND stream = $2
		AND ts >= $3 AND ts < $4 AND `+notBad+` ORDER BY ts LIMIT $5`, uid(resourceID), stream, from, to, MaxRawPoints)
	if err != nil {
		return nil, nil, err
	}
	pts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (RawPoint, error) {
		var x RawPoint
		err := r.Scan(&x.TS, &x.Num, &x.Txt, &x.Mark)
		return x, err
	})
	return pts, prev, err
}

// RawSeries is RawPoints for many resources: each one's samples in [from, to)
// and the last one before from, by resource ID.
func (s *Store) RawSeries(ctx context.Context, resourceIDs []string, stream string, from, to time.Time) (map[string][]RawPoint, map[string]*RawPoint, error) {
	pts, prev := map[string][]RawPoint{}, map[string]*RawPoint{}
	read := func(sql string, each func(id string, p RawPoint), args ...any) error {
		rows, err := s.db.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var p RawPoint
			if err := rows.Scan(&id, &p.TS, &p.Num, &p.Txt, &p.Mark); err != nil {
				return err
			}
			each(id, p)
		}
		return rows.Err()
	}
	ids := uids(resourceIDs)
	err := read(`SELECT d.id::text, p.ts, p.num, p.txt, p.mark FROM unnest($1::uuid[]) AS d(id)
		CROSS JOIN LATERAL (SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = d.id AND stream = $2 AND ts < $3 AND `+notBad+`
			ORDER BY ts DESC LIMIT 1) p`, func(id string, p RawPoint) { prev[id] = &p }, ids, stream, from)
	if err != nil {
		return nil, nil, err
	}
	err = read(`SELECT d.id::text, p.ts, p.num, p.txt, p.mark FROM unnest($1::uuid[]) AS d(id)
		CROSS JOIN LATERAL (SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = d.id AND stream = $2 AND ts >= $3 AND ts < $4 AND `+notBad+`
			ORDER BY ts LIMIT $5) p ORDER BY d.id, p.ts`, func(id string, p RawPoint) { pts[id] = append(pts[id], p) }, ids, stream, from, to, MaxRawPoints)
	return pts, prev, err
}

// LastSample returns when any of the resources last had a sample of a
// stream, up to the time before, and which of them have any. The zero time
// means none has.
func (s *Store) LastSample(ctx context.Context, resourceIDs []string, stream string, before time.Time) (time.Time, []string, error) {
	rows, err := s.db.Query(ctx, `SELECT l.resource_id::text, p.ts FROM stream_latest l
		CROSS JOIN LATERAL (SELECT ts FROM stream_points p WHERE p.resource_id = l.resource_id AND p.stream = l.stream AND p.ts <= $3
			ORDER BY ts DESC LIMIT 1) p
		WHERE l.resource_id = ANY($1::uuid[]) AND l.stream = $2`, resourceIDs, stream, before)
	if err != nil {
		return time.Time{}, nil, err
	}
	defer rows.Close()
	var last time.Time
	var ids []string
	for rows.Next() {
		var id string
		var ts time.Time
		if err := rows.Scan(&id, &ts); err != nil {
			return time.Time{}, nil, err
		}
		ids = append(ids, id)
		if ts.After(last) {
			last = ts
		}
	}
	return last, ids, rows.Err()
}

// CountSamples counts the samples of streams in [from, to), stopping at max.
func (s *Store) CountSamples(ctx context.Context, resourceIDs, streams []string, from, to time.Time, max int) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM stream_points
		WHERE resource_id = ANY($1::uuid[]) AND stream = ANY($2) AND ts >= $3 AND ts < $4 LIMIT $5) x`,
		resourceIDs, streams, from, to, max).Scan(&n)
	return n, err
}

// NumbersAt returns the numeric values of a stream at exactly the given
// times, keyed by UnixNano. Flows use it to fetch anomaly baselines without
// reading every point in between.
func (s *Store) NumbersAt(ctx context.Context, resourceID, stream string, times []time.Time) (map[int64]float64, error) {
	out := map[int64]float64{}
	if len(times) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT ts, num FROM stream_points WHERE resource_id = $1::uuid AND stream = $2
		AND ts = ANY($3) AND num IS NOT NULL AND `+notBad+``, uid(resourceID), stream, times)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ts time.Time
		var v float64
		if err := rows.Scan(&ts, &v); err != nil {
			return nil, err
		}
		out[ts.UnixNano()] = v
	}
	return out, rows.Err()
}
