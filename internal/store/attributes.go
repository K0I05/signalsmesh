package store

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/flood"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/parking"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/radar"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/signalperf"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/waste"
	"github.com/K0I05/signalsmesh/internal/winter"
)

// Attribute scopes.
const (
	ScopeServer = "server"
	ScopeShared = "shared"
	ScopeClient = "client"
)

// MaxAttributes is how many attributes one device may hold across scopes.
const MaxAttributes = 500

// Attribute is one named value of a device.
type Attribute struct {
	Scope     string          `json:"scope"`
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// Attributes lists a device's attributes, in one scope or all when scope is "".
func (s *Store) Attributes(ctx context.Context, deviceID, scope string) ([]Attribute, error) {
	rows, err := s.db.Query(ctx, `SELECT scope, key, value, updated_at FROM device_attributes
		WHERE resource_id = $1::uuid AND ($2 = '' OR scope = $2) ORDER BY scope, key`, uid(deviceID), scope)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attribute, error) {
		var a Attribute
		err := r.Scan(&a.Scope, &a.Key, &a.Value, &a.UpdatedAt)
		return a, err
	})
}

// AttributeMap returns one scope of a device's attributes as key -> value.
func (s *Store) AttributeMap(ctx context.Context, deviceID, scope string) (map[string]json.RawMessage, error) {
	attrs, err := s.Attributes(ctx, deviceID, scope)
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(attrs))
	for _, a := range attrs {
		out[a.Key] = a.Value
	}
	return out, nil
}

// SetAttributes writes values into one scope of a device, replacing keys
// that exist. It fails with InvalidError when the device would hold more
// than MaxAttributes.
func (s *Store) SetAttributes(ctx context.Context, deviceID, scope string, values map[string]json.RawMessage) error {
	if len(values) == 0 {
		return nil
	}
	defer s.touch(ChangeAttributes, deviceID)
	if _, ok := values[quality.LimitsKey]; ok {
		defer s.quality.forget()
	}
	// A device that describes itself as a camera is listed with the cameras
	// before its first picture.
	isCamera := scope == ScopeClient && bytes.HasPrefix(bytes.TrimSpace(values["camera"]), []byte("{"))
	return s.InTx(ctx, func(st *Store) error {
		tx := st.db
		// Lock the device row so concurrent writers count consistently.
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM device_attributes WHERE resource_id = (
			SELECT id FROM resources WHERE id::text = $1 FOR UPDATE)`, deviceID).Scan(&n); err != nil {
			return mapErr(err)
		}
		if scope == ScopeShared { // these are sent to the device
			if err := stopped(ctx, tx, deviceID); err != nil {
				return err
			}
		}
		keys := make([]string, 0, len(values))
		vals := make([]string, 0, len(values))
		for k, v := range values {
			keys = append(keys, k)
			vals = append(vals, string(v))
		}
		var added int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM unnest($3::text[]) k WHERE NOT EXISTS (
			SELECT 1 FROM device_attributes WHERE resource_id = $1::uuid AND scope = $2 AND key = k)`,
			uid(deviceID), scope, keys).Scan(&added); err != nil {
			return mapErr(err)
		}
		if n+added > MaxAttributes {
			return &InvalidError{Msg: "a device holds at most 500 attributes"}
		}
		if isCamera {
			if _, err := tx.Exec(ctx, `INSERT INTO cameras (resource_id) VALUES ($1::uuid) ON CONFLICT DO NOTHING`, deviceID); err != nil {
				return mapErr(err)
			}
		}
		trail := trailOf(ctx)
		if _, err := tx.Exec(ctx, `INSERT INTO data_queue (resource_id, kind, ts, vals, trail, backfill)
			SELECT $1::uuid, 'attributes', now(), jsonb_object_agg($2::text || '/' || n.k, n.v::jsonb), $5::text[], $6::bool
			FROM unnest($3::text[], $4::text[]) AS n(k, v)
			LEFT JOIN device_attributes a ON a.resource_id = $1::uuid AND a.scope = $2 AND a.key = n.k
			WHERE `+anyProcessor+` AND a.value IS DISTINCT FROM n.v::jsonb
			HAVING count(*) > 0`, deviceID, scope, keys, vals, trail.IDs, trail.Backfill); err != nil {
			return mapErr(err)
		}
		if _, ok := values[signalperf.SetupKey]; ok && scope == ScopeServer {
			// What was worked out for the last day used other detectors.
			if _, err := tx.Exec(ctx, `UPDATE signal_hours SET changed_at = now() - interval '1 minute'
				WHERE resource_id = $1::uuid AND hour > now() - interval '26 hours'`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		_, moved := values["latitude"]
		if _, ok := values[roadcast.SetupKey]; (ok || moved) && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE road_stations SET again = true, memory = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		_, drawn := values[model.PathAttribute]
		if _, ok := values[radar.SetupKey]; (ok || moved || drawn) && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE radar_watches SET at = 'epoch' WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[stretch.SetupKey]; (ok || drawn) && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE road_lines SET due = 'epoch' WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[winter.SetupKey]; ok && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE winter_routes SET due = 'epoch', state = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		_, outlined := values[farm.AreaKey]
		if _, ok := values[farm.SetupKey]; (ok || outlined) && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE fields SET due = 'epoch', hour = NULL, filled = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[waste.SetupKey]; ok && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE waste_areas SET due = 'epoch', state = NULL, bins = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[parking.SetupKey]; ok && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE parkings SET due = 'epoch', filled = NULL, state = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[flood.SetupKey]; ok && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE floods SET due = 'epoch', filled = NULL, state = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, ok := values[building.SetupKey]; ok && scope == ScopeServer {
			if _, err := tx.Exec(ctx, `UPDATE buildings SET due = 'epoch', filled = NULL WHERE resource_id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_attributes (resource_id, scope, key, value)
			SELECT $1::uuid, $2, k, v::jsonb FROM unnest($3::text[], $4::text[]) AS t(k, v)
			ON CONFLICT (resource_id, scope, key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
			deviceID, scope, keys, vals); err != nil {
			return mapErr(err)
		}
		if _, ok := values[vehicle.SetupKey]; ok && scope == ScopeServer {
			// A new vehicle has been on roads before, if it sent where it was.
			if _, err := tx.Exec(ctx, `INSERT INTO vehicle_changes (resource_id, from_ts, to_ts) VALUES ($1::uuid, now() - interval '1 day', now())
				ON CONFLICT DO NOTHING`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		if scope == ScopeShared {
			if _, err := tx.Exec(ctx, `UPDATE resources SET shared_attrs_at = clock_timestamp() WHERE id = $1::uuid`, uid(deviceID)); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// DeleteAttribute removes one attribute. It returns ErrNotFound when the
// attribute does not exist.
func (s *Store) DeleteAttribute(ctx context.Context, deviceID, scope, key string) error {
	defer s.touch(ChangeAttributes, deviceID)
	if key == quality.LimitsKey {
		defer s.quality.forget()
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if scope == ScopeShared {
			if err := stopped(ctx, tx, deviceID); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `DELETE FROM device_attributes WHERE resource_id = $1::uuid AND scope = $2 AND key = $3`,
			uid(deviceID), scope, key)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if scope == ScopeShared {
			_, err = tx.Exec(ctx, `UPDATE resources SET shared_attrs_at = clock_timestamp() WHERE id = $1::uuid`, uid(deviceID))
		}
		return mapErr(err)
	})
}

// SharedAttrsChanged returns, for the given devices, when their shared
// attributes last changed. Devices whose shared attributes never changed
// are left out.
func (s *Store) SharedAttrsChanged(ctx context.Context, deviceIDs []string) (map[string]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, shared_attrs_at FROM resources
		WHERE id = ANY($1::uuid[]) AND shared_attrs_at IS NOT NULL`, uids(deviceIDs))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}
