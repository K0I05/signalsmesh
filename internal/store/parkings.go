package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/parking"
)

// parkingYears is for how many years the hours of places to park are kept.
const parkingYears = 3

// Parking is a place to park, with what was worked out.
type Parking struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time
	Filled    time.Time // zero if nothing is
	Cars      float64   // at that time, of gates
	State     *parking.State
	Spaces    map[string]*parking.Space
	Note      string
}

const (
	parkingEnabled = ` AND a.value @> '{"enabled": true}'`
	parkingCols    = `d.id::text, d.owner_workspace::text, a.value, coalesce(p.due, 'epoch'), p.filled, coalesce(p.cars, 0), p.state, p.spaces, coalesce(p.note, '')
		FROM device_attributes a JOIN resources d ON d.id = a.resource_id AND d.kind = 'asset'
		LEFT JOIN parkings p ON p.resource_id = d.id
		WHERE a.scope = 'server' AND a.key = '` + parking.SetupKey + `'`
)

func scanParking(r pgx.CollectableRow) (Parking, error) {
	var x Parking
	var filled *time.Time
	err := r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &filled, &x.Cars, &x.State, &x.Spaces, &x.Note)
	if filled != nil {
		x.Filled = *filled
	}
	return x, err
}

// DueParkings returns places that are to be looked at. Of parts, it looks at
// those of one, so that servers can share them.
func (s *Store) DueParkings(ctx context.Context, now time.Time, part, parts, limit int) ([]Parking, error) {
	rows, err := s.db.Query(ctx, `SELECT `+parkingCols+parkingEnabled+`
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (p.due IS NULL OR p.due <= $1)
		ORDER BY coalesce(p.due, 'epoch'), d.id LIMIT $4`, now, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanParking)
}

// Parkings returns those of some assets that are places to park.
func (s *Store) Parkings(ctx context.Context, ids []string) ([]Parking, error) {
	rows, err := s.db.Query(ctx, `SELECT `+parkingCols+` AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanParking)
}

// ParkingOf returns one place, or ErrNotFound if the asset is none.
func (s *Store) ParkingOf(ctx context.Context, id string) (Parking, error) {
	list, err := s.Parkings(ctx, []string{id})
	if err != nil {
		return Parking{}, mapErr(err)
	}
	if len(list) == 0 {
		return Parking{}, ErrNotFound
	}
	return list[0], nil
}

// SetParking keeps what was worked out, and the hours that replace those from
// the first of them until Filled. seen is Due as it was read: if someone
// changed the settings meanwhile, it stays due.
func (s *Store) SetParking(ctx context.Context, x Parking, hours []parking.Hour, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var filled *time.Time
		if !x.Filled.IsZero() {
			filled = &x.Filled
		}
		tag, err := tx.db.Exec(ctx, `INSERT INTO parkings AS p (resource_id, due, filled, cars, state, spaces, note)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (resource_id) DO UPDATE SET due = EXCLUDED.due, filled = EXCLUDED.filled, cars = EXCLUDED.cars, state = EXCLUDED.state,
				spaces = EXCLUDED.spaces, note = EXCLUDED.note WHERE p.due = $8`,
			uid(x.ID), x.Due, filled, x.Cars, x.State, x.Spaces, x.Note, seen)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict // of other settings
		}
		if len(hours) == 0 {
			return nil
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM parking_hours WHERE resource_id = $1::uuid AND hour >= $2 AND hour < $3`, uid(x.ID), hours[0].Hour, x.Filled); err != nil {
			return mapErr(err)
		}
		list, err := json.Marshal(hours)
		if err != nil {
			return err
		}
		_, err = tx.db.Exec(ctx, `INSERT INTO parking_hours (resource_id, hour, used, full_min, known_min, came)
			SELECT $1::uuid, h.hour, h.used, h."full", h.known, h.came
			FROM jsonb_to_recordset($2::jsonb) AS h(hour timestamptz, used real, "full" smallint, known smallint, came integer)`, uid(x.ID), string(list))
		return mapErr(err)
	})
}

// ParkingHours returns hours in [from, to), the oldest first.
func (s *Store) ParkingHours(ctx context.Context, id string, from, to time.Time) ([]parking.Hour, error) {
	rows, err := s.db.Query(ctx, `SELECT hour, round(used::numeric, 1)::float8, full_min, known_min, came FROM parking_hours
		WHERE resource_id = $1::uuid AND hour >= $2 AND hour < $3 ORDER BY hour`, uid(id), from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.Hour, error) {
		var h parking.Hour
		return h, r.Scan(&h.Hour, &h.Used, &h.Full, &h.Known, &h.Came)
	})
}

// ParkingUsual is one hour of the usual week.
type ParkingUsual struct {
	Used float64 `json:"used"` // % taken
	Full float64 `json:"full"` // % of the time
	Days int     `json:"days"` // that it comes from
}

// ParkingWeek returns the usual week since a time: seven days from Monday on,
// each with 24 hours of a time zone. Hours that are not known are nil.
func (s *Store) ParkingWeek(ctx context.Context, id, zone string, since time.Time) ([][]*ParkingUsual, error) {
	out := make([][]*ParkingUsual, 7)
	for i := range out {
		out[i] = make([]*ParkingUsual, 24)
	}
	rows, err := s.db.Query(ctx, `SELECT extract(isodow FROM hour AT TIME ZONE $2)::int, extract(hour FROM hour AT TIME ZONE $2)::int,
			round((sum(used * known_min) / sum(known_min))::numeric, 1)::float8, round(100.0 * sum(full_min) / sum(known_min), 1)::float8, count(*)
		FROM parking_hours WHERE resource_id = $1::uuid AND hour >= $3 AND known_min > 0 GROUP BY 1, 2`, uid(id), zone, since)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var d, h int
		var u ParkingUsual
		if err := rows.Scan(&d, &h, &u.Used, &u.Full, &u.Days); err != nil {
			return nil, err
		}
		out[d-1][h] = &u
	}
	return out, rows.Err()
}

// PruneParkings deletes hours that are too old.
func (s *Store) PruneParkings(ctx context.Context, now time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM parking_hours WHERE hour < $1`, now.AddDate(-parkingYears, 0, 0))
	return err
}
