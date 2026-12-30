package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
)

const resourceCols = `id::text, kind, owner_workspace::text, name, labels, device_type_id::text, created_at`

func scanResource(r pgx.Row) (model.Resource, error) {
	var res model.Resource
	var labels []byte
	err := r.Scan(&res.ID, &res.Kind, &res.OwnerWorkspace, &res.Name, &labels, &res.DeviceTypeID, &res.CreatedAt)
	if err != nil {
		return res, mapErr(err)
	}
	res.Labels = map[string]string{}
	if err := json.Unmarshal(labels, &res.Labels); err != nil {
		return res, err
	}
	return res, nil
}

func labelsJSON(l map[string]string) []byte {
	if l == nil {
		l = map[string]string{}
	}
	b, _ := json.Marshal(l)
	return b
}

// CreateAsset inserts a resource of kind asset (a site, room or virtual
// target for aggregated streams). Assets have no access token.
func (s *Store) CreateAsset(ctx context.Context, a model.Resource) (model.Resource, error) {
	return scanResource(s.db.QueryRow(ctx, `
		INSERT INTO resources (kind, owner_workspace, name, labels) VALUES ('asset', $1, $2, $3)
		RETURNING `+resourceCols, a.OwnerWorkspace, a.Name, labelsJSON(a.Labels)))
}

// CreateDevice inserts a device and its access token, returning the token once.
func (s *Store) CreateDevice(ctx context.Context, d model.Resource) (model.Resource, string, error) {
	token, hash := NewToken("smd_")
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		d, err = scanResource(tx.QueryRow(ctx, `
			INSERT INTO resources (kind, owner_workspace, name, labels, device_type_id) VALUES ('device', $1, $2, $3, $4)
			RETURNING `+resourceCols, d.OwnerWorkspace, d.Name, labelsJSON(d.Labels), d.DeviceTypeID))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO device_credentials (resource_id, token_hash) VALUES ($1, $2)`, d.ID, hash)
		return err
	})
	if err != nil {
		return d, "", mapErr(err)
	}
	return d, token, nil
}

// GetResource returns one resource by ID.
func (s *Store) GetResource(ctx context.Context, id string) (model.Resource, error) {
	return scanResource(s.db.QueryRow(ctx, `SELECT `+resourceCols+` FROM resources WHERE id = $1::uuid`, uid(id)))
}

// Resources returns those of the resources that exist, by ID.
func (s *Store) Resources(ctx context.Context, ids []string) (map[string]model.Resource, error) {
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+` FROM resources WHERE id = ANY($1::uuid[])`, uids(ids))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
	out := make(map[string]model.Resource, len(list))
	for _, r := range list {
		out[r.ID] = r
	}
	return out, err
}

// UpdateResource changes a resource's name and labels.
func (s *Store) UpdateResource(ctx context.Context, r model.Resource) (model.Resource, error) {
	return scanResource(s.db.QueryRow(ctx, `
		UPDATE resources SET name = $2, labels = $3, device_type_id = $4, updated_at = now() WHERE id = $1::uuid
		RETURNING `+resourceCols, uid(r.ID), r.Name, labelsJSON(r.Labels), r.DeviceTypeID))
}

// DeleteResource removes a resource and its stored data.
func (s *Store) DeleteResource(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM resources WHERE id = $1::uuid`, uid(id))
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `DELETE FROM stream_points WHERE resource_id = $1::uuid`, uid(id))
		return err
	})
}

// DeviceFilter narrows a device listing.
type DeviceFilter struct {
	Kind       model.Kind        // empty means devices
	Workspaces []string          // owner workspaces to include; nil means all
	Labels     map[string]string // every label must match
	IDs        []string          // extra device IDs to include (shared with the caller)
	Only       []string          // if set, no others than these
	Max        int               // most devices to return, by name; 0 means all
}

// ListDevices returns devices owned by the given workspaces or with the given
// IDs, filtered by labels, ordered by name.
func (s *Store) ListDevices(ctx context.Context, f DeviceFilter) ([]model.Resource, error) {
	var max *int // no limit
	if f.Max > 0 {
		max = &f.Max
	}
	if f.Kind == "" {
		f.Kind = model.KindDevice
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+resourceCols+` FROM resources
		WHERE kind = $5
		  AND ($1::uuid[] IS NULL OR owner_workspace = ANY($1::uuid[]) OR id = ANY($2::uuid[]))
		  AND labels @> $3 AND ($6::uuid[] IS NULL OR id = ANY($6::uuid[]))
		ORDER BY name, id LIMIT $4`, uids(f.Workspaces), uids(f.IDs), labelsJSON(f.Labels), max, string(f.Kind), uids(f.Only))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
}

// Activity is when a device last sent data, and its open alarms.
type Activity struct {
	LastSeen   *time.Time `json:"lastSeen,omitempty"`
	OpenAlarms int        `json:"openAlarms,omitempty"`
}

// ActivityOf returns the activity of many devices by ID.
func (s *Store) ActivityOf(ctx context.Context, ids []string) (map[string]Activity, error) {
	rows, err := s.db.Query(ctx, `
		SELECT d.id::text, l.ts, coalesce(a.n, 0) FROM unnest($1::uuid[]) AS d(id)
		LEFT JOIN (SELECT resource_id, max(ts) AS ts FROM stream_latest WHERE resource_id = ANY($1::uuid[]) GROUP BY 1) l ON l.resource_id = d.id
		LEFT JOIN (SELECT resource_id, count(*) AS n FROM alarms x WHERE cleared_at IS NULL AND resource_id = ANY($1::uuid[])
			AND NOT EXISTS (SELECT 1 FROM alarm_shelves s WHERE s.rule_id = x.rule_id AND s.resource_id = x.resource_id AND s.until > now()) GROUP BY 1) a ON a.resource_id = d.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Activity{}
	for rows.Next() {
		var id string
		var a Activity
		if err := rows.Scan(&id, &a.LastSeen, &a.OpenAlarms); err != nil {
			return nil, err
		}
		out[id] = a
	}
	return out, rows.Err()
}

// DeviceByToken resolves a device access token.
func (s *Store) DeviceByToken(ctx context.Context, token string) (model.Resource, error) {
	return scanResource(s.db.QueryRow(ctx, `
		SELECT r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at
		FROM device_credentials c JOIN resources r ON r.id = c.resource_id
		WHERE c.token_hash = $1`, HashToken(token)))
}

// DevicesByTokenHash returns the devices whose tokens have these hashes, by
// hash. Tokens that don't hold any more are left out.
func (s *Store) DevicesByTokenHash(ctx context.Context, hashes [][]byte) (map[string]model.Resource, error) {
	rows, err := s.db.Query(ctx, `
		SELECT r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at, c.token_hash
		FROM device_credentials c JOIN resources r ON r.id = c.resource_id
		WHERE c.token_hash = ANY($1)`, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]model.Resource, len(hashes))
	for rows.Next() {
		var hash []byte
		d, err := scanResource(andThen{rows, &hash})
		if err != nil {
			return nil, err
		}
		out[string(hash)] = d
	}
	return out, rows.Err()
}

// andThen scans a row that has one more column at the end.
type andThen struct {
	pgx.Row
	last any
}

func (r andThen) Scan(dest ...any) error { return r.Row.Scan(append(dest, r.last)...) }

// RotateDeviceToken replaces a device's token and returns the new one.
func (s *Store) RotateDeviceToken(ctx context.Context, id string) (string, error) {
	token, hash := NewToken("smd_")
	tag, err := s.db.Exec(ctx, `UPDATE device_credentials SET token_hash = $2, created_at = now() WHERE resource_id = $1::uuid`, uid(id), hash)
	if err != nil {
		return "", mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	return token, nil
}

// SmartGroup is a saved selector; its members are computed on read.
type SmartGroup struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Selector    access.Selector `json:"selector"`
}

// CreateSmartGroup inserts a smart group.
func (s *Store) CreateSmartGroup(ctx context.Context, g SmartGroup) (SmartGroup, error) {
	sel, _ := json.Marshal(g.Selector)
	err := s.db.QueryRow(ctx, `INSERT INTO smart_groups (workspace_id, name, selector) VALUES ($1, $2, $3) RETURNING id::text`,
		g.WorkspaceID, g.Name, sel).Scan(&g.ID)
	return g, mapErr(err)
}

// SmartGroups lists a workspace's smart groups.
func (s *Store) SmartGroups(ctx context.Context, workspaceID string) ([]SmartGroup, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, workspace_id::text, name, selector FROM smart_groups WHERE workspace_id::text = $1 ORDER BY name`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SmartGroup, error) { return scanGroup(r) })
}

// GetSmartGroup returns one smart group.
func (s *Store) GetSmartGroup(ctx context.Context, id string) (SmartGroup, error) {
	g, err := scanGroup(s.db.QueryRow(ctx, `SELECT id::text, workspace_id::text, name, selector FROM smart_groups WHERE id::text = $1`, id))
	return g, mapErr(err)
}

func scanGroup(r pgx.Row) (SmartGroup, error) {
	var g SmartGroup
	var sel []byte
	if err := r.Scan(&g.ID, &g.WorkspaceID, &g.Name, &sel); err != nil {
		return g, err
	}
	return g, json.Unmarshal(sel, &g.Selector)
}

// Point is one stream sample.
type Point struct {
	TS    time.Time `json:"ts"`
	Value any       `json:"value"`
	Scope string    `json:"scope,omitempty"` // of an attribute
	// What the quality checks made of it, and which ones it failed; nil when
	// nothing checked it.
	Mark   *quality.Mark `json:"mark,omitempty"`
	Checks []string      `json:"checks,omitempty"`
}

// WritePoints stores samples for a device and updates latest values.
// Numbers and booleans go to the numeric column; everything else is text.
func (s *Store) WritePoints(ctx context.Context, resourceID string, ts time.Time, values map[string]any) error {
	return s.WriteSamples(ctx, resourceID, []ingest.Sample{{TS: ts, Values: values}})
}

// WriteSamples stores many samples of one resource in a single transaction.
func (s *Store) WriteSamples(ctx context.Context, resourceID string, samples []ingest.Sample) error {
	n := 0
	for _, sm := range samples {
		n += len(sm.Values)
	}
	err := s.store(ctx, &write{resource: resourceID, samples: samples, trail: trailOf(ctx), work: workOf(ctx), points: n, suspect: suspectOf(ctx)})
	if err == nil {
		s.touch(ChangeData, resourceID)
	}
	return err
}

func splitValue(v any) (*float64, *string) {
	switch x := v.(type) {
	case float64:
		return &x, nil
	case bool:
		f := 0.0
		if x {
			f = 1
		}
		return &f, nil
	case string:
		x = strings.ReplaceAll(x, "\x00", "") // Postgres has no such character
		return nil, &x
	default:
		b, _ := json.Marshal(x)
		str := string(b)
		return nil, &str
	}
}

func joinValue(num *float64, txt *string) any {
	if num != nil {
		return *num
	}
	if txt != nil {
		return *txt
	}
	return nil
}

// Latest returns the last value of every stream on a device.
func (s *Store) Latest(ctx context.Context, resourceID string) (map[string]Point, error) {
	all, err := s.LatestMany(ctx, []string{resourceID}, nil)
	if err != nil || all[resourceID] == nil {
		return map[string]Point{}, err
	}
	return all[resourceID], nil
}

// LatestMany returns the last values of many devices, by device and stream:
// of the given streams, or of all when there are none.
func (s *Store) LatestMany(ctx context.Context, resourceIDs, streams []string) (map[string]map[string]Point, error) {
	if len(streams) == 0 {
		streams = nil
	}
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, stream, ts, num, txt, mark, checks FROM stream_latest
		WHERE resource_id = ANY($1::uuid[]) AND ($2::text[] IS NULL OR stream = ANY($2))`, uids(resourceIDs), streams)
	if err != nil {
		return nil, err
	}
	return collectMarked(rows)
}

func collectMarked(rows pgx.Rows) (map[string]map[string]Point, error) {
	defer rows.Close()
	out := map[string]map[string]Point{}
	for rows.Next() {
		var id, stream string
		var p Point
		var num *float64
		var txt *string
		if err := rows.Scan(&id, &stream, &p.TS, &num, &txt, &p.Mark, &p.Checks); err != nil {
			return nil, err
		}
		p.Value = joinValue(num, txt)
		if out[id] == nil {
			out[id] = map[string]Point{}
		}
		out[id][stream] = p
	}
	return out, rows.Err()
}

// Points returns samples of one stream in [from, to), oldest first.
func (s *Store) Points(ctx context.Context, resourceID, stream string, from, to time.Time, limit int) ([]Point, error) {
	rows, err := s.db.Query(ctx, `
		SELECT ts, num, txt, mark, checks FROM stream_points
		WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts < $4
		ORDER BY ts LIMIT $5`, uid(resourceID), stream, from, to, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Point, error) {
		var p Point
		var num *float64
		var txt *string
		err := r.Scan(&p.TS, &num, &txt, &p.Mark, &p.Checks)
		p.Value = joinValue(num, txt)
		return p, err
	})
}

// ResourcesIn lists resources of the kinds owned by the workspaces.
func (s *Store) ResourcesIn(ctx context.Context, workspaces []string, kinds ...model.Kind) ([]model.Resource, error) {
	ks := make([]string, len(kinds))
	for i, k := range kinds {
		ks[i] = string(k)
	}
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+` FROM resources WHERE owner_workspace = ANY($1::uuid[]) AND kind = ANY($2) ORDER BY name`, uids(workspaces), ks)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
}

// BulkLabel adds and removes labels on many resources in one statement.
func (s *Store) BulkLabel(ctx context.Context, ids []string, add map[string]string, remove []string) (int64, error) {
	if remove == nil {
		remove = []string{}
	}
	tag, err := s.db.Exec(ctx, `UPDATE resources SET labels = (labels || $2::jsonb) - $3::text[], updated_at = now()
		WHERE id = ANY($1::uuid[])`, uids(ids), labelsJSON(add), remove)
	return tag.RowsAffected(), err
}

// BulkSetType assigns (or with nil clears) the device type of many devices.
func (s *Store) BulkSetType(ctx context.Context, ids []string, typeID *string) (int64, error) {
	tag, err := s.db.Exec(ctx, `UPDATE resources SET device_type_id = $2, updated_at = now() WHERE id = ANY($1::uuid[]) AND kind = 'device'`, uids(ids), typeID)
	return tag.RowsAffected(), mapErr(err)
}

// BulkDelete removes many resources and their data in one transaction.
func (s *Store) BulkDelete(ctx context.Context, ids []string) (int64, error) {
	var n int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM resources WHERE id = ANY($1::uuid[])`, uids(ids))
		if err != nil {
			return mapErr(err)
		}
		n = tag.RowsAffected()
		_, err = tx.Exec(ctx, `DELETE FROM stream_points WHERE resource_id = ANY($1::uuid[])`, uids(ids))
		return err
	})
	return n, err
}
