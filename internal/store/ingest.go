package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/K0I05/signalsmesh/internal/ingest"
)

// Samples are saved in groups. A transaction per message would spend most of
// its time waiting: for the disk, and for the row that counts its tenant's
// daily use, which only one transaction can change at a time. So messages
// that arrive while the database is busy are saved together by the next
// transaction. Nothing waits on purpose, so a quiet server saves each message
// at once, and every sender still hears back only after its data is stored.

const (
	ingestWriters = 4                // transactions at the same time
	groupWrites   = 500              // most messages in one transaction
	groupValues   = 5000             // most values in one statement
	largeWrite    = 1000             // uploads with more values get a transaction of their own
	groupTimeout  = 20 * time.Second // for one transaction
)

// errClosed reports a write to a store that is shutting down.
var errClosed = errors.New("the server is shutting down")

// write is the samples of one resource, saved whole or not at all.
type write struct {
	resource string
	samples  []ingest.Sample
	trail    Trail
	work     Work // refused with ErrTaken once another server has taken it over
	// Device data counts toward the daily use of the top-level workspace
	// top; limit is its quota. Results the server works out have no top.
	top    string
	limit  *int64
	points int

	ctx  context.Context
	done chan error
	err  error // set by the transaction that saves it
}

type ingester struct {
	queue chan *write
	stop  chan struct{}
	done  chan struct{} // receives once per writer that has ended
	n     int
}

func (s *Store) startIngest() {
	// Leave connections for everything else when the pool is small.
	n := min(ingestWriters, max(1, int(s.pool.Config().MaxConns-2)/2))
	s.ingest = &ingester{queue: make(chan *write, groupWrites), stop: make(chan struct{}), done: make(chan struct{}, n), n: n}
	for range n {
		go s.saveGroups()
	}
}

func (s *Store) stopIngest() {
	if s.ingest == nil {
		return
	}
	close(s.ingest.stop)
	for range s.ingest.n {
		<-s.ingest.done
	}
}

// store saves one write and returns when it is stored or refused.
func (s *Store) store(ctx context.Context, w *write) error {
	if s.ingest == nil || w.points > largeWrite {
		s.save(ctx, []*write{w})
		return w.err
	}
	w.ctx, w.done = ctx, make(chan error, 1)
	select {
	case s.ingest.queue <- w:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ingest.stop:
		return errClosed
	}
	select {
	case err := <-w.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ingest.stop:
		// A writer may still be finishing it.
		select {
		case err := <-w.done:
			return err
		case <-time.After(time.Second):
			return errClosed
		}
	}
}

func (s *Store) saveGroups() {
	defer func() { s.ingest.done <- struct{}{} }()
	for {
		var group []*write
		values := 0
		add := func(w *write) {
			if err := w.ctx.Err(); err != nil {
				w.done <- err // its sender has given up
				return
			}
			group = append(group, w)
			values += w.points
		}
		select {
		case <-s.ingest.stop:
			return
		case w := <-s.ingest.queue:
			add(w)
		}
	fill:
		for len(group) < groupWrites && values < groupValues {
			select {
			case w := <-s.ingest.queue:
				add(w)
			default:
				break fill
			}
		}
		if len(group) == 0 {
			continue
		}
		s.save(context.Background(), group)
		for _, w := range group {
			w.done <- w.err
		}
	}
}

// errOverQuota means that other transactions used up a quota while a group
// was being saved, so the group must be worked out again, this time holding
// the tenants' rows of today from the start.
var errOverQuota = errors.New("quota passed while saving")

// save stores a group in one transaction and sets each write's err. When the
// database refuses the group, because a device was just deleted for example,
// it is halved until only the writes at fault are left out.
func (s *Store) save(ctx context.Context, group []*write) {
	var err error
	lock := false
	for range 5 {
		tctx, cancel := context.WithTimeout(ctx, groupTimeout)
		err = pgx.BeginFunc(tctx, s.db, func(tx pgx.Tx) error { return s.saveGroup(tctx, tx, group, lock) })
		cancel()
		if err == nil {
			s.sent.saved(group)
			return
		}
		var pg *pgconn.PgError
		// Classes 08, 53 and 57 are about the server, not about the data.
		refused := errors.As(err, &pg) && !slices.Contains([]string{"08", "53", "57"}, pg.Code[:2])
		if errors.Is(err, errOverQuota) {
			lock = true // others keep using the quota up: wait for them instead
			continue
		}
		if refused && pg.Code == "40P01" { // deadlock
			continue
		}
		if refused && len(group) > 1 {
			half := len(group) / 2
			s.save(ctx, group[:half])
			s.save(ctx, group[half:])
			return
		}
		break
	}
	for _, w := range group {
		w.err = err
	}
}

func (s *Store) saveGroup(ctx context.Context, tx pgx.Tx, group []*write, lock bool) error {
	held, err := ofWorkHeld(ctx, tx, group)
	if err != nil || len(held) == 0 {
		return err
	}
	accepted, use, err := withinQuota(ctx, tx, held, lock)
	if err != nil || len(accepted) == 0 {
		return err
	}
	batch := &pgx.Batch{}
	s.queueDelivery(batch, accepted, time.Now())
	queueSamples(batch, accepted)
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	// Last, because this locks the tenants' rows until the transaction ends.
	return meter(ctx, tx, accepted, use)
}

// ofWorkHeld returns the writes whose work is still this server's, and marks
// the others as refused. The work stays this server's until tx ends.
func ofWorkHeld(ctx context.Context, tx pgx.Tx, group []*write) ([]*write, error) {
	var works []Work
	for _, w := range group {
		w.err = nil
		if w.work.Kind != "" && !slices.Contains(works, w.work) {
			works = append(works, w.work)
		}
	}
	if len(works) == 0 {
		return group, nil
	}
	kinds, ids, epochs := workColumns(works)
	rows, err := tx.Query(ctx, `SELECT w.epoch FROM engine_work w JOIN unnest($1::text[], $2::text[], $3::bigint[]) AS x(kind, id, epoch)
		ON w.kind = x.kind AND w.id = x.id AND w.epoch = x.epoch FOR SHARE OF w`, kinds, ids, epochs)
	if err != nil {
		return nil, err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(held) == len(works) {
		return group, nil
	}
	out := make([]*write, 0, len(group))
	for _, w := range group {
		if w.work.Kind != "" && !slices.Contains(held, w.work.Epoch) {
			w.err = ErrTaken
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

// withinQuota returns the writes that fit their tenant's daily quota, with
// the points they add for each tenant, and marks the others as refused. With
// lock, it first locks today's row of every tenant in the group, so that no
// other transaction can use the quota up before this one ends.
func withinQuota(ctx context.Context, tx pgx.Tx, group []*write, lock bool) ([]*write, map[string]int64, error) {
	var limited, tops []string
	for _, w := range group {
		if w.limit != nil && !slices.Contains(limited, w.top) {
			limited = append(limited, w.top)
		}
		if w.top != "" && !slices.Contains(tops, w.top) {
			tops = append(tops, w.top)
		}
	}
	if lock && len(limited) > 0 {
		// Every tenant of the group, in the order meter locks them, so that
		// the locks taken here and there cannot wait on each other.
		slices.Sort(tops)
		if _, err := tx.Exec(ctx, `INSERT INTO workspace_usage (workspace_id, day, points_in)
			SELECT t, (now() AT TIME ZONE 'utc')::date, 0 FROM unnest($1::uuid[]) AS t
			ON CONFLICT (workspace_id, day) DO NOTHING`, tops); err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM workspace_usage
			WHERE workspace_id = ANY($1::uuid[]) AND day = (now() AT TIME ZONE 'utc')::date
			ORDER BY workspace_id FOR UPDATE`, tops); err != nil {
			return nil, nil, err
		}
	}
	used := map[string]int64{}
	if len(limited) > 0 {
		rows, err := tx.Query(ctx, `SELECT workspace_id::text, points_in FROM workspace_usage
			WHERE workspace_id = ANY($1::uuid[]) AND day = (now() AT TIME ZONE 'utc')::date`, limited)
		if err != nil {
			return nil, nil, err
		}
		var top string
		var n int64
		if _, err := pgx.ForEachRow(rows, []any{&top, &n}, func() error { used[top] = n; return nil }); err != nil {
			return nil, nil, err
		}
	}
	use := map[string]int64{}
	accepted := make([]*write, 0, len(group))
	for _, w := range group {
		if n := int64(w.points); w.top != "" {
			if w.limit != nil && used[w.top]+n > *w.limit {
				w.err = &QuotaError{Msg: fmt.Sprintf("daily data quota reached (%d points)", *w.limit)}
				continue
			}
			used[w.top] += n
			use[w.top] += n
		}
		accepted = append(accepted, w)
	}
	return accepted, use, nil
}

// meter adds the points to each tenant's use of today. It fails with
// errOverQuota if that passes a limit after all.
func meter(ctx context.Context, tx pgx.Tx, accepted []*write, use map[string]int64) error {
	if len(use) == 0 {
		return nil
	}
	limits := map[string]int64{}
	for _, w := range accepted {
		if w.limit != nil {
			limits[w.top] = *w.limit
		}
	}
	tops := make([]string, 0, len(use))
	for top := range use {
		tops = append(tops, top)
	}
	slices.Sort(tops) // every transaction locks the rows in the same order
	points := make([]int64, len(tops))
	for i, top := range tops {
		points[i] = use[top]
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO workspace_usage (workspace_id, day, points_in)
		SELECT u.top, (now() AT TIME ZONE 'utc')::date, u.n FROM unnest($1::uuid[], $2::bigint[]) AS u(top, n)
		ON CONFLICT (workspace_id, day) DO UPDATE SET points_in = workspace_usage.points_in + EXCLUDED.points_in
		RETURNING workspace_id::text, points_in`, tops, points)
	if err != nil {
		return err
	}
	var top string
	var total int64
	over := false
	if _, err := pgx.ForEachRow(rows, []any{&top, &total}, func() error {
		if limit, ok := limits[top]; ok && total > limit {
			over = true
		}
		return nil
	}); err != nil {
		return err
	}
	if over {
		return errOverQuota
	}
	return nil
}

// value is one row of stream_points.
type value struct {
	resource, stream string
	ts               time.Time
	num              *float64
	txt              *string
	seq              int // which sample it belongs to
	trail            string
	backfill         bool
}

type valueKey struct {
	resource, stream string
	micros           int64 // what Postgres keeps of the time
}

func byKey(a, b value) int {
	return cmp.Or(strings.Compare(a.resource, b.resource), strings.Compare(a.stream, b.stream), a.ts.Compare(b.ts))
}

// queueSamples adds the statements that store the writes. Rows are written
// in one order everywhere, so that transactions rarely deadlock.
func queueSamples(batch *pgx.Batch, writes []*write) {
	type streamKey struct{ resource, stream string }
	latest := map[streamKey]value{}
	var set []value
	seen := map[valueKey]bool{}
	flush := func() {
		if len(set) > 0 {
			queueValues(batch, set)
			set = nil
			clear(seen)
		}
	}
	seq := 0
	for _, w := range writes {
		trail := "{" + strings.Join(w.trail.IDs, ",") + "}" // IDs are UUIDs, nothing to quote
		for _, sm := range w.samples {
			// One statement cannot write a row twice, and what changed is
			// worked out against the value before.
			full := len(set) >= groupValues
			for stream := range sm.Values {
				full = full || seen[valueKey{w.resource, stream, sm.TS.UnixMicro()}]
			}
			if full {
				flush()
			}
			seq++
			for _, stream := range sortedKeys(sm.Values) {
				num, txt := splitValue(sm.Values[stream])
				v := value{w.resource, stream, sm.TS, num, txt, seq, trail, w.trail.Backfill}
				set = append(set, v)
				seen[valueKey{w.resource, stream, sm.TS.UnixMicro()}] = true
				k := streamKey{w.resource, stream}
				if old, ok := latest[k]; !ok || !sm.TS.Before(old.ts) {
					latest[k] = v
				}
			}
		}
	}
	flush()
	last := make([]value, 0, len(latest))
	for _, v := range latest {
		last = append(last, v)
	}
	c := columnsOf(last)
	// A value from a clock that ran ahead does not hold up what comes after.
	batch.Queue(`INSERT INTO stream_latest (resource_id, stream, ts, num, txt)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::timestamptz[], $4::float8[], $5::text[])
		ON CONFLICT (resource_id, stream) DO UPDATE SET ts = EXCLUDED.ts, num = EXCLUDED.num, txt = EXCLUDED.txt
		WHERE stream_latest.ts <= EXCLUDED.ts OR stream_latest.ts > now() + interval '5 minutes'`, c.resources, c.streams, c.times, c.nums, c.txts)
}

// anyProcessor is true while something would read the queue. Being
// uncorrelated, it is checked once per statement, before any other work.
const anyProcessor = `(SELECT EXISTS (SELECT 1 FROM calculations WHERE enabled) OR EXISTS (SELECT 1 FROM automations WHERE enabled))`

// queueValues writes values that are all different rows. First it puts those
// that differ from what is stored on the processing queue, one entry per
// sample. Values written again unchanged (a flow recomputing a window, a
// device sending twice) are not processed twice.
func queueValues(batch *pgx.Batch, vals []value) {
	c := columnsOf(vals)
	// The bounds let Postgres skip the chunks of other days.
	batch.Queue(`INSERT INTO data_queue (resource_id, kind, ts, vals, trail, backfill)
		SELECT n.resource, 'data', n.ts,
			jsonb_object_agg(n.stream, CASE WHEN n.num IS NOT NULL THEN to_jsonb(n.num) ELSE to_jsonb(n.txt) END), n.trail::text[], n.backfill
		FROM unnest($1::uuid[], $2::text[], $3::timestamptz[], $4::float8[], $5::text[], $6::int[], $7::text[], $8::bool[])
			AS n(resource, stream, ts, num, txt, seq, trail, backfill)
		LEFT JOIN LATERAL (SELECT ts, num, txt FROM stream_points
			WHERE resource_id = n.resource AND stream = n.stream AND ts = n.ts AND ts BETWEEN $9 AND $10 LIMIT 1) p ON true
		WHERE `+anyProcessor+` AND (p.ts IS NULL OR p.num IS DISTINCT FROM n.num OR p.txt IS DISTINCT FROM n.txt)
		GROUP BY n.seq, n.resource, n.ts, n.trail, n.backfill ORDER BY n.seq`,
		c.resources, c.streams, c.times, c.nums, c.txts, c.seqs, c.trails, c.backfills, c.from, c.to)
	batch.Queue(`INSERT INTO stream_points (resource_id, stream, ts, num, txt)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::timestamptz[], $4::float8[], $5::text[])
		ON CONFLICT (resource_id, stream, ts) DO UPDATE SET num = EXCLUDED.num, txt = EXCLUDED.txt`,
		c.resources, c.streams, c.times, c.nums, c.txts)
}

// columns is values as one array per column.
type columns struct {
	resources, streams, trails []string
	times                      []time.Time
	nums                       []*float64
	txts                       []*string
	seqs                       []int32
	backfills                  []bool
	from, to                   time.Time
}

func columnsOf(vals []value) columns {
	slices.SortFunc(vals, byKey)
	var c columns
	for i, v := range vals {
		c.resources = append(c.resources, v.resource)
		c.streams = append(c.streams, v.stream)
		c.trails = append(c.trails, v.trail)
		c.times = append(c.times, v.ts)
		c.nums = append(c.nums, v.num)
		c.txts = append(c.txts, v.txt)
		c.seqs = append(c.seqs, int32(v.seq))
		c.backfills = append(c.backfills, v.backfill)
		if i == 0 || v.ts.Before(c.from) {
			c.from = v.ts
		}
		if i == 0 || v.ts.After(c.to) {
			c.to = v.ts
		}
	}
	return c
}

// ResourceValues is values of one resource at one time.
type ResourceValues struct {
	ResourceID string
	TS         time.Time
	Values     map[string]any
}

// WriteMany stores results for many resources, some hundreds in each
// transaction.
func (s *Store) WriteMany(ctx context.Context, results []ResourceValues) error {
	for part := range slices.Chunk(results, groupWrites) {
		group := make([]*write, len(part))
		for i, r := range part {
			group[i] = &write{resource: r.ResourceID, samples: []ingest.Sample{{TS: r.TS, Values: r.Values}}, trail: trailOf(ctx), work: workOf(ctx), points: len(r.Values)}
		}
		s.save(ctx, group)
		var failed error
		for _, w := range group {
			if w.err != nil {
				failed = w.err
			} else {
				s.touch(ChangeData, w.resource)
			}
		}
		if failed != nil {
			return failed
		}
	}
	return nil
}
