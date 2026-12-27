package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/signalperf"
)

// SignalStream is the stream name that shares go by for the log of a
// traffic signal, which is not kept as a stream.
const SignalStream = "signal_events"

// signalSettle is how far into an hour events still matter for the hour
// before: cycles that began in it end by then, but for a rare long one.
const signalSettle = 5 * time.Minute

// AddSignalEvents stores part of the log of a traffic signal and returns
// how many events were new. They count toward the daily quota like values.
func (s *Store) AddSignalEvents(ctx context.Context, d model.Resource, events []signalperf.Event, now time.Time) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	top, limit, err := s.pointsLimit(ctx, d.OwnerWorkspace)
	if err != nil {
		return 0, err
	}
	minutes := map[time.Time][]signalperf.Event{}
	hours := map[time.Time]bool{}
	last := events[0].Time
	for _, e := range events {
		m := e.Time.UTC().Truncate(time.Minute)
		minutes[m] = append(minutes[m], e)
		if e.Time.After(last) {
			last = e.Time
		}
	}
	added := 0
	err = s.InTx(ctx, func(tx *Store) error {
		// This row is locked until the end, so parts that come at the same
		// time wait for each other.
		if _, err := tx.db.Exec(ctx, `INSERT INTO signal_recorders (resource_id, last_at) VALUES ($1::uuid, $2)
			ON CONFLICT (resource_id) DO UPDATE SET last_at = greatest(signal_recorders.last_at, EXCLUDED.last_at)`, d.ID, last); err != nil {
			return err
		}
		times := make([]time.Time, 0, len(minutes))
		for m := range minutes {
			times = append(times, m)
		}
		slices.SortFunc(times, time.Time.Compare)
		for part := range slices.Chunk(times, 500) {
			rows, err := tx.db.Query(ctx, `SELECT minute, events FROM signal_events WHERE resource_id = $1::uuid AND minute = ANY($2)`, d.ID, part)
			if err != nil {
				return err
			}
			have := map[int64][]byte{}
			var at time.Time
			var b []byte
			if _, err := pgx.ForEachRow(rows, []any{&at, &b}, func() error { have[at.Unix()] = slices.Clone(b); return nil }); err != nil {
				return err
			}
			var changed []time.Time
			var data [][]byte
			for _, m := range part {
				all, n := signalperf.Pack(have[m.Unix()], m, minutes[m])
				if n == 0 {
					continue
				}
				added += n
				changed, data = append(changed, m), append(data, all)
				hour := m.Truncate(time.Hour)
				if hours[hour] = true; m.Sub(hour) < signalSettle {
					hours[hour.Add(-time.Hour)] = true
				}
			}
			if _, err := tx.db.Exec(ctx, `INSERT INTO signal_events (resource_id, minute, events)
				SELECT $1::uuid, * FROM unnest($2::timestamptz[], $3::bytea[])
				ON CONFLICT (resource_id, minute) DO UPDATE SET events = EXCLUDED.events`, d.ID, changed, data); err != nil {
				return err
			}
		}
		if added == 0 {
			return nil
		}
		if err := tx.markSignalHours(ctx, d.ID, hours, now); err != nil {
			return err
		}
		var used int64
		if err := tx.db.QueryRow(ctx, `INSERT INTO workspace_usage (workspace_id, day, points_in)
			VALUES ($1::uuid, (now() AT TIME ZONE 'utc')::date, $2)
			ON CONFLICT (workspace_id, day) DO UPDATE SET points_in = workspace_usage.points_in + EXCLUDED.points_in
			RETURNING points_in`, top, added).Scan(&used); err != nil {
			return err
		}
		if limit != nil && used > *limit {
			return &QuotaError{Msg: fmt.Sprintf("daily data quota reached (%d points)", *limit)}
		}
		return nil
	})
	if err != nil {
		return 0, mapErr(err)
	}
	return added, nil
}

func (s *Store) markSignalHours(ctx context.Context, id string, hours map[time.Time]bool, now time.Time) error {
	list := make([]time.Time, 0, len(hours))
	for h := range hours {
		list = append(list, h)
	}
	slices.SortFunc(list, time.Time.Compare)
	_, err := s.db.Exec(ctx, `INSERT INTO signal_hours (resource_id, hour, changed_at) SELECT $1::uuid, h, $3 FROM unnest($2::timestamptz[]) AS h
		ON CONFLICT (resource_id, hour) DO UPDATE SET changed_at = EXCLUDED.changed_at`, id, list, now)
	return err
}

// SignalEvents returns the log of a device from from up to to, in order.
func (s *Store) SignalEvents(ctx context.Context, id string, from, to time.Time) ([]signalperf.Event, error) {
	rows, err := s.db.Query(ctx, `SELECT minute, events FROM signal_events
		WHERE resource_id = $1::uuid AND minute > $2::timestamptz - interval '1 minute' AND minute < $3 ORDER BY minute`, uid(id), from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	var out []signalperf.Event
	var minute time.Time
	var b []byte
	_, err = pgx.ForEachRow(rows, []any{&minute, &b}, func() error {
		out = signalperf.Unpack(out, minute, b)
		return nil
	})
	out = slices.DeleteFunc(out, func(e signalperf.Event) bool { return e.Time.Before(from) || !e.Time.Before(to) })
	return out, err
}

// SignalSetup returns where the detectors of a signal are, as people set it.
func (s *Store) SignalSetup(ctx context.Context, id string) (signalperf.Setup, error) {
	var b json.RawMessage
	err := s.db.QueryRow(ctx, `SELECT value FROM device_attributes WHERE resource_id = $1::uuid AND scope = $2 AND key = $3`,
		uid(id), ScopeServer, signalperf.SetupKey).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return signalperf.Setup{}, nil
	} else if err != nil {
		return signalperf.Setup{}, err
	}
	setup, err := signalperf.ParseSetup(b)
	if err != nil {
		return setup, &InvalidError{Msg: err.Error()}
	}
	return setup, nil
}

// SignalHour is an hour of a signal's log that has to be worked out.
type SignalHour struct {
	DeviceID  string
	Hour      time.Time
	ChangedAt time.Time
}

// DueSignalHours returns hours that are over and changed since they were
// worked out, oldest first. One that is still changing waits.
// Of parts, it looks at the signals of one, so that servers can share them.
func (s *Store) DueSignalHours(ctx context.Context, now time.Time, part, parts, limit int) ([]SignalHour, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, hour, changed_at FROM signal_hours
		WHERE changed_at IS NOT NULL AND hour <= $1 AND changed_at <= $2
			AND get_byte(uuid_send(resource_id), 15) % $4 = $5 ORDER BY hour LIMIT $3`,
		now.Add(-time.Hour-signalSettle-time.Minute), now.Add(-20*time.Second), limit, parts, part)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SignalHour, error) {
		var h SignalHour
		return h, r.Scan(&h.DeviceID, &h.Hour, &h.ChangedAt)
	})
}

// SetSignalHour keeps the result of an hour, which is due again if its log
// changed in the meantime.
func (s *Store) SetSignalHour(ctx context.Context, h SignalHour, r signalperf.Report) error {
	phases, err := json.Marshal(r.Phases)
	if err != nil {
		return err
	}
	return s.InTx(ctx, func(tx *Store) error {
		_, err := tx.db.Exec(ctx, `UPDATE signal_hours SET recorded = $3, phases = $4,
			changed_at = CASE WHEN changed_at = $5 THEN NULL ELSE changed_at END
			WHERE resource_id = $1::uuid AND hour = $2`, h.DeviceID, h.Hour, r.Recorded, phases, h.ChangedAt)
		return err
	})
}

// Signal is a traffic signal that has a log, summed up over a period.
type Signal struct {
	Device   model.Resource
	LastAt   time.Time
	Recorded float64
	Phases   []signalperf.Phase
}

// Signals returns the signals in some workspaces, and those with some IDs,
// summed up over the hours that begin from from on.
func (s *Store) Signals(ctx context.Context, workspaces, ids []string, from time.Time) ([]Signal, error) {
	if workspaces == nil {
		workspaces = []string{}
	}
	if ids == nil {
		ids = []string{}
	}
	rows, err := s.db.Query(ctx, `
		SELECT r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at,
			c.last_at, coalesce(h.recorded, 0), coalesce(h.phases, '[]')
		FROM signal_recorders c JOIN resources r ON r.id = c.resource_id
		LEFT JOIN LATERAL (SELECT sum(recorded) AS recorded, jsonb_agg(phases) AS phases
			FROM signal_hours WHERE resource_id = c.resource_id AND hour >= $3) h ON true
		WHERE r.owner_workspace = ANY($1::uuid[]) OR r.id = ANY($2::uuid[])
		ORDER BY r.name, r.id`, workspaces, ids, from)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Signal, error) {
		var x Signal
		var b []byte
		var err error
		if x.Device, err = scanResource(rowPlus{r, []any{&x.LastAt, &x.Recorded, &b}}); err != nil {
			return x, err
		}
		var hours [][]signalperf.Phase
		if err := json.Unmarshal(b, &hours); err != nil {
			return x, err
		}
		sums := map[int]*signalperf.Phase{}
		for _, hour := range hours {
			for _, p := range hour {
				if sums[p.Phase] == nil {
					sums[p.Phase] = &signalperf.Phase{Phase: p.Phase}
				}
				sums[p.Phase].Add(p)
			}
		}
		x.Phases = []signalperf.Phase{}
		for _, p := range sums {
			x.Phases = append(x.Phases, *p)
		}
		slices.SortFunc(x.Phases, func(a, b signalperf.Phase) int { return a.Phase - b.Phase })
		return x, nil
	})
}

// PruneSignalEvents deletes logs that are older than some days, or none if
// days is 0. What was worked out from them stays in the device's streams.
func (s *Store) PruneSignalEvents(ctx context.Context, now time.Time, days int) error {
	if days <= 0 {
		return nil
	}
	before := now.AddDate(0, 0, -days)
	for {
		tag, err := s.db.Exec(ctx, `DELETE FROM signal_events WHERE (resource_id, minute) IN
			(SELECT resource_id, minute FROM signal_events WHERE minute < $1 LIMIT 5000)`, before)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < 5000 {
			break
		}
	}
	_, err := s.db.Exec(ctx, `DELETE FROM signal_hours WHERE hour < $1`, before)
	return err
}
