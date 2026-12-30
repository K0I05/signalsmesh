package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/farm"
)

// What a watering is up to.
const (
	WaterPlanned   = "planned"
	WaterSent      = "sent"      // to the valve, which did not answer yet
	WaterRunning   = "running"   // the valve is open, as far as is known
	WaterDone      = "done"      // the time is over
	WaterFailed    = "failed"    // the valve did not open
	WaterMissed    = "missed"    // it was not sent in time
	WaterSkipped   = "skipped"   // rain came first
	WaterCancelled = "cancelled" // by a person before it began
)

// Watering is an order of a person to water a field.
type Watering struct {
	ID          string       `json:"id"`
	FieldID     string       `json:"fieldId"`
	Valve       string       `json:"valve"`
	Pump        string       `json:"-"`
	Status      string       `json:"status"`
	StartsAt    time.Time    `json:"startsAt"`
	Seconds     int          `json:"seconds"`
	MM          float64      `json:"mm"`
	Got         *float64     `json:"got,omitempty"`
	Metered     bool         `json:"metered"`
	MeterFrom   *float64     `json:"-"`
	CommandID   *string      `json:"-"`
	BeganAt     *time.Time   `json:"beganAt,omitempty"`
	EndedAt     *time.Time   `json:"endedAt,omitempty"`
	Advice      *farm.Advice `json:"advice,omitempty"`
	Note        string       `json:"note,omitempty"`
	CreatedBy   *string      `json:"-"`
	CreatedName string       `json:"createdBy"`
	StoppedName string       `json:"stoppedBy,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
}

// Open tells whether it is still to come or under way.
func (w Watering) Open() bool {
	return w.Status == WaterPlanned || w.Status == WaterSent || w.Status == WaterRunning
}

const (
	wateringCols = `id::text, resource_id::text, valve, pump, status, starts_at, seconds, mm, got, metered, meter_from, command_id::text,
		began_at, ended_at, advice, note, created_by::text, created_name, stopped_name, created_at`
	wateringOpen = `status IN ('planned', 'sent', 'running')`
)

func scanWatering(r pgx.CollectableRow) (Watering, error) {
	var w Watering
	return w, r.Scan(&w.ID, &w.FieldID, &w.Valve, &w.Pump, &w.Status, &w.StartsAt, &w.Seconds, &w.MM, &w.Got, &w.Metered, &w.MeterFrom, &w.CommandID,
		&w.BeganAt, &w.EndedAt, &w.Advice, &w.Note, &w.CreatedBy, &w.CreatedName, &w.StoppedName, &w.CreatedAt)
}

func (s *Store) wateringRows(ctx context.Context, q string, args ...any) ([]Watering, error) {
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, scanWatering)
}

func oneWatering(list []Watering, err error) (Watering, error) {
	if err != nil {
		return Watering{}, err
	}
	if len(list) == 0 {
		return Watering{}, ErrNotFound
	}
	return list[0], nil
}

// OrderWatering keeps an order. A field has one at a time: with another one
// open there is ErrConflict.
func (s *Store) OrderWatering(ctx context.Context, w Watering) (Watering, error) {
	var out Watering
	err := s.InTx(ctx, func(tx *Store) error {
		// Two people may order at the same time.
		if _, err := tx.db.Exec(ctx, `SELECT 1 FROM resources WHERE id = $1::uuid FOR UPDATE`, uid(w.FieldID)); err != nil {
			return mapErr(err)
		}
		var other bool
		if err := tx.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM waterings WHERE resource_id = $1::uuid AND `+wateringOpen+`)`, uid(w.FieldID)).Scan(&other); err != nil {
			return mapErr(err)
		} else if other {
			return ErrConflict
		}
		var err error
		if out, err = oneWatering(tx.wateringRows(ctx, `INSERT INTO waterings (resource_id, valve, pump, starts_at, seconds, mm, advice, created_by, created_name)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8::uuid, $9) RETURNING `+wateringCols,
			uid(w.FieldID), w.Valve, w.Pump, w.StartsAt, w.Seconds, w.MM, w.Advice, w.CreatedBy, w.CreatedName)); err != nil {
			return err
		}
		return tx.fieldAgain(ctx, w.FieldID)
	})
	return out, err
}

// fieldAgain has the water of a field worked out again soon.
func (s *Store) fieldAgain(ctx context.Context, field string) error {
	_, err := s.db.Exec(ctx, `UPDATE fields SET due = 'epoch', hour = NULL WHERE resource_id = $1::uuid`, uid(field))
	return err
}

// OpenWaterings returns those that are not over, the earliest first.
func (s *Store) OpenWaterings(ctx context.Context) ([]Watering, error) {
	return s.wateringRows(ctx, `SELECT `+wateringCols+` FROM waterings WHERE `+wateringOpen+` ORDER BY starts_at, created_at, id`)
}

// Waterings returns the newest of some fields.
func (s *Store) Waterings(ctx context.Context, fields []string, limit int) ([]Watering, error) {
	return s.wateringRows(ctx, `SELECT `+wateringCols+` FROM waterings WHERE resource_id = ANY($1::uuid[]) ORDER BY created_at DESC, id LIMIT $2`, uids(fields), limit)
}

// WateringOf returns one of a field.
func (s *Store) WateringOf(ctx context.Context, field, id string) (Watering, error) {
	return oneWatering(s.wateringRows(ctx, `SELECT `+wateringCols+` FROM waterings WHERE resource_id = $1::uuid AND id = $2::uuid`, uid(field), uid(id)))
}

// SetWatering keeps how an order goes on, if it still is as it was. If
// someone changed it meanwhile, there is ErrConflict.
func (s *Store) SetWatering(ctx context.Context, w Watering, was string) error {
	return s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `UPDATE waterings SET status = $3, got = $4, metered = $5, meter_from = $6, command_id = $7::uuid, began_at = $8, ended_at = $9, note = $10, stopped_name = $11, seconds = $12
			WHERE id = $1::uuid AND status = $2`, uid(w.ID), was, w.Status, w.Got, w.Metered, w.MeterFrom, w.CommandID, w.BeganAt, w.EndedAt, w.Note, w.StoppedName, w.Seconds)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict
		}
		if w.Open() {
			return nil
		}
		return tx.fieldAgain(ctx, w.FieldID)
	})
}

// SendWatering sends the command of an order to the valve and keeps the order
// with it, or neither.
func (s *Store) SendWatering(ctx context.Context, w Watering, was string, c Command, ttl time.Duration) (Watering, error) {
	err := s.InTx(ctx, func(tx *Store) error {
		sent, err := tx.CreateCommand(ctx, c, ttl)
		if err != nil {
			return err
		}
		w.CommandID = &sent.ID
		return tx.SetWatering(ctx, w, was)
	})
	return w, err
}

// PumpFree returns when the last watering with a pump ended.
func (s *Store) PumpFree(ctx context.Context, pump string) (time.Time, error) {
	var at *time.Time
	if err := s.db.QueryRow(ctx, `SELECT max(ended_at) FROM waterings WHERE pump = $1`, pump).Scan(&at); err != nil || at == nil {
		return time.Time{}, err
	}
	return *at, nil
}

// SetFieldDay keeps the rain and the water that somebody says a day had, in
// mm. nil is that nobody says.
func (s *Store) SetFieldDay(ctx context.Context, id, day string, rain, given *float64) error {
	return s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `INSERT INTO field_days (resource_id, day, hand, given) VALUES ($1::uuid, $2::text::date, $3, $4)
			ON CONFLICT (resource_id, day) DO UPDATE SET hand = EXCLUDED.hand, given = EXCLUDED.given`, uid(id), day, rain, given); err != nil {
			return mapErr(err)
		}
		return tx.fieldAgain(ctx, id)
	})
}

// Watered returns the water that orders gave a field on each day of its time
// zone in mm, and that open ones are to give.
func (s *Store) Watered(ctx context.Context, id, tz, from string) (map[string]float64, error) {
	rows, err := s.db.Query(ctx, `SELECT (coalesce(began_at, starts_at) AT TIME ZONE $2)::date::text, sum(coalesce(got, mm)) FROM waterings
		WHERE resource_id = $1::uuid AND (`+wateringOpen+` OR got > 0) AND coalesce(began_at, starts_at) >= ($3::text::date::timestamp AT TIME ZONE $2) GROUP BY 1`, uid(id), tz, from)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string]float64{}
	var day string
	var mm float64
	_, err = pgx.ForEachRow(rows, []any{&day, &mm}, func() error {
		out[day] = mm
		return nil
	})
	return out, err
}

// RainDays adds up what a rain gauge measured on each day of a time zone, in
// mm. kind is how it counts; see farm.RainKinds.
func (s *Store) RainDays(ctx context.Context, station, stream, kind, tz string, from, to time.Time) (map[string]float64, error) {
	sum := map[string]string{
		farm.RainAmount: `SELECT (ts AT TIME ZONE $3)::date::text, sum(num) FROM p GROUP BY 1`,
		// A counter that went down began again at nothing.
		farm.RainTotal: `SELECT (ts AT TIME ZONE $3)::date::text, coalesce(sum(CASE WHEN num >= before THEN num - before ELSE num END) FILTER (WHERE before IS NOT NULL), 0)
			FROM (SELECT ts, num, lag(num) OVER (ORDER BY ts) AS before FROM p) x GROUP BY 1`,
		// Several readings in an hour say the same thing again.
		farm.RainHour: `SELECT (h AT TIME ZONE $3)::date::text, sum(mm) FROM (SELECT date_trunc('hour', ts - interval '1 minute') AS h, max(num) AS mm FROM p GROUP BY 1) x GROUP BY 1`,
		farm.RainRate: `SELECT (h AT TIME ZONE $3)::date::text, sum(mm) FROM (SELECT date_trunc('hour', ts) AS h, avg(num) AS mm FROM p GROUP BY 1) x GROUP BY 1`,
	}[kind]
	most := "300"
	if kind == farm.RainTotal {
		most = "1e9"
	}
	rows, err := s.db.Query(ctx, `WITH p AS (SELECT ts, num FROM stream_points WHERE resource_id = $1::uuid AND stream = $2 AND ts > $4 AND ts <= $5 AND num BETWEEN 0 AND `+most+` AND `+notBad+`) `+sum,
		uid(station), stream, tz, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string]float64{}
	var day string
	var mm float64
	_, err = pgx.ForEachRow(rows, []any{&day, &mm}, func() error {
		out[day] = mm
		return nil
	})
	return out, err
}

// NumberDays returns the mean and the last value of some number streams on
// each day of a time zone.
func (s *Store) NumberDays(ctx context.Context, id string, streams []string, tz string, from, to time.Time) (mean, last map[string]map[string]float64, err error) {
	// The mean is that of hours, so that a sender that is faster at times does
	// not shift it.
	rows, err := s.db.Query(ctx, `SELECT (h AT TIME ZONE $3)::date::text, stream, avg(m), (array_agg(l ORDER BY h DESC))[1] FROM (
			SELECT date_trunc('hour', ts) AS h, stream, avg(num) AS m, (array_agg(num ORDER BY ts DESC))[1] AS l FROM stream_points
			WHERE resource_id = $1::uuid AND stream = ANY($2) AND ts > $4 AND ts <= $5 AND num <> 'NaN' AND `+notBad+` GROUP BY 1, 2) x GROUP BY 1, 2`,
		uid(id), streams, tz, from, to)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	mean, last = map[string]map[string]float64{}, map[string]map[string]float64{}
	var day, stream string
	var m, l float64
	_, err = pgx.ForEachRow(rows, []any{&day, &stream, &m, &l}, func() error {
		if mean[day] == nil {
			mean[day], last[day] = map[string]float64{}, map[string]float64{}
		}
		mean[day][stream], last[day][stream] = m, l
		return nil
	})
	return mean, last, err
}

// WaterCells returns the cells of the public weather that fields need whose
// water is counted.
func (s *Store) WaterCells(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT f.cell FROM fields f JOIN device_attributes a ON a.resource_id = f.resource_id
		WHERE a.scope = 'server' AND a.key = '`+farm.SetupKey+`'`+fieldEnabled+` AND a.value @> '{"water": {"enabled": true}}' AND f.cell <> '' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
