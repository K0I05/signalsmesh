package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/flood"
)

// floodYears is for how many years events of high water are kept.
const floodYears = 10

// FloodRain is what fell at a place, in mm.
type FloodRain struct {
	Time time.Time `json:"time"` // of the last reading
	H1   float64   `json:"h1"`
	H6   float64   `json:"h6"`
	H24  float64   `json:"h24"`
}

// Flood is an asset that is watched for high water, with what was worked out.
type Flood struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time
	Filled    time.Time // zero if nothing is
	State     *flood.State
	Rain      *FloodRain
	Warned    *time.Time
	Note      string
}

const (
	floodEnabled = ` AND a.value @> '{"enabled": true}'`
	floodCols    = `d.id::text, d.owner_workspace::text, a.value, coalesce(f.due, 'epoch'), f.filled, f.state, f.rain, f.warned, coalesce(f.note, '')
		FROM device_attributes a JOIN resources d ON d.id = a.resource_id AND d.kind = 'asset'
		LEFT JOIN floods f ON f.resource_id = d.id
		WHERE a.scope = 'server' AND a.key = '` + flood.SetupKey + `'`
	eventCols = `began, last, ended, peak, peak_at, reached, minutes, road, warned`
)

func scanFlood(r pgx.CollectableRow) (Flood, error) {
	var x Flood
	var filled *time.Time
	err := r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &filled, &x.State, &x.Rain, &x.Warned, &x.Note)
	if filled != nil {
		x.Filled = *filled
	}
	return x, err
}

func scanFloodEvent(r pgx.CollectableRow) (flood.Event, error) {
	var x flood.Event
	return x, r.Scan(&x.Began, &x.Last, &x.Ended, &x.Peak, &x.PeakAt, &x.Reached, &x.Minutes, &x.Road, &x.Warned)
}

// DueFloods returns places that are to be looked at. Of parts, it looks at
// those of one, so that servers can share them.
func (s *Store) DueFloods(ctx context.Context, now time.Time, part, parts, limit int) ([]Flood, error) {
	rows, err := s.db.Query(ctx, `SELECT `+floodCols+floodEnabled+`
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (f.due IS NULL OR f.due <= $1)
		ORDER BY coalesce(f.due, 'epoch'), d.id LIMIT $4`, now, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanFlood)
}

// Floods returns those of some assets that are watched for high water.
func (s *Store) Floods(ctx context.Context, ids []string) ([]Flood, error) {
	rows, err := s.db.Query(ctx, `SELECT `+floodCols+` AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanFlood)
}

// FloodOf returns one place, or ErrNotFound if the asset is none.
func (s *Store) FloodOf(ctx context.Context, id string) (Flood, error) {
	list, err := s.Floods(ctx, []string{id})
	if err != nil {
		return Flood{}, mapErr(err)
	}
	if len(list) == 0 {
		return Flood{}, ErrNotFound
	}
	return list[0], nil
}

// SetFlood keeps what was worked out, and events that are new or went on.
// again is from when on the events before are replaced, or zero. seen is Due as
// it was read: if someone changed the settings meanwhile, it stays due.
func (s *Store) SetFlood(ctx context.Context, x Flood, events []flood.Event, again, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var filled *time.Time
		if !x.Filled.IsZero() {
			filled = &x.Filled
		}
		tag, err := tx.db.Exec(ctx, `INSERT INTO floods AS f (resource_id, due, filled, state, rain, warned, note)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (resource_id) DO UPDATE SET due = EXCLUDED.due, filled = EXCLUDED.filled, state = EXCLUDED.state,
				rain = EXCLUDED.rain, warned = EXCLUDED.warned, note = EXCLUDED.note WHERE f.due = $8`,
			uid(x.ID), x.Due, filled, x.State, x.Rain, x.Warned, x.Note, seen)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict // of other settings
		}
		if !again.IsZero() {
			if _, err := tx.db.Exec(ctx, `DELETE FROM flood_events WHERE resource_id = $1::uuid AND last >= $2`, uid(x.ID), again); err != nil {
				return mapErr(err)
			}
		}
		for _, v := range events {
			if _, err := tx.db.Exec(ctx, `INSERT INTO flood_events (resource_id, `+eventCols+`) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				ON CONFLICT (resource_id, began) DO UPDATE SET last = EXCLUDED.last, ended = EXCLUDED.ended, peak = EXCLUDED.peak, peak_at = EXCLUDED.peak_at,
					reached = EXCLUDED.reached, minutes = EXCLUDED.minutes, road = EXCLUDED.road, warned = EXCLUDED.warned`,
				uid(x.ID), v.Began, v.Last, v.Ended, v.Peak, v.PeakAt, v.Reached, v.Minutes, v.Road, v.Warned); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// FloodEvents returns the times of high water since a time, the oldest first.
func (s *Store) FloodEvents(ctx context.Context, id string, since time.Time) ([]flood.Event, error) {
	rows, err := s.db.Query(ctx, `SELECT `+eventCols+` FROM flood_events WHERE resource_id = $1::uuid AND last >= $2 ORDER BY began`, uid(id), since)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, scanFloodEvent)
}

// OpenFloodEvent returns the event that has not ended, or nil.
func (s *Store) OpenFloodEvent(ctx context.Context, id string) (*flood.Event, error) {
	rows, err := s.db.Query(ctx, `SELECT `+eventCols+` FROM flood_events WHERE resource_id = $1::uuid AND NOT ended ORDER BY began DESC LIMIT 1`, uid(id))
	if err != nil {
		return nil, mapErr(err)
	}
	list, err := pgx.CollectRows(rows, scanFloodEvent)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// Extremes returns the highest number of a stream in each step of time, or
// the lowest.
func (s *Store) Extremes(ctx context.Context, id, stream string, lowest bool, step time.Duration, from, to time.Time) ([]flood.Reading, error) {
	fn := "max"
	if lowest {
		fn = "min"
	}
	rows, err := s.db.Query(ctx, `SELECT date_bin($5::interval, ts, 'epoch'::timestamptz) AS bin, `+fn+`(num) FROM stream_points
		WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts < $4 AND num <> 'NaN' AND `+notBad+` GROUP BY 1 ORDER BY 1`,
		uid(id), stream, from, to, step.String())
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (flood.Reading, error) {
		var x flood.Reading
		return x, r.Scan(&x.Time, &x.Value)
	})
}

// PruneFloods deletes events that are too old.
func (s *Store) PruneFloods(ctx context.Context, now time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM flood_events WHERE last < $1`, now.AddDate(-floodYears, 0, 0))
	return err
}
