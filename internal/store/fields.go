package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/farm"
)

// FieldDays is how many days of a field are kept.
const FieldDays = 800

// Field is an asset that is a field, with what was worked out for it.
type Field struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Area      json.RawMessage // its corners, or nil
	Due       time.Time       // when to look again
	Cell      string          // of the public weather
	Hour      time.Time       // of the outlook
	Problem   string          // why there is no new one
	Note      string          // what it had to do without
	Outlook   *farm.Outlook
	Now       *farm.Now
	Water     *farm.Advice
	Filled    string // up to which day its days are worked out
}

const (
	fieldEnabled = ` AND a.value @> '{"enabled": true}'`
	fieldCols    = `d.id::text, d.owner_workspace::text, a.value, p.value, coalesce(f.due, 'epoch'), coalesce(f.cell, ''), coalesce(f.hour, 'epoch'),
		coalesce(f.problem, ''), coalesce(f.note, ''), f.outlook, f.now, f.water, coalesce(f.filled::text, '')
		FROM device_attributes a JOIN resources d ON d.id = a.resource_id AND d.kind = 'asset'
		LEFT JOIN device_attributes p ON p.resource_id = d.id AND p.scope = 'server' AND p.key = '` + farm.AreaKey + `'
		LEFT JOIN fields f ON f.resource_id = d.id
		WHERE a.scope = 'server' AND a.key = '` + farm.SetupKey + `'`
)

func scanField(r pgx.CollectableRow) (Field, error) {
	var x Field
	return x, r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Area, &x.Due, &x.Cell, &x.Hour, &x.Problem, &x.Note, &x.Outlook, &x.Now, &x.Water, &x.Filled)
}

// DueFields returns fields that are to be looked at. Of parts, it looks at
// the fields of one, so that servers can share them.
func (s *Store) DueFields(ctx context.Context, now time.Time, part, parts, limit int) ([]Field, error) {
	rows, err := s.db.Query(ctx, `SELECT `+fieldCols+fieldEnabled+`
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (f.due IS NULL OR f.due <= $1)
		ORDER BY coalesce(f.due, 'epoch'), d.id LIMIT $4`, now, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanField)
}

// Fields returns those of some assets that are fields.
func (s *Store) Fields(ctx context.Context, ids []string) ([]Field, error) {
	rows, err := s.db.Query(ctx, `SELECT `+fieldCols+` AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanField)
}

// FieldCells returns the cells of the public weather that fields need.
func (s *Store) FieldCells(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT f.cell FROM fields f JOIN device_attributes a ON a.resource_id = f.resource_id
		WHERE a.scope = 'server' AND a.key = '`+farm.SetupKey+`'`+fieldEnabled+` AND f.cell <> '' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetField keeps what was worked out, and not the setup, with those days that
// changed. seen is Due as it was read: if someone changed the field
// meanwhile, it stays due.
func (s *Store) SetField(ctx context.Context, x Field, days []farm.Day, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var hour *time.Time
		if x.Hour.Unix() > 0 {
			hour = &x.Hour
		}
		if _, err := tx.db.Exec(ctx, `INSERT INTO fields AS f (resource_id, due, cell, hour, problem, note, outlook, now, filled, water)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, nullif($9, '')::date, $11)
			ON CONFLICT (resource_id) DO UPDATE SET due = CASE WHEN f.due = $10 THEN EXCLUDED.due ELSE f.due END, cell = EXCLUDED.cell,
				hour = CASE WHEN f.due = $10 THEN EXCLUDED.hour END, filled = CASE WHEN f.due = $10 THEN EXCLUDED.filled END,
				problem = EXCLUDED.problem, note = EXCLUDED.note, outlook = EXCLUDED.outlook, now = EXCLUDED.now, water = EXCLUDED.water`,
			uid(x.ID), x.Due, x.Cell, hour, x.Problem, x.Note, x.Outlook, x.Now, x.Filled, seen, x.Water); err != nil {
			return mapErr(err)
		}
		return tx.SetFieldDays(ctx, x.ID, days)
	})
}

// SetFieldDays keeps what is known of some days; what is not, stays.
func (s *Store) SetFieldDays(ctx context.Context, id string, days []farm.Day) error {
	return s.InTx(ctx, func(tx *Store) error {
		for _, d := range days {
			// Each part of a day is written by whoever knows it.
			if _, err := tx.db.Exec(ctx, `INSERT INTO field_days AS f (resource_id, day, low, high, hours, night, wet, under, harm, said, raw, source, seen, ahead)
				VALUES ($1::uuid, $2::text::date, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
				ON CONFLICT (resource_id, day) DO UPDATE SET low = coalesce(EXCLUDED.low, f.low), high = coalesce(EXCLUDED.high, f.high),
					hours = CASE WHEN EXCLUDED.low IS NULL THEN f.hours ELSE EXCLUDED.hours END, night = coalesce(EXCLUDED.night, f.night),
					wet = coalesce(EXCLUDED.wet, f.wet), under = coalesce(EXCLUDED.under, f.under), harm = coalesce(EXCLUDED.harm, f.harm),
					said = coalesce(EXCLUDED.said, f.said), raw = coalesce(EXCLUDED.raw, f.raw), source = coalesce(nullif(EXCLUDED.source, ''), f.source),
					seen = coalesce(EXCLUDED.seen, f.seen), ahead = coalesce(EXCLUDED.ahead, f.ahead)`,
				uid(id), d.Day, d.Low, d.High, d.Hours, d.Night, d.Wet, d.Under, d.Some, d.Said, d.Raw, d.Source, d.Seen, d.Ahead); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// FieldHistory returns the days of a field from one on, the oldest first.
func (s *Store) FieldHistory(ctx context.Context, id, from string) ([]farm.Day, error) {
	rows, err := s.db.Query(ctx, `SELECT day::text, low, high, hours, night, wet, under, harm, said, raw, source, seen, ahead, hand, given
		FROM field_days WHERE resource_id = $1::uuid AND day >= $2::text::date ORDER BY day`, uid(id), from)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (farm.Day, error) {
		var d farm.Day
		return d, r.Scan(&d.Day, &d.Low, &d.High, &d.Hours, &d.Night, &d.Wet, &d.Under, &d.Some, &d.Said, &d.Raw, &d.Source, &d.Seen, &d.Ahead, &d.Hand, &d.Water)
	})
}

// DeviceIn tells whether a device is in one of some workspaces.
func (s *Store) DeviceIn(ctx context.Context, id string, workspaces []string) (ok bool, err error) {
	err = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM resources WHERE id = $1::uuid AND kind = 'device' AND owner_workspace = ANY($2::uuid[]))`, uid(id), uids(workspaces)).Scan(&ok)
	return ok, err
}

// StationDays returns the lowest and highest of a temperature on each day,
// and the lowest of each night, in a time zone, from a time on.
func (s *Store) StationDays(ctx context.Context, station, stream, tz string, from, to time.Time) ([]farm.Day, error) {
	rows, err := s.db.Query(ctx, `WITH p AS (
			SELECT ts AT TIME ZONE $3 AS at, num FROM stream_points
			WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $4 AND ts <= $5 AND num BETWEEN -60 AND 60 AND `+notBad+`),
		days AS (SELECT at::date AS day, min(num) AS low, max(num) AS high, count(DISTINCT date_trunc('hour', at)) AS hours FROM p GROUP BY 1),
		nights AS (SELECT (at + interval '12 hours')::date AS day, min(num) AS night FROM p GROUP BY 1)
		SELECT coalesce(d.day, n.day)::text, d.low, d.high, coalesce(d.hours, 0), n.night FROM days d FULL JOIN nights n ON n.day = d.day ORDER BY 1`,
		uid(station), stream, tz, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (farm.Day, error) {
		var d farm.Day
		return d, r.Scan(&d.Day, &d.Low, &d.High, &d.Hours, &d.Night)
	})
}

// Binned returns some number streams of a device in steps of ten minutes, by
// the time of the last reading in each.
func (s *Store) Binned(ctx context.Context, id string, streams []string, from, to time.Time) (times []time.Time, values []map[string]float64, err error) {
	rows, err := s.db.Query(ctx, `SELECT date_bin($5::interval, ts, 'epoch'::timestamptz) AS bin, stream, max(ts), avg(num)
		FROM stream_points WHERE resource_id = $1::uuid AND stream = ANY($2) AND ts > $3 AND ts <= $4 AND num <> 'NaN' AND `+notBad+`
		GROUP BY 1, 2 ORDER BY 1`, uid(id), streams, from, to, roadBin.String())
	if err != nil {
		return nil, nil, mapErr(err)
	}
	var bin, at, last time.Time
	var stream string
	var num float64
	_, err = pgx.ForEachRow(rows, []any{&bin, &stream, &at, &num}, func() error {
		if len(times) == 0 || !bin.Equal(last) {
			last = bin
			times, values = append(times, at), append(values, map[string]float64{})
		}
		i := len(times) - 1
		values[i][stream] = num
		if at.After(times[i]) {
			times[i] = at
		}
		return nil
	})
	return times, values, err
}

// PruneFields deletes days that are too old.
func (s *Store) PruneFields(ctx context.Context, now time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM field_days WHERE day < $1`, now.AddDate(0, 0, -FieldDays))
	return err
}

// FieldOf returns one field with what was worked out, or ErrNotFound if the
// asset is none.
func (s *Store) FieldOf(ctx context.Context, id string) (Field, error) {
	list, err := s.Fields(ctx, []string{id})
	if err != nil {
		return Field{}, mapErr(err)
	}
	if len(list) == 0 {
		return Field{}, ErrNotFound
	}
	return list[0], nil
}
