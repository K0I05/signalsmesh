package store

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// What reports on data delivery and uptime are made from: when each device
// sent something, which streams it sends itself, and what came late.

// lateFrom is the least delay that is remembered. Nearly everything arrives
// sooner, so what is remembered stays small.
const lateFrom = time.Minute

type sentStream struct{ resource, stream string }

// sentCache holds the streams that are known to be in sent_streams, so that
// they are written once and not with every message.
type sentCache struct {
	mu    sync.RWMutex
	known map[sentStream]bool
}

func (c *sentCache) unknown(group []*write) []sentStream {
	if c != nil {
		c.mu.RLock()
		defer c.mu.RUnlock()
	}
	found := map[sentStream]bool{}
	for _, w := range group {
		if w.top == "" {
			continue // worked out by the server
		}
		for _, sm := range w.samples {
			for stream := range sm.Values {
				if k := (sentStream{w.resource, stream}); c == nil || !c.known[k] {
					found[k] = true
				}
			}
		}
	}
	out := make([]sentStream, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	// One order everywhere, so that transactions rarely deadlock.
	slices.SortFunc(out, func(a, b sentStream) int {
		return cmp.Or(cmp.Compare(a.resource, b.resource), cmp.Compare(a.stream, b.stream))
	})
	return out
}

// saved notes the streams of writes whose transaction has ended well.
func (c *sentCache) saved(group []*write) {
	if c == nil {
		return
	}
	var fresh []sentStream
	for _, w := range group {
		if w.err == nil {
			fresh = append(fresh, c.unknown([]*write{w})...)
		}
	}
	if len(fresh) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range fresh {
		c.known[k] = true
	}
}

// queueDelivery adds the statements that note new streams and late samples.
// They go before those that store the samples: one that is already there was
// only sent again, and says nothing about when it came first.
func (s *Store) queueDelivery(batch *pgx.Batch, writes []*write, now time.Time) {
	if fresh := s.sent.unknown(writes); len(fresh) > 0 {
		var resources, streams []string
		for _, k := range fresh {
			resources, streams = append(resources, k.resource), append(streams, k.stream)
		}
		batch.Queue(`INSERT INTO sent_streams (resource_id, stream) SELECT * FROM unnest($1::uuid[], $2::text[]) ON CONFLICT DO NOTHING`, resources, streams)
	}
	type late struct {
		resource, stream string
		ts               time.Time
	}
	var all []late
	for _, w := range writes {
		if w.top == "" {
			continue
		}
		for _, sm := range w.samples {
			if now.Sub(sm.TS) > lateFrom && len(sm.Values) > 0 {
				all = append(all, late{w.resource, sortedKeys(sm.Values)[0], sm.TS})
			}
		}
	}
	if len(all) == 0 {
		return
	}
	slices.SortFunc(all, func(a, b late) int { return cmp.Or(cmp.Compare(a.resource, b.resource), a.ts.Compare(b.ts)) })
	var resources, streams []string
	var times []time.Time
	from, to := all[0].ts, all[0].ts
	for _, l := range all {
		resources, streams, times = append(resources, l.resource), append(streams, l.stream), append(times, l.ts)
		if l.ts.Before(from) {
			from = l.ts
		}
		if l.ts.After(to) {
			to = l.ts
		}
	}
	// The bounds let Postgres skip the chunks of other days.
	batch.Queue(`INSERT INTO late_samples (resource_id, ts, arrived_at)
		SELECT n.resource, n.ts, $4 FROM unnest($1::uuid[], $2::text[], $3::timestamptz[]) AS n(resource, stream, ts)
		WHERE NOT EXISTS (SELECT 1 FROM stream_points p
			WHERE p.resource_id = n.resource AND p.stream = n.stream AND p.ts = n.ts AND p.ts BETWEEN $5 AND $6)
		ON CONFLICT DO NOTHING`, resources, streams, times, now, from, to)
}

// LateSince is from when on late samples are remembered.
func (s *Store) LateSince(ctx context.Context) (time.Time, error) {
	var t time.Time
	err := s.db.QueryRow(ctx, `SELECT applied_at FROM schema_migrations WHERE name = '0024_delivery.sql'`).Scan(&t)
	return t, mapErr(err)
}

// SentStreams returns the streams that a device sends itself. It is nil when
// that is not known, for one that has sent nothing since it is remembered.
func (s *Store) SentStreams(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT stream FROM sent_streams WHERE resource_id = $1::uuid ORDER BY stream`, uid(id))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if len(out) == 0 {
		return nil, err
	}
	return out, err
}

// SampleTimes returns the times in [from, to) at which any of the streams has
// a value, each once and oldest first. No streams means all of them.
func (s *Store) SampleTimes(ctx context.Context, id string, streams []string, from, to time.Time) ([]time.Time, error) {
	if len(streams) == 0 {
		streams = nil
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ts FROM stream_points
		WHERE resource_id = $1::uuid AND ($2::text[] IS NULL OR stream = ANY($2)) AND ts >= $3 AND ts < $4 ORDER BY ts`, uid(id), streams, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[time.Time])
}

// BusiestStream returns the one of the streams with the most values in
// [from, to), empty if none has any.
func (s *Store) BusiestStream(ctx context.Context, id string, streams []string, from, to time.Time) (string, error) {
	if len(streams) == 0 {
		streams = nil
	}
	var stream string
	err := s.db.QueryRow(ctx, `SELECT stream FROM stream_points
		WHERE resource_id = $1::uuid AND ($2::text[] IS NULL OR stream = ANY($2)) AND ts >= $3 AND ts < $4
		GROUP BY stream ORDER BY count(*) DESC, stream LIMIT 1`, uid(id), streams, from, to).Scan(&stream)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return stream, err
}

// LateSamples returns when samples of [from, to) arrived, by Unix
// microseconds of their time, for those that were late.
func (s *Store) LateSamples(ctx context.Context, id string, from, to time.Time) (map[int64]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT ts, arrived_at FROM late_samples WHERE resource_id = $1::uuid AND ts >= $2 AND ts < $3`, uid(id), from, to)
	if err != nil {
		return nil, err
	}
	out := map[int64]time.Time{}
	var ts, at time.Time
	_, err = pgx.ForEachRow(rows, []any{&ts, &at}, func() error { out[ts.UnixMicro()] = at; return nil })
	return out, err
}

// EachReading calls fn for every value of the streams in [from, to), in no
// order. bad: a quality check or a person marked it so. nil means all streams.
func (s *Store) EachReading(ctx context.Context, id string, streams []string, from, to time.Time, fn func(stream string, ts time.Time, bad bool)) error {
	rows, err := s.db.Query(ctx, `SELECT stream, ts, mark IS NOT DISTINCT FROM 2 FROM stream_points
		WHERE resource_id = $1::uuid AND ($2::text[] IS NULL OR stream = ANY($2)) AND ts >= $3 AND ts < $4`, uid(id), streams, from, to)
	if err != nil {
		return err
	}
	var stream string
	var ts time.Time
	var bad bool
	_, err = pgx.ForEachRow(rows, []any{&stream, &ts, &bad}, func() error { fn(stream, ts, bad); return nil })
	return err
}

// FirstReadings returns when each of the streams had its first value, for
// those that have any.
func (s *Store) FirstReadings(ctx context.Context, id string, streams []string) (map[string]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT n.stream, p.ts FROM unnest($2::text[]) AS n(stream), LATERAL (
		SELECT ts FROM stream_points WHERE resource_id = $1::uuid AND stream = n.stream ORDER BY ts LIMIT 1) p`, uid(id), streams)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	var stream string
	var ts time.Time
	_, err = pgx.ForEachRow(rows, []any{&stream, &ts}, func() error { out[stream] = ts; return nil })
	return out, err
}

// LastTimes returns the times, oldest first, of the last n values before a
// time of the one of the streams that has the most of them.
func (s *Store) LastTimes(ctx context.Context, id string, streams []string, before time.Time, n int) ([]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT n.stream, p.ts FROM unnest($2::text[]) AS n(stream), LATERAL (
		SELECT ts FROM stream_points WHERE resource_id = $1::uuid AND stream = n.stream AND ts < $3 ORDER BY ts DESC LIMIT $4) p
		ORDER BY n.stream, p.ts`, uid(id), streams, before, n)
	if err != nil {
		return nil, err
	}
	all := map[string][]time.Time{}
	var stream string
	var ts time.Time
	if _, err := pgx.ForEachRow(rows, []any{&stream, &ts}, func() error { all[stream] = append(all[stream], ts); return nil }); err != nil {
		return nil, err
	}
	var most []time.Time
	for _, times := range all {
		if len(times) > len(most) {
			most = times
		}
	}
	return most, nil
}
