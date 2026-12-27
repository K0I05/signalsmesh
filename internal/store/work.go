package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// How servers share the engine's work. A server joins, which gives it an id,
// and then takes work (see Work) that is due and that no other server has.
// Work of a server that is gone is free to take. Being given up is safe even
// for a server that only hung for a while: taking work gives it a new epoch,
// and every write that belongs to the work checks the epoch in its own
// transaction, so a write either comes before the work was taken over or is
// refused with ErrTaken.

// ErrTaken reports that another server took the work over.
var ErrTaken = errors.New("another server took this over")

const (
	// ServerTimeout is how long a server may be silent before the others
	// take its work over although its connection is open.
	ServerTimeout = 15 * time.Second
	// serverGone is how old the last sign of life must be before a server
	// without its session lock counts as gone.
	serverGone = 3 * time.Second

	// engineLockKey is the advisory lock that made one server the leader in
	// versions before the work was shared. A server holds it shared, so that
	// during an upgrade an old leader and new servers never work together.
	engineLockKey = 0x5349474e414c53 // "SIGNALS"
	// serverLockClass, with the id of a server, is held as long as its process lives.
	serverLockClass = 0x534d5356 // "SMSV"
)

// Member is a server that takes part. It holds a database connection.
type Member struct {
	ID   int64
	conn *pgxpool.Conn
}

// Join makes this server take part. It returns nil when an older version
// still does the work alone.
func (s *Store) Join(ctx context.Context, name, version string) (*Member, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	m := &Member{conn: conn}
	var free bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock_shared($1)`, engineLockKey).Scan(&free); err != nil || !free {
		conn.Release()
		return nil, err
	}
	// The lock is taken before anyone can see the row.
	err = conn.QueryRow(ctx, `WITH n AS (INSERT INTO engine_servers (name, version) VALUES ($1, $2) RETURNING id)
		SELECT id FROM n WHERE pg_try_advisory_lock($3::int, id::int)`, name, version, serverLockClass).Scan(&m.ID)
	if err != nil {
		m.drop()
		return nil, err
	}
	return m, nil
}

// Alive tells the others that this server is there. ErrTaken means that they
// gave it up, and that it must join again.
func (m *Member) Alive(ctx context.Context, now func() time.Time) (ahead time.Duration, err error) {
	var db time.Time
	before := now()
	if err := m.conn.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&db); err != nil {
		return 0, err
	}
	ahead = before.Add(now().Sub(before) / 2).Sub(db)
	tag, err := m.conn.Exec(ctx, `UPDATE engine_servers SET seen_at = now(), clock_ahead = $2 WHERE id = $1`, m.ID, ahead.Seconds())
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrTaken
	}
	return ahead, err
}

// Leave gives everything this server has back to the others at once.
func (m *Member) Leave(ctx context.Context) {
	_, _ = m.conn.Exec(ctx, `DELETE FROM engine_servers WHERE id = $1`, m.ID)
	m.drop()
}

// drop closes the connection, which frees its locks, instead of returning it.
func (m *Member) drop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = m.conn.Hijack().Close(ctx)
}

// DropGoneServers forgets the servers that ended or hang, and lets their
// automation runs go on elsewhere. It returns how many are left.
func (s *Store) DropGoneServers(ctx context.Context, now time.Time) (left int, gone []string, err error) {
	rows, err := s.db.Query(ctx, `DELETE FROM engine_servers s WHERE seen_at < now() - $1::interval
			OR seen_at < now() - $2::interval AND NOT EXISTS (SELECT 1 FROM pg_locks l
				WHERE l.locktype = 'advisory' AND l.classid = $3::int::oid AND l.objid = s.id::int::oid AND l.objsubid = 2 AND l.granted
					AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database()))
		RETURNING name`, ServerTimeout.String(), serverGone.String(), serverLockClass)
	if err != nil {
		return 0, nil, err
	}
	if gone, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return 0, nil, err
	}
	if _, err := s.db.Exec(ctx, `UPDATE automation_runs SET next_at = $1, server = NULL WHERE id IN (
			SELECT id FROM automation_runs r WHERE status = 'running' AND server IS NOT NULL
				AND NOT EXISTS (SELECT 1 FROM engine_servers s WHERE s.id = r.server) FOR UPDATE SKIP LOCKED)`, now); err != nil {
		return 0, gone, err
	}
	err = s.db.QueryRow(ctx, `SELECT count(*) FROM engine_servers`).Scan(&left)
	return left, gone, err
}

// ServerInfo is a server that takes part.
type ServerInfo struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Version    string    `json:"version"`
	ClockAhead float64   `json:"clockAhead"` // seconds, against the database
	StartedAt  time.Time `json:"startedAt"`
	SeenAt     time.Time `json:"seenAt"`
	Work       int       `json:"work"` // what it is doing now: flows, rules, jobs and parts of the queue
	Runs       int       `json:"runs"` // automation runs it is carrying out
}

// Servers lists the servers that take part.
func (s *Store) Servers(ctx context.Context) ([]ServerInfo, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, version, clock_ahead, started_at, seen_at,
		(SELECT count(*) FROM engine_work w WHERE w.server = s.id),
		(SELECT count(*) FROM automation_runs r WHERE r.server = s.id AND r.status = 'running') FROM engine_servers s ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ServerInfo, error) {
		var x ServerInfo
		return x, r.Scan(&x.ID, &x.Name, &x.Version, &x.ClockAhead, &x.StartedAt, &x.SeenAt, &x.Work, &x.Runs)
	})
}

// ---- Work ----

// Kinds of work.
const (
	WorkFlow  = "flow"  // by flow ID
	WorkRule  = "rule"  // by alarm rule ID
	WorkQueue = "queue" // by bucket of data_queue
	WorkJob   = "job"   // by name
)

// Work is something this server has taken.
type Work struct {
	Kind      string
	ID        string
	Epoch     int64
	PartialAt *time.Time
}

type workKey struct{}

// WithWork marks writes made with ctx as part of w. They fail with ErrTaken
// once another server has taken w over.
func WithWork(ctx context.Context, w Work) context.Context {
	return context.WithValue(ctx, workKey{}, w)
}

func workOf(ctx context.Context) Work {
	w, _ := ctx.Value(workKey{}).(Work)
	return w
}

// holds checks inside a transaction that the work of ctx, if any, is still
// this server's, and keeps it so until the transaction ends.
func holds(ctx context.Context, tx dbtx) error {
	w := workOf(ctx)
	if w.Kind == "" {
		return nil
	}
	var n int
	err := tx.QueryRow(ctx, `SELECT 1 FROM engine_work WHERE kind = $1 AND id = $2 AND epoch = $3 FOR SHARE`, w.Kind, w.ID, w.Epoch).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTaken
	}
	return err
}

// freeWork is true for work w that no server has.
const freeWork = `(w.server IS NULL OR NOT EXISTS (SELECT 1 FROM engine_servers s WHERE s.id = w.server))`

func collectWork(rows pgx.Rows, err error) ([]Work, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Work, error) {
		var w Work
		return w, r.Scan(&w.Kind, &w.ID, &w.Epoch, &w.PartialAt)
	})
}

const takeWork = ` UPDATE engine_work w SET server = $1, epoch = nextval('engine_epoch') FROM due
	WHERE w.kind = due.kind AND w.id = due.id RETURNING w.kind, w.id, w.epoch, w.partial_at`

// SyncWork makes work of what was added since the last time, due at once,
// and drops what is gone or switched off.
func (s *Store) SyncWork(ctx context.Context, now time.Time, jobs []string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO engine_work AS w (kind, id, due_at)
		SELECT n.kind, n.id, $1 FROM (
			SELECT 'flow' AS kind, id::text FROM flows WHERE enabled
			UNION ALL SELECT 'rule', id::text FROM alarm_rules WHERE enabled
			UNION ALL SELECT 'job', unnest($2::text[])) n
		WHERE NOT EXISTS (SELECT 1 FROM engine_work w WHERE w.kind = n.kind AND w.id = n.id)
		ON CONFLICT DO NOTHING`, now, jobs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `DELETE FROM engine_work WHERE (kind, id) IN (SELECT kind, id FROM engine_work w WHERE `+freeWork+` AND (
			w.kind = 'flow' AND NOT EXISTS (SELECT 1 FROM flows f WHERE f.enabled AND f.id::text = w.id)
			OR w.kind = 'rule' AND NOT EXISTS (SELECT 1 FROM alarm_rules r WHERE r.enabled AND r.id::text = w.id))
		FOR UPDATE SKIP LOCKED)`)
	return err
}

// TakeWork takes up to limit pieces of a kind that are due, longest due first.
func (s *Store) TakeWork(ctx context.Context, server int64, kind string, now time.Time, limit int) ([]Work, error) {
	return collectWork(s.db.Query(ctx, `WITH due AS (SELECT kind, id FROM engine_work w WHERE kind = $2 AND due_at <= $3 AND `+freeWork+`
		ORDER BY due_at LIMIT $4 FOR UPDATE SKIP LOCKED)`+takeWork, server, kind, now, limit))
}

// TakeOne takes one piece of work whether or not it is due. It returns
// ErrTaken when another server has it.
func (s *Store) TakeOne(ctx context.Context, server int64, kind, id string, now time.Time) (Work, error) {
	// It may be new, or switched off.
	if _, err := s.db.Exec(ctx, `INSERT INTO engine_work (kind, id, due_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, kind, id, now); err != nil {
		return Work{}, err
	}
	ws, err := collectWork(s.db.Query(ctx, `WITH due AS (SELECT kind, id FROM engine_work w WHERE kind = $2 AND id = $3 AND `+freeWork+`
		FOR UPDATE SKIP LOCKED)`+takeWork, server, kind, id))
	if err != nil {
		return Work{}, err
	}
	if len(ws) == 0 {
		return Work{}, ErrTaken
	}
	return ws[0], nil
}

// TakeBuckets takes up to limit buckets of the queue that have changes
// waiting. Live changes go before backfills, and older before newer ones.
func (s *Store) TakeBuckets(ctx context.Context, server int64, limit int) ([]Work, error) {
	return collectWork(s.db.Query(ctx, `WITH due AS (SELECT w.kind, w.id FROM engine_work w
		CROSS JOIN LATERAL (SELECT q.backfill, q.id FROM data_queue q WHERE q.bucket = w.id::smallint ORDER BY q.backfill, q.id LIMIT 1) q
		WHERE w.kind = 'queue' AND `+freeWork+` ORDER BY q.backfill, q.id LIMIT $2 FOR UPDATE OF w SKIP LOCKED)`+takeWork, server, limit))
}

// FinishWork gives work back, due again at the time given. Work that was
// taken over meanwhile is left alone.
func (s *Store) FinishWork(ctx context.Context, due time.Time, ws ...Work) error {
	kinds, ids, epochs := workColumns(ws)
	_, err := s.db.Exec(ctx, `UPDATE engine_work w SET server = NULL, due_at = $4
		FROM unnest($1::text[], $2::text[], $3::bigint[]) AS x(kind, id, epoch)
		WHERE w.kind = x.kind AND w.id = x.id AND w.epoch = x.epoch`, kinds, ids, epochs, due)
	return err
}

func workColumns(ws []Work) (kinds, ids []string, epochs []int64) {
	for _, w := range ws {
		kinds, ids, epochs = append(kinds, w.Kind), append(ids, w.ID), append(epochs, w.Epoch)
	}
	return
}

// ---- Flows ----

// FlowRun is what a run of a flow came to.
type FlowRun struct {
	From      *time.Time // the watermark the run started from
	Watermark *time.Time // the new one, nil when it stays
	At        time.Time
	Error     string
	Settled   *time.Time // everything due by then is written
	Partial   *time.Time // the window in progress was refreshed
	Due       time.Time  // when to run again
	Wrote     string     // the stream with new values, for the alarm rules that read it
}

// FinishFlow records a run and gives the flow's work, which ctx carries,
// back. A watermark that a person moved meanwhile stays where they put it.
func (s *Store) FinishFlow(ctx context.Context, id string, r FlowRun) error {
	w := workOf(ctx)
	return s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `UPDATE flows SET last_run_at = $2, last_error = $3,
			watermark = CASE WHEN $4::timestamptz IS NOT NULL AND watermark IS NOT DISTINCT FROM $5 THEN $4 ELSE watermark END
			WHERE id = $1::uuid`, id, r.At, r.Error, r.Watermark, r.From); err != nil {
			return err
		}
		if r.Wrote != "" {
			// Alarm rules look at the new values now instead of at their next turn.
			if _, err := tx.db.Exec(ctx, `UPDATE engine_work SET due_at = $1 WHERE (kind, id) IN (SELECT w.kind, w.id
				FROM engine_work w JOIN alarm_rules r ON w.kind = 'rule' AND w.id = r.id::text
				WHERE r.spec->'source'->>'stream' = $2 AND w.due_at > $1 FOR UPDATE OF w SKIP LOCKED)`, r.At, r.Wrote); err != nil {
				return err
			}
		}
		_, err := tx.db.Exec(ctx, `UPDATE engine_work SET server = NULL, due_at = $4, settled_at = COALESCE($5, settled_at),
			partial_at = COALESCE($6, partial_at) WHERE kind = $1 AND id = $2 AND epoch = $3`, w.Kind, w.ID, w.Epoch, r.Due, r.Settled, r.Partial)
		return err
	})
}

// SettledSince returns until when the values of streams that other flows
// write are complete: the earliest time up to which such a flow has written
// everything. Only flows of the workspaces count, or of all when nil. Flows
// that are further behind than since are left out, and so are streams that no
// flow writes. The zero time means nothing to wait for.
func (s *Store) SettledSince(ctx context.Context, flowID string, workspaces, streams []string, since time.Time) (time.Time, error) {
	// A stream such as wind.max is written by the flow whose output is wind.
	names := []string{}
	for _, st := range streams {
		names = append(names, st)
		for i, c := range st {
			if c == '.' && i > 0 {
				names = append(names, st[:i])
			}
		}
	}
	var t *time.Time
	err := s.db.QueryRow(ctx, `SELECT min(COALESCE(w.settled_at, f.created_at)) FROM flows f JOIN engine_work w ON w.kind = 'flow' AND w.id = f.id::text
		WHERE f.enabled AND f.spec->'output'->>'stream' = ANY($1) AND f.id <> $2::uuid AND COALESCE(w.settled_at, f.created_at) > $3
			AND ($4::uuid[] IS NULL OR f.workspace_id = ANY($4))`, names, flowID, since, workspaces).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// FlowsByID returns those of the flows that are enabled.
func (s *Store) FlowsByID(ctx context.Context, ids []string) ([]Flow, error) {
	return collectFlows(s.db.Query(ctx, `SELECT `+flowCols+` FROM flows WHERE enabled AND id = ANY($1::uuid[])`, uids(ids)))
}

// AlarmRulesByID returns those of the rules that are enabled.
func (s *Store) AlarmRulesByID(ctx context.Context, ids []string) ([]AlarmRule, error) {
	return collectRules(s.db.Query(ctx, `SELECT `+ruleCols+` FROM alarm_rules WHERE enabled AND id = ANY($1::uuid[])`, uids(ids)))
}

// ---- Alarm notifications ----

// Notice is an alarm notification to send.
type Notice struct {
	ID          int64
	AlarmID     string
	WorkspaceID string
	Channel     string // webhook or email
	Target      json.RawMessage
	Event       json.RawMessage
	Attempts    int // this one included
}

// QueueNotice queues a notification. Called in the transaction that raises or
// clears the alarm, so that neither happens without the other.
func (s *Store) QueueNotice(ctx context.Context, n Notice, at time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO alarm_notices (alarm_id, channel, target, event, next_at) VALUES ($1, $2, $3, $4, $5)`,
		n.AlarmID, n.Channel, n.Target, n.Event, at)
	return err
}

// TakeNotices claims notifications to send until the lease ends. Those of one
// alarm go out in order, so nobody hears that it is over before it began.
func (s *Store) TakeNotices(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Notice, error) {
	rows, err := s.db.Query(ctx, `WITH due AS (SELECT id FROM alarm_notices n WHERE next_at <= $1
			AND NOT EXISTS (SELECT 1 FROM alarm_notices o WHERE o.alarm_id = n.alarm_id AND o.channel = n.channel AND o.id < n.id)
			ORDER BY next_at, id LIMIT $3 FOR UPDATE SKIP LOCKED),
		n AS (UPDATE alarm_notices SET next_at = $2, attempts = attempts + 1 WHERE id IN (SELECT id FROM due) RETURNING *)
		SELECT n.id, n.alarm_id::text, a.workspace_id::text, n.channel, n.target, n.event, n.attempts FROM n JOIN alarms a ON a.id = n.alarm_id ORDER BY n.id`,
		now, now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notice, error) {
		var n Notice
		return n, r.Scan(&n.ID, &n.AlarmID, &n.WorkspaceID, &n.Channel, &n.Target, &n.Event, &n.Attempts)
	})
}

// FinishNotice forgets a notification that was sent or given up.
func (s *Store) FinishNotice(ctx context.Context, id int64) error {
	_, err := s.db.Exec(ctx, `DELETE FROM alarm_notices WHERE id = $1`, id)
	return err
}

// RetryNotice has a notification sent again later.
func (s *Store) RetryNotice(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE alarm_notices SET next_at = $2 WHERE id = $1`, id, at)
	return err
}
