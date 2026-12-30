package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/building"
)

const (
	// BuildingDays is how many days of a building are kept, and BuildingHours
	// for how many days its hours.
	BuildingDays, BuildingHours = 1200, 62
)

// Building is an asset that is a building, with how far it is worked out.
type Building struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time
	Filled    time.Time // zero if nothing is
	Checked   string
	Said      time.Time
	Note      string
}

const (
	buildingEnabled = ` AND a.value @> '{"enabled": true}'`
	buildingCols    = `d.id::text, d.owner_workspace::text, a.value, coalesce(b.due, 'epoch'), b.filled, coalesce(b.checked::text, ''), b.said, coalesce(b.note, '')
		FROM device_attributes a JOIN resources d ON d.id = a.resource_id AND d.kind = 'asset'
		LEFT JOIN buildings b ON b.resource_id = d.id
		WHERE a.scope = 'server' AND a.key = '` + building.SetupKey + `'`
)

func scanBuilding(r pgx.CollectableRow) (Building, error) {
	var x Building
	var filled, said *time.Time
	err := r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &filled, &x.Checked, &said, &x.Note)
	if filled != nil {
		x.Filled = *filled
	}
	if said != nil {
		x.Said = *said
	}
	return x, err
}

// DueBuildings returns buildings that are to be looked at. Of parts, it looks
// at those of one, so that servers can share them.
func (s *Store) DueBuildings(ctx context.Context, now time.Time, part, parts, limit int) ([]Building, error) {
	rows, err := s.db.Query(ctx, `SELECT `+buildingCols+buildingEnabled+`
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (b.due IS NULL OR b.due <= $1)
		ORDER BY coalesce(b.due, 'epoch'), d.id LIMIT $4`, now, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanBuilding)
}

// Buildings returns those of some assets that are buildings.
func (s *Store) Buildings(ctx context.Context, ids []string) ([]Building, error) {
	rows, err := s.db.Query(ctx, `SELECT `+buildingCols+` AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanBuilding)
}

// BuildingOf returns one building, or ErrNotFound if the asset is none.
func (s *Store) BuildingOf(ctx context.Context, id string) (Building, error) {
	list, err := s.Buildings(ctx, []string{id})
	if err != nil {
		return Building{}, mapErr(err)
	}
	if len(list) == 0 {
		return Building{}, ErrNotFound
	}
	return list[0], nil
}

// PartUse is what one piece of equipment or meter did.
type PartUse struct {
	building.Point
	Meter bool
	Hours []building.Use
}

// SetBuildingHours replaces the hours of some parts from one time until
// another. With fresh set, it first forgets all hours: the settings changed.
func (s *Store) SetBuildingHours(ctx context.Context, id string, parts []PartUse, from, to time.Time, fresh bool) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		if fresh {
			from, to = time.Unix(0, 0), to.AddDate(100, 0, 0)
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM building_hours WHERE resource_id = $1::uuid AND hour >= $2 AND hour < $3`, uid(id), from, to); err != nil {
			return mapErr(err)
		}
		for _, p := range parts {
			n := len(p.Hours)
			at, known, ran, off, used, usedOff := make([]time.Time, n), make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
			for i, u := range p.Hours {
				at[i], known[i], ran[i], off[i], used[i], usedOff[i] = u.Hour, u.Known, u.Ran, u.Off, u.Used, u.UsedOff
			}
			if _, err := tx.db.Exec(ctx, `INSERT INTO building_hours (resource_id, device_id, stream, meter, hour, known, ran, ran_off, used, used_off)
				SELECT $1::uuid, $2::uuid, $3, $4, * FROM unnest($5::timestamptz[], $6::float8[], $7::float8[], $8::float8[], $9::float8[], $10::float8[])`,
				uid(id), uid(p.Device), p.Stream, p.Meter, at, known, ran, off, used, usedOff); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// BuildingUse returns the hours of the parts of a building from one time until
// another.
func (s *Store) BuildingUse(ctx context.Context, id string, from, to time.Time) ([]PartUse, error) {
	rows, err := s.db.Query(ctx, `SELECT meter, device_id::text, stream, hour, known, ran, ran_off, used, used_off FROM building_hours
		WHERE resource_id = $1::uuid AND hour >= $2 AND hour < $3 ORDER BY meter, device_id, stream, hour`, uid(id), from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	var out []PartUse
	var p PartUse
	var u building.Use
	_, err = pgx.ForEachRow(rows, []any{&p.Meter, &p.Device, &p.Stream, &u.Hour, &u.Known, &u.Ran, &u.Off, &u.Used, &u.UsedOff}, func() error {
		if n := len(out); n == 0 || out[n-1].Point != p.Point || out[n-1].Meter != p.Meter {
			out = append(out, p)
		}
		out[len(out)-1].Hours = append(out[len(out)-1].Hours, u)
		return nil
	})
	return out, err
}

// SetBuilding keeps how far a building is worked out, and some of its days.
// seen is Due as it was read: if someone changed the settings meanwhile, it
// stays due and begins again.
func (s *Store) SetBuilding(ctx context.Context, x Building, days []building.DayUse, tenants map[string][]building.DayUse, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		some := func(t time.Time) *time.Time {
			if t.IsZero() {
				return nil
			}
			return &t
		}
		var still bool
		if err := tx.db.QueryRow(ctx, `INSERT INTO buildings AS b (resource_id, due, filled, checked, said, note)
			VALUES ($1::uuid, $2, $3, nullif($4, '')::date, $5, $6)
			ON CONFLICT (resource_id) DO UPDATE SET due = CASE WHEN b.due = $7 THEN EXCLUDED.due ELSE b.due END,
				filled = CASE WHEN b.due = $7 THEN EXCLUDED.filled END, checked = EXCLUDED.checked, said = EXCLUDED.said, note = EXCLUDED.note
			RETURNING b.due = $2`,
			uid(x.ID), x.Due, some(x.Filled), x.Checked, some(x.Said), x.Note, seen).Scan(&still); err != nil {
			return mapErr(err)
		}
		for _, d := range days {
			if _, err := tx.db.Exec(ctx, `INSERT INTO building_days AS b (resource_id, day, open, known, fuels, lost, outside)
				VALUES ($1::uuid, $2::text::date, $3, $4, $5, $6, $7)
				ON CONFLICT (resource_id, day) DO UPDATE SET open = EXCLUDED.open, known = EXCLUDED.known, fuels = EXCLUDED.fuels, lost = EXCLUDED.lost, outside = EXCLUDED.outside`,
				uid(x.ID), d.Day, d.Open, d.Known, d.Fuels, d.Lost, d.Outside); err != nil {
				return mapErr(err)
			}
		}
		if !still {
			return nil // a tenant may have other meters now
		}
		return tx.setTenantDays(ctx, x.ID, tenants)
	})
}

// BuildingHistory returns the days of buildings from one on, the oldest first.
func (s *Store) BuildingHistory(ctx context.Context, ids []string, from string) (map[string][]building.DayUse, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, day::text, open, known, fuels, lost, outside
		FROM building_days WHERE resource_id = ANY($1::uuid[]) AND day >= $2::text::date ORDER BY day`, uids(ids), from)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string][]building.DayUse{}
	for rows.Next() {
		var id string
		var d building.DayUse
		if err := rows.Scan(&id, &d.Day, &d.Open, &d.Known, &d.Fuels, &d.Lost, &d.Outside); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// Samples returns the numbers of a stream between two times, and the last one
// before and the first one after if they are not further away than around.
func (s *Store) Samples(ctx context.Context, p building.Point, from, to time.Time, around time.Duration) ([]building.Sample, error) {
	rows, err := s.db.Query(ctx, `(SELECT ts, num FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts < $3 AND ts >= $5 AND num <> 'NaN' AND `+notBad+` ORDER BY ts DESC LIMIT 1)
		UNION ALL (SELECT ts, num FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts < $4 AND num <> 'NaN' AND `+notBad+`)
		UNION ALL (SELECT ts, num FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $4 AND ts < $6 AND num <> 'NaN' AND `+notBad+` ORDER BY ts LIMIT 1) ORDER BY ts`,
		uid(p.Device), p.Stream, from, to, from.Add(-around), to.Add(around))
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (building.Sample, error) {
		var x building.Sample
		return x, r.Scan(&x.At, &x.V)
	})
}

// FirstSample is when the first reading of some streams since a time came.
func (s *Store) FirstSample(ctx context.Context, points []building.Point, since time.Time) (first time.Time, err error) {
	for _, p := range points {
		var t *time.Time
		if err := s.db.QueryRow(ctx, `SELECT (SELECT ts FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 ORDER BY ts LIMIT 1)`, uid(p.Device), p.Stream, since).Scan(&t); err != nil {
			return first, mapErr(err)
		}
		if t != nil && (first.IsZero() || t.Before(first)) {
			first = *t
		}
	}
	return first, nil
}

// DayMeans returns the average of a temperature on each day that has readings
// in 18 hours or more, or in all hours so far for the day of to.
func (s *Store) DayMeans(ctx context.Context, p building.Point, tz string, from, to time.Time) (map[string]float64, error) {
	rows, err := s.db.Query(ctx, `WITH h AS (SELECT date_trunc('hour', ts AT TIME ZONE $3) AS hour, avg(num) AS v FROM stream_points
			WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $4 AND ts < $5 AND num BETWEEN -70 AND 60 AND `+notBad+` GROUP BY 1)
		SELECT hour::date::text, avg(v) FROM h GROUP BY hour::date HAVING count(*) >= 18`, uid(p.Device), p.Stream, tz, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var day string
		var v float64
		if err := rows.Scan(&day, &v); err != nil {
			return nil, err
		}
		out[day] = v
	}
	return out, rows.Err()
}

// PruneBuildings deletes days and hours that are too old.
func (s *Store) PruneBuildings(ctx context.Context, now time.Time) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM building_hours WHERE hour < $1`, now.AddDate(0, 0, -BuildingHours)); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM tenant_days WHERE day < $1`, now.AddDate(0, 0, -BuildingDays)); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `DELETE FROM building_days WHERE day < $1`, now.AddDate(0, 0, -BuildingDays))
	return err
}
