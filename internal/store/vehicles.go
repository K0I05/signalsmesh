package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

// ---- trackers ----

// Tracker is a GPS tracker that connects to the server itself.
type Tracker struct {
	IMEI       string          `json:"imei"`
	ResourceID string          `json:"-"`
	SeenAt     *time.Time      `json:"seenAt,omitempty"`
	Values     json.RawMessage `json:"values,omitempty"` // the last value of each ID it sends
	Problem    string          `json:"problem,omitempty"`
}

const trackerCols = `imei, resource_id::text, seen_at, vals, problem`

func scanTracker(r pgx.CollectableRow) (Tracker, error) {
	var x Tracker
	return x, r.Scan(&x.IMEI, &x.ResourceID, &x.SeenAt, &x.Values, &x.Problem)
}

// Trackers returns those of some devices, by device.
func (s *Store) Trackers(ctx context.Context, ids []string) (map[string]Tracker, error) {
	rows, err := s.db.Query(ctx, `SELECT `+trackerCols+` FROM trackers WHERE resource_id = ANY($1::uuid[])`, uids(ids))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanTracker)
	out := map[string]Tracker{}
	for _, x := range list {
		out[x.ResourceID] = x
	}
	return out, err
}

// SetTracker says which tracker a device is. ErrConflict means that another
// device has it.
func (s *Store) SetTracker(ctx context.Context, deviceID, imei string) error {
	return mapErr(s.InTx(ctx, func(tx *Store) error {
		var old string
		err := tx.db.QueryRow(ctx, `SELECT imei FROM trackers WHERE resource_id = $1::uuid`, uid(deviceID)).Scan(&old)
		if err == nil && old == imei {
			return nil
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM trackers WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
			return err
		}
		_, err = tx.db.Exec(ctx, `INSERT INTO trackers (imei, resource_id) VALUES ($1, $2::uuid)`, imei, uid(deviceID))
		return err
	}))
}

// DeleteTracker forgets the tracker of a device.
func (s *Store) DeleteTracker(ctx context.Context, deviceID string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM trackers WHERE resource_id = $1::uuid`, uid(deviceID))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// TrackerDevice returns the device of a tracker, with its setup as a vehicle
// if it has one.
func (s *Store) TrackerDevice(ctx context.Context, imei string) (model.Resource, json.RawMessage, error) {
	var id string
	var setup json.RawMessage
	err := s.db.QueryRow(ctx, `SELECT t.resource_id::text, a.value FROM trackers t LEFT JOIN device_attributes a
		ON a.resource_id = t.resource_id AND a.scope = 'server' AND a.key = '`+vehicle.SetupKey+`' WHERE t.imei = $1`, imei).Scan(&id, &setup)
	if err != nil {
		return model.Resource{}, nil, mapErr(err)
	}
	d, err := s.GetResource(ctx, id)
	return d, setup, err
}

// TrackerSeen keeps when a tracker sent something and what. It writes only
// now and then, or when a problem comes or goes.
func (s *Store) TrackerSeen(ctx context.Context, imei string, values map[string]uint64, problem string, now time.Time) error {
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `UPDATE trackers SET seen_at = $2, vals = coalesce(vals, '{}') || $3::jsonb, problem = $4
		WHERE imei = $1 AND (seen_at IS NULL OR seen_at < $2::timestamptz - interval '30 seconds' OR problem <> $4)`, imei, now, string(raw), problem)
	return err
}

// ---- vehicles ----

// Vehicle is a device that is one.
type Vehicle struct {
	Device model.Resource
	Setup  json.RawMessage
}

// Vehicles returns those of some workspaces, and those among ids.
func (s *Store) Vehicles(ctx context.Context, workspaces, ids []string) ([]Vehicle, error) {
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+`, value FROM (SELECT r.*, a.value FROM device_attributes a JOIN resources r ON r.id = a.resource_id
		WHERE a.scope = 'server' AND a.key = '`+vehicle.SetupKey+`' AND r.kind = 'device'
		AND (r.owner_workspace = ANY($1::uuid[]) OR r.id = ANY($2::uuid[]))) x ORDER BY name, id`, uids(workspaces), uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Vehicle, error) {
		var v Vehicle
		var err error
		v.Device, err = scanResource(withMore{r, []any{&v.Setup}})
		return v, err
	})
}

// VehiclePoints returns values of streams of a vehicle in [from, to), sorted
// by time, after the last one of each in the hour before. It leaves out bad
// ones.
func (s *Store) VehiclePoints(ctx context.Context, id string, streams []string, from, to time.Time) ([]vehicle.Point, error) {
	read := func(sql string, args ...any) ([]vehicle.Point, error) {
		rows, err := s.db.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (vehicle.Point, error) {
			var p vehicle.Point
			return p, r.Scan(&p.Time, &p.Stream, &p.Num, &p.Text)
		})
	}
	before, err := read(`SELECT p.ts, n.stream, p.num, p.txt FROM unnest($2::text[]) AS n(stream)
		CROSS JOIN LATERAL (SELECT ts, num, txt FROM stream_points WHERE resource_id = $1::uuid AND stream = n.stream AND ts < $3 AND ts >= $4 AND `+notBad+`
			ORDER BY ts DESC LIMIT 1) p ORDER BY p.ts`, uid(id), streams, from, from.Add(-vehicle.KnownFor))
	if err != nil {
		return nil, err
	}
	points, err := read(`SELECT ts, stream, num, txt FROM stream_points WHERE resource_id = $1::uuid AND stream = ANY($2) AND ts >= $3 AND ts < $4 AND `+notBad+`
		ORDER BY ts LIMIT $5`, uid(id), streams, from, to, MaxRawPoints)
	return append(before, points...), err
}

// queueVehicles marks the times in which vehicles sent positions, so that
// their passes over roads are worked out.
func queueVehicles(batch *pgx.Batch, writes []*write) {
	type span struct{ from, to time.Time }
	spans := map[string]span{}
	for _, w := range writes {
		for _, sm := range w.samples {
			if _, ok := sm.Values[vehicle.Latitude]; !ok {
				continue
			}
			x, ok := spans[w.resource]
			if !ok || sm.TS.Before(x.from) {
				x.from = sm.TS
			}
			if !ok || sm.TS.After(x.to) {
				x.to = sm.TS
			}
			spans[w.resource] = x
		}
	}
	if len(spans) == 0 {
		return
	}
	var ids []string
	for id := range spans {
		ids = append(ids, id)
	}
	slices.Sort(ids) // everyone locks them in this order
	from, to := make([]time.Time, len(ids)), make([]time.Time, len(ids))
	for i, id := range ids {
		from[i], to[i] = spans[id].from, spans[id].to
	}
	batch.Queue(`INSERT INTO vehicle_changes AS c (resource_id, from_ts, to_ts)
		SELECT x.id, x.f, x.t FROM unnest($1::uuid[], $2::timestamptz[], $3::timestamptz[]) AS x(id, f, t)
		WHERE EXISTS (SELECT 1 FROM device_attributes a WHERE a.resource_id = x.id AND a.scope = 'server' AND a.key = '`+vehicle.SetupKey+`')
		ORDER BY x.id
		ON CONFLICT (resource_id) DO UPDATE SET n = c.n + 1,
			from_ts = CASE WHEN c.from_ts > c.to_ts THEN EXCLUDED.from_ts ELSE least(c.from_ts, EXCLUDED.from_ts) END,
			to_ts = CASE WHEN c.from_ts > c.to_ts THEN EXCLUDED.to_ts ELSE greatest(c.to_ts, EXCLUDED.to_ts) END`, ids, from, to)
}

// VehicleChange is a time in which a vehicle has new positions.
type VehicleChange struct {
	ID, Workspace string
	From, To      time.Time
	n             int64
}

// VehicleChanges returns vehicles with new positions that were not looked at
// since before. Of parts, it returns those of one.
func (s *Store) VehicleChanges(ctx context.Context, before time.Time, part, parts, limit int) ([]VehicleChange, error) {
	rows, err := s.db.Query(ctx, `SELECT c.resource_id::text, r.owner_workspace::text, c.from_ts, c.to_ts, c.n
		FROM vehicle_changes c JOIN resources r ON r.id = c.resource_id
		WHERE c.from_ts <= c.to_ts AND (c.looked_at IS NULL OR c.looked_at <= $1) AND get_byte(uuid_send(c.resource_id), 15) % $3 = $2
		ORDER BY c.looked_at NULLS FIRST, c.resource_id LIMIT $4`, before, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VehicleChange, error) {
		var x VehicleChange
		return x, r.Scan(&x.ID, &x.Workspace, &x.From, &x.To, &x.n)
	})
}

// ---- roads ----

// RoadLabel is the label that makes an asset with a path a road.
var RoadLabel = map[string]string{"kind": "road-segment"}

// Road is an asset that is one.
type Road struct {
	Asset  model.Resource
	Path   json.RawMessage
	OneWay bool
}

// Roads returns the roads of some workspaces, or of all if it is nil.
func (s *Store) Roads(ctx context.Context, workspaces []string) ([]Road, error) {
	return s.roads(ctx, workspaces, nil)
}

// RoadsByID returns those of ids that are roads.
func (s *Store) RoadsByID(ctx context.Context, ids []string) ([]Road, error) {
	return s.roads(ctx, nil, ids)
}

func (s *Store) roads(ctx context.Context, workspaces, ids []string) ([]Road, error) {
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+`, value, oneway FROM (SELECT r.*, p.value,
			EXISTS (SELECT 1 FROM device_attributes o WHERE o.resource_id = r.id AND o.scope = 'server' AND o.key = 'oneway' AND o.value = 'true') AS oneway
		FROM resources r CROSS JOIN LATERAL (SELECT value FROM device_attributes WHERE resource_id = r.id AND key = '`+model.PathAttribute+`'
			ORDER BY array_position(ARRAY['server', 'shared', 'client'], scope) LIMIT 1) p
		WHERE r.kind = 'asset' AND r.labels @> $2 AND ($1::uuid[] IS NULL OR r.owner_workspace = ANY($1::uuid[]))
			AND ($3::uuid[] IS NULL OR r.id = ANY($3::uuid[]))) x ORDER BY name, id`, uids(workspaces), labelsJSON(RoadLabel), uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Road, error) {
		var x Road
		var err error
		x.Asset, err = scanResource(withMore{r, []any{&x.Path, &x.OneWay}})
		return x, err
	})
}

// Corners returns the path of a road, nil if it is none.
func (r Road) Corners() [][2]float64 {
	var list [][]float64
	if json.Unmarshal(r.Path, &list) != nil || len(list) < 2 {
		return nil
	}
	out := make([][2]float64, len(list))
	for i, c := range list {
		if len(c) != 2 || !model.OnEarth(c[0], c[1]) {
			return nil
		}
		out[i] = [2]float64{c[0], c[1]}
	}
	return out
}

// RoadPass is a pass of a vehicle over a road.
type RoadPass struct {
	VehicleID string `json:"vehicleId"`
	vehicle.Pass
}

const passCols = `road_id::text, vehicle_id::text, started_at, ended_at, back, metres, plowed, treated, kg, litres, material`

func scanPass(r pgx.CollectableRow) (RoadPass, error) {
	var p RoadPass
	return p, r.Scan(&p.Road, &p.VehicleID, &p.Start, &p.End, &p.Back, &p.Metres, &p.Plowed, &p.Treated, &p.Kg, &p.Litres, &p.Material)
}

// RoadPasses returns the passes over roads that ended in [from, to), the
// newest first.
func (s *Store) RoadPasses(ctx context.Context, roads []string, from, to time.Time, limit int) ([]RoadPass, error) {
	rows, err := s.db.Query(ctx, `SELECT `+passCols+` FROM road_passes WHERE road_id = ANY($1::uuid[]) AND ended_at >= $2 AND ended_at < $3
		ORDER BY ended_at DESC, started_at DESC, vehicle_id LIMIT $4`, uids(roads), from, to, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPass)
}

// PassSpan returns from when to when the passes of a vehicle go that a change
// from one time to another may alter: those less than vehicle.PassGap away.
func (s *Store) PassSpan(ctx context.Context, id string, from, to time.Time) (time.Time, time.Time, error) {
	err := s.db.QueryRow(ctx, `SELECT least($2::timestamptz, min(started_at)), greatest($3::timestamptz, max(ended_at)) FROM road_passes
		WHERE vehicle_id = $1::uuid AND ended_at >= $4 AND started_at <= $5`, uid(id), from, to, from.Add(-vehicle.PassGap), to.Add(vehicle.PassGap)).Scan(&from, &to)
	return from, to, err
}

// SetPasses replaces the passes that a change may alter, and marks the change
// as done up to the time done, and as looked at then. It returns the roads of
// those it took away.
func (s *Store) SetPasses(ctx context.Context, c VehicleChange, done time.Time, passes []vehicle.Pass, looked time.Time) ([]string, error) {
	var gone []string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := holds(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM road_passes WHERE vehicle_id = $1::uuid AND ended_at >= $2 AND started_at <= $3 RETURNING road_id::text`,
			uid(c.ID), c.From.Add(-vehicle.PassGap), done.Add(vehicle.PassGap))
		if err != nil {
			return err
		}
		if gone, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		batch := &pgx.Batch{}
		for _, p := range passes {
			// A road deleted meanwhile has none.
			batch.Queue(`INSERT INTO road_passes (road_id, vehicle_id, started_at, ended_at, back, metres, plowed, treated, kg, litres, material)
				SELECT $1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11 WHERE EXISTS (SELECT 1 FROM resources WHERE id = $1::uuid)
				ON CONFLICT DO NOTHING`, p.Road, c.ID, p.Start, p.End, p.Back, p.Metres, some(p.Plowed), some(p.Treated), p.Kg, p.Litres, p.Material)
		}
		// Done is a span that ends before it begins.
		batch.Queue(`UPDATE vehicle_changes SET looked_at = $3,
			from_ts = CASE WHEN n = $2 AND to_ts <= $4 THEN to_ts + interval '1 microsecond' WHEN n = $2 THEN $4 ELSE from_ts END
			WHERE resource_id = $1::uuid`, uid(c.ID), c.n, looked, done)
		return tx.SendBatch(ctx, batch).Close()
	})
	return gone, err
}

func some[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// ServedRoads returns the roads that had a pass since a time.
func (s *Store) ServedRoads(ctx context.Context, since time.Time) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT road_id::text FROM road_passes WHERE ended_at >= $1`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// withMore scans more columns after those that a scan function knows.
type withMore struct {
	row  pgx.Row
	more []any
}

func (w withMore) Scan(dest ...any) error { return w.row.Scan(append(dest, w.more...)...) }
