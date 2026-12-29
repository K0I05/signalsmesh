package store

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Processor is a stored calculation or automation; Spec is decoded by the
// engine.
type Processor struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	Runs        int64           `json:"runs"`
	LastRunAt   *time.Time      `json:"lastRunAt"`
	LastError   string          `json:"lastError"`
	CreatedAt   time.Time       `json:"createdAt"`
	// SystemID is set on an automation that the engine keeps for the warning of
	// a system, and Response says for which of its responses.
	SystemID *string `json:"systemId,omitempty"`
	Response string  `json:"response,omitempty"`
}

// ProcessorKind picks the table a Processor lives in.
type ProcessorKind string

const (
	Calculations ProcessorKind = "calculations"
	Automations  ProcessorKind = "automations"
)

func processorCols(k ProcessorKind) string {
	cols := `id::text, workspace_id::text, name, spec, enabled, runs, last_run_at, last_error, created_at, `
	if k == Automations {
		return cols + `system_id::text, response`
	}
	return cols + `NULL::text, ''`
}

func scanProcessor(r pgx.Row) (Processor, error) {
	var p Processor
	err := r.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Spec, &p.Enabled, &p.Runs, &p.LastRunAt, &p.LastError, &p.CreatedAt, &p.SystemID, &p.Response)
	return p, mapErr(err)
}

func (s *Store) processors(ctx context.Context, sql string, args ...any) ([]Processor, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Processor, error) { return scanProcessor(r) })
}

// CreateProcessor inserts a calculation or automation.
func (s *Store) CreateProcessor(ctx context.Context, k ProcessorKind, p Processor) (Processor, error) {
	defer s.quality.forget()
	return scanProcessor(s.db.QueryRow(ctx, `INSERT INTO `+string(k)+` (workspace_id, name, spec, enabled)
		VALUES ($1, $2, $3, $4) RETURNING `+processorCols(k), p.WorkspaceID, p.Name, p.Spec, p.Enabled))
}

// UpdateProcessor replaces a name, spec and enabled flag. What was
// remembered for the old spec is forgotten, so the new one starts fresh.
func (s *Store) UpdateProcessor(ctx context.Context, k ProcessorKind, p Processor) (Processor, error) {
	defer s.quality.forget()
	var out Processor
	err := s.InTx(ctx, func(st *Store) error {
		tx := st.db
		var err error
		out, err = scanProcessor(tx.QueryRow(ctx, `UPDATE `+string(k)+` SET name = $2, spec = $3, enabled = $4,
			last_error = '', updated_at = now() WHERE id::text = $1 RETURNING `+processorCols(k), p.ID, p.Name, p.Spec, p.Enabled))
		if err != nil {
			return err
		}
		forget := `DELETE FROM automation_state WHERE automation_id::text = $1`
		if k == Calculations {
			forget = `WITH l AS (DELETE FROM level_state WHERE calculation_id::text = $1)
				DELETE FROM rollup_state WHERE calculation_id::text = $1`
		}
		if _, err = tx.Exec(ctx, forget, p.ID); err != nil || k == Calculations {
			return err
		}
		_, err = st.WithdrawApprovals(ctx, p.ID, "", "the automation was changed", time.Now())
		return err
	})
	return out, err
}

// GetProcessor returns one calculation or automation.
func (s *Store) GetProcessor(ctx context.Context, k ProcessorKind, id string) (Processor, error) {
	return scanProcessor(s.db.QueryRow(ctx, `SELECT `+processorCols(k)+` FROM `+string(k)+` WHERE id::text = $1`, id))
}

// DeleteProcessor removes a calculation (its results stay) or an
// automation (with its run log).
func (s *Store) DeleteProcessor(ctx context.Context, k ProcessorKind, id string) error {
	defer s.quality.forget()
	return s.InTx(ctx, func(tx *Store) error {
		if k == Automations {
			if _, err := tx.WithdrawApprovals(ctx, id, "", "the automation was deleted", time.Now()); err != nil {
				return err
			}
		}
		tag, err := tx.db.Exec(ctx, `DELETE FROM `+string(k)+` WHERE id::text = $1`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

// Processors lists a workspace's calculations or automations, without those
// that belong to the warning of a system.
func (s *Store) Processors(ctx context.Context, k ProcessorKind, workspaceID string) ([]Processor, error) {
	own := ``
	if k == Automations {
		own = ` AND system_id IS NULL`
	}
	return s.processors(ctx, `SELECT `+processorCols(k)+` FROM `+string(k)+` WHERE workspace_id::text = $1`+own+` ORDER BY name`, workspaceID)
}

// AllAutomations lists a workspace's automations with those of warnings.
func (s *Store) AllAutomations(ctx context.Context, workspaceID string) ([]Processor, error) {
	return s.processors(ctx, `SELECT `+processorCols(Automations)+` FROM automations WHERE workspace_id::text = $1 ORDER BY name, id`, workspaceID)
}

// EnabledProcessors lists every enabled one on the install, oldest first.
func (s *Store) EnabledProcessors(ctx context.Context, k ProcessorKind) ([]Processor, error) {
	return s.processors(ctx, `SELECT `+processorCols(k)+` FROM `+string(k)+` WHERE enabled ORDER BY created_at, id`)
}

// CountRuns adds to a processor's counters. An empty lastErr clears the
// last error.
func (s *Store) CountRuns(ctx context.Context, k ProcessorKind, id string, n int, at time.Time, lastErr string) error {
	_, err := s.db.Exec(ctx, `UPDATE `+string(k)+` SET runs = runs + $2,
		last_run_at = CASE WHEN $2 > 0 THEN $3 ELSE last_run_at END, last_error = $4 WHERE id::text = $1`, id, n, at, lastErr)
	return err
}

// ---- The queue ----

// Trail is what led to a write: the calculations and automations that ran
// so far, and whether the chain started from a backfill.
type Trail struct {
	IDs      []string
	Backfill bool
}

type trailKey struct{}

// WithTrail marks writes made with ctx as results of trail.
func WithTrail(ctx context.Context, t Trail) context.Context {
	return context.WithValue(ctx, trailKey{}, t)
}

func trailOf(ctx context.Context) Trail {
	t, _ := ctx.Value(trailKey{}).(Trail)
	if t.IDs == nil {
		t.IDs = []string{}
	}
	return t
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// QueueItem is one change waiting to be processed.
type QueueItem struct {
	ID         int64
	ResourceID string
	Kind       string // data, attributes or alarm
	TS         time.Time
	Values     map[string]any
	Trail      Trail
	OnlyID     string
	Attempts   int
	Bucket     int      // changes of one resource share a bucket
	Suspect    []string // of the values; bad ones never get here
}

const queueCols = `id, resource_id::text, kind, ts, vals, trail, backfill, COALESCE(only_id::text, ''), attempts, bucket, suspect`

func collectQueue(rows pgx.Rows, err error) ([]QueueItem, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (QueueItem, error) {
		var q QueueItem
		err := r.Scan(&q.ID, &q.ResourceID, &q.Kind, &q.TS, &q.Values, &q.Trail.IDs, &q.Trail.Backfill, &q.OnlyID, &q.Attempts, &q.Bucket, &q.Suspect)
		return q, err
	})
}

// NextQueued returns the oldest waiting changes; live ones go before
// backfills.
func (s *Store) NextQueued(ctx context.Context, limit int) ([]QueueItem, error) {
	return collectQueue(s.db.Query(ctx, `SELECT `+queueCols+` FROM data_queue ORDER BY backfill, id LIMIT $1`, limit))
}

// QueuedIn returns up to limit of the oldest waiting changes of each of the
// buckets; live ones go before backfills.
func (s *Store) QueuedIn(ctx context.Context, buckets []Work, limit int) ([]QueueItem, error) {
	_, ids, _ := workColumns(buckets)
	return collectQueue(s.db.Query(ctx, `SELECT q.* FROM unnest($1::text[]) AS b(id) CROSS JOIN LATERAL (
		SELECT `+queueCols+` FROM data_queue WHERE bucket = b.id::smallint ORDER BY backfill, id LIMIT $2) q ORDER BY q.backfill, q.id`, ids, limit))
}

// MaxQueueAttempts is how often a change is tried before it is given up.
const MaxQueueAttempts = 5

// FinishQueued removes the processed changes of each bucket and counts a
// failed attempt of others, dropping those that failed too often. Buckets
// that another server has taken over are left alone.
func (s *Store) FinishQueued(ctx context.Context, buckets []Work, done, failed map[int][]int64) error {
	return s.InTx(ctx, func(tx *Store) error {
		kinds, ids, epochs := workColumns(buckets)
		rows, err := tx.db.Query(ctx, `SELECT w.id::int FROM engine_work w JOIN unnest($1::text[], $2::text[], $3::bigint[]) AS x(kind, id, epoch)
			ON w.kind = x.kind AND w.id = x.id AND w.epoch = x.epoch FOR SHARE OF w`, kinds, ids, epochs)
		if err != nil {
			return err
		}
		held, err := pgx.CollectRows(rows, pgx.RowTo[int])
		if err != nil {
			return err
		}
		var ok, bad []int64
		for _, b := range held {
			ok, bad = append(ok, done[b]...), append(bad, failed[b]...)
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM data_queue WHERE id = ANY($1)`, ok); err != nil || len(bad) == 0 {
			return err
		}
		_, err = tx.db.Exec(ctx, `WITH gone AS (DELETE FROM data_queue WHERE id = ANY($1) AND attempts + 1 >= $2)
			UPDATE data_queue SET attempts = attempts + 1 WHERE id = ANY($1) AND attempts + 1 < $2`, bad, MaxQueueAttempts)
		return err
	})
}

// QueueAlarm lets automations react to an alarm event.
func (s *Store) QueueAlarm(ctx context.Context, resourceID string, ts time.Time, values map[string]any) error {
	_, err := s.db.Exec(ctx, `INSERT INTO data_queue (resource_id, kind, ts, vals)
		SELECT $1::uuid, 'alarm', $2::timestamptz, $3::jsonb WHERE EXISTS (SELECT 1 FROM automations WHERE enabled)`, resourceID, ts, values)
	return err
}

// QueueBackfill queues the stored samples of the resources' streams since
// from for one calculation, replacing a backfill of it still waiting. It
// returns how many samples were queued.
func (s *Store) QueueBackfill(ctx context.Context, calcID string, resourceIDs, streams []string, from time.Time, limit int) (int64, error) {
	var n int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM data_queue WHERE backfill AND only_id = $1::uuid`, calcID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO data_queue (resource_id, kind, ts, vals, backfill, only_id)
			SELECT resource_id, 'data', ts, jsonb_object_agg(stream, CASE WHEN num IS NOT NULL THEN to_jsonb(num) ELSE to_jsonb(txt) END), true, $1::uuid
			FROM stream_points WHERE resource_id = ANY($2::uuid[]) AND stream = ANY($3) AND ts >= $4 AND `+notBad+`
			GROUP BY resource_id, ts ORDER BY ts LIMIT $5`, calcID, resourceIDs, streams, from, limit)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

// QueueDepth counts the changes waiting for resources of the workspaces,
// and when the oldest live one came in.
func (s *Store) QueueDepth(ctx context.Context, workspaces []string) (live, backfill int64, oldest *time.Time, err error) {
	err = s.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT q.backfill), count(*) FILTER (WHERE q.backfill),
		min(q.created_at) FILTER (WHERE NOT q.backfill)
		FROM data_queue q JOIN resources r ON r.id = q.resource_id WHERE r.owner_workspace::text = ANY($1)`, workspaces).
		Scan(&live, &backfill, &oldest)
	return
}

// ---- Reading values ----

func scanRaw(row pgx.Row) (*RawPoint, error) {
	var p RawPoint
	err := row.Scan(&p.TS, &p.Num, &p.Txt, &p.Mark)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// Value returns the sample as a number or text.
func (p RawPoint) Value() any { return joinValue(p.Num, p.Txt) }

// ValueAt returns a stream's newest sample at or before ts, nil if none or
// if that one is bad: the value before it says nothing about that time.
func (s *Store) ValueAt(ctx context.Context, resourceID, stream string, ts time.Time) (*RawPoint, error) {
	p, err := scanRaw(s.db.QueryRow(ctx, `SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = $1::uuid AND stream = $2
		AND ts <= $3 ORDER BY ts DESC LIMIT 1`, resourceID, stream, ts))
	if err != nil || p == nil || p.Bad() {
		return nil, err
	}
	return p, nil
}

// ValueBefore returns a stream's newest sample before ts that is not bad, nil
// if none.
func (s *Store) ValueBefore(ctx context.Context, resourceID, stream string, ts time.Time) (*RawPoint, error) {
	return scanRaw(s.db.QueryRow(ctx, `SELECT ts, num, txt, mark FROM stream_points WHERE resource_id = $1::uuid AND stream = $2
		AND ts < $3 AND `+notBad+` ORDER BY ts DESC LIMIT 1`, resourceID, stream, ts))
}

// RecentPoints returns up to limit of the newest samples after from, up to
// and including to, oldest first. It leaves out bad ones.
func (s *Store) RecentPoints(ctx context.Context, resourceID, stream string, from, to time.Time, limit int) ([]RawPoint, error) {
	rows, err := s.db.Query(ctx, `SELECT ts, num, txt, mark FROM (SELECT ts, num, txt, mark FROM stream_points
		WHERE resource_id = $1::uuid AND stream = $2 AND ts > $3 AND ts <= $4 AND `+notBad+` ORDER BY ts DESC LIMIT $5) x ORDER BY ts`,
		resourceID, stream, from, to, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RawPoint, error) {
		var p RawPoint
		return p, r.Scan(&p.TS, &p.Num, &p.Txt, &p.Mark)
	})
}

// LatestOf returns the latest values of some streams of many resources,
// by resource and stream. Bad ones are among them.
func (s *Store) LatestOf(ctx context.Context, resourceIDs, streams []string) (map[string]map[string]RawPoint, error) {
	out := map[string]map[string]RawPoint{}
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, stream, ts, num, txt, mark FROM stream_latest
		WHERE resource_id = ANY($1::uuid[]) AND stream = ANY($2)`, resourceIDs, streams)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, stream string
		var p RawPoint
		if err := rows.Scan(&id, &stream, &p.TS, &p.Num, &p.Txt, &p.Mark); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string]RawPoint{}
		}
		out[id][stream] = p
	}
	return out, rows.Err()
}

// AttributesOf returns some attributes of many resources, by resource and
// then "scope/key".
func (s *Store) AttributesOf(ctx context.Context, resourceIDs, keys []string) (map[string]map[string]Attribute, error) {
	out := map[string]map[string]Attribute{}
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, scope, key, value, updated_at FROM device_attributes
		WHERE resource_id = ANY($1::uuid[]) AND key = ANY($2)`, resourceIDs, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var a Attribute
		if err := rows.Scan(&id, &a.Scope, &a.Key, &a.Value, &a.UpdatedAt); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string]Attribute{}
		}
		out[id][a.Scope+"/"+a.Key] = a
	}
	return out, rows.Err()
}

// Labelled lists resources of one kind in the workspaces with all the labels.
func (s *Store) Labelled(ctx context.Context, workspaces []string, kind model.Kind, labels map[string]string) ([]model.Resource, error) {
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+` FROM resources WHERE kind = $2 AND owner_workspace = ANY($1::uuid[])
		AND labels @> $3 ORDER BY name, id`, uids(workspaces), string(kind), labelsJSON(labels))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
}

// ---- Rollups ----

// Rollup is a group result that is due.
type Rollup struct {
	CalculationID string
	TargetID      string
	Trail         []string
	takenUntil    time.Time
}

// MarkRollup asks for a group result to be worked out again, now or when
// the interval since the last time has passed.
func (s *Store) MarkRollup(ctx context.Context, calcID, targetID string, every time.Duration, now time.Time, trail []string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO rollup_state AS r (calculation_id, target_id, due_at, trail) VALUES ($1, $2, $3, $5)
		ON CONFLICT (calculation_id, target_id) DO UPDATE SET trail = EXCLUDED.trail,
			due_at = COALESCE(r.due_at, GREATEST($3, r.last_run_at + $4::interval))`,
		calcID, targetID, now, every.String(), trail)
	return mapErr(err)
}

// TakeRollups returns the due group results and claims them for lease.
// Changes arriving from now on ask for them again. One that is not finished
// by the end of the lease, because its server stopped, is returned again.
func (s *Store) TakeRollups(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Rollup, error) {
	rows, err := s.db.Query(ctx, `UPDATE rollup_state SET due_at = NULL, last_run_at = $1, taken_until = $2
		WHERE (calculation_id, target_id) IN (SELECT calculation_id, target_id FROM rollup_state
			WHERE due_at <= $1 AND (taken_until IS NULL OR taken_until <= $1) OR taken_until <= $1
			ORDER BY due_at LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING calculation_id::text, target_id::text, trail, taken_until`, now, now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rollup, error) {
		var x Rollup
		return x, r.Scan(&x.CalculationID, &x.TargetID, &x.Trail, &x.takenUntil)
	})
}

// FinishRollups ends the claims of group results that are written.
func (s *Store) FinishRollups(ctx context.Context, rs []Rollup) error {
	if len(rs) == 0 {
		return nil
	}
	calcs, targets, until := make([]string, len(rs)), make([]string, len(rs)), make([]time.Time, len(rs))
	for i, r := range rs {
		calcs[i], targets[i], until[i] = r.CalculationID, r.TargetID, r.takenUntil
	}
	_, err := s.db.Exec(ctx, `UPDATE rollup_state r SET taken_until = NULL FROM unnest($1::uuid[], $2::uuid[], $3::timestamptz[]) AS x(c, t, u)
		WHERE r.calculation_id = x.c AND r.target_id = x.t AND r.taken_until = x.u`, calcs, targets, until)
	return err
}

// ---- Levels ----

// LevelState reads what a levels calculation remembers of a resource into
// state, which stays as it is when there is nothing yet.
func (s *Store) LevelState(ctx context.Context, calcID, resourceID string, state any) error {
	var raw []byte
	err := s.db.QueryRow(ctx, `SELECT state FROM level_state WHERE calculation_id = $1::uuid AND resource_id = $2::uuid`, calcID, resourceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return json.Unmarshal(raw, state)
}

// SetLevelState remembers it. A resource or calculation deleted meanwhile is
// no problem.
func (s *Store) SetLevelState(ctx context.Context, calcID, resourceID string, state any) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	err = s.InTx(ctx, func(tx *Store) error {
		_, err := tx.db.Exec(ctx, `INSERT INTO level_state (calculation_id, resource_id, state) VALUES ($1, $2, $3)
			ON CONFLICT (calculation_id, resource_id) DO UPDATE SET state = EXCLUDED.state`, calcID, resourceID, raw)
		return err
	})
	if err = mapErr(err); errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// ---- Automation runs ----

// Run is one time an automation fired.
type Run struct {
	ID           string          `json:"id"`
	AutomationID string          `json:"automationId"`
	ResourceID   string          `json:"resourceId"`
	ResourceName string          `json:"resourceName"`
	TS           time.Time       `json:"ts"`
	Spec         json.RawMessage `json:"-"`
	State        json.RawMessage `json:"-"`
	Trail        []string        `json:"-"`
	Status       string          `json:"status"`
	Attempts     int             `json:"attempts"`
	NextAt       time.Time       `json:"nextAt"`
	Log          json.RawMessage `json:"log"`
	Error        string          `json:"error"`
	CreatedAt    time.Time       `json:"createdAt"`
	FinishedAt   *time.Time      `json:"finishedAt"`
	epoch        int64           // the claim of the server that carries it out
}

const runCols = `r.id::text, r.automation_id::text, r.resource_id::text, d.name, r.ts, r.spec, r.state, r.trail, r.status,
	r.attempts, r.next_at, r.log, r.error, r.created_at, r.finished_at, r.epoch`

func collectRuns(rows pgx.Rows, err error) ([]Run, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		var r Run
		err := row.Scan(&r.ID, &r.AutomationID, &r.ResourceID, &r.ResourceName, &r.TS, &r.Spec, &r.State, &r.Trail, &r.Status,
			&r.Attempts, &r.NextAt, &r.Log, &r.Error, &r.CreatedAt, &r.FinishedAt, &r.epoch)
		return r, err
	})
}

// AutomationActive reports whether the condition held last time, when the
// automation last fired for the resource, and from when it may do so again
// regardless of that.
func (s *Store) AutomationActive(ctx context.Context, automationID, resourceID string) (active bool, firedAt, retryAt *time.Time, err error) {
	err = s.db.QueryRow(ctx, `SELECT active, fired_at, retry_at FROM automation_state WHERE automation_id = $1::uuid AND resource_id = $2::uuid`,
		automationID, resourceID).Scan(&active, &firedAt, &retryAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return
}

// SetAutomationActive records whether the condition holds.
func (s *Store) SetAutomationActive(ctx context.Context, automationID, resourceID string, active bool) error {
	_, err := s.db.Exec(ctx, `INSERT INTO automation_state (automation_id, resource_id, active) VALUES ($1, $2, $3)
		ON CONFLICT (automation_id, resource_id) DO UPDATE SET active = EXCLUDED.active`, automationID, resourceID, active)
	return mapErr(err)
}

// RunsSince counts an automation's runs created after since.
func (s *Store) RunsSince(ctx context.Context, automationID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE automation_id = $1::uuid AND created_at > $2`, automationID, since).Scan(&n)
	return n, err
}

// CreateRun queues a run and remembers that the automation fired. The same
// change never starts an automation twice.
func (s *Store) CreateRun(ctx context.Context, r Run, queueID int64, now time.Time) error {
	return s.InTx(ctx, func(st *Store) error {
		tx := st.db
		if _, err := tx.Exec(ctx, `INSERT INTO automation_runs (automation_id, resource_id, queue_id, ts, spec, state, trail, next_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8) ON CONFLICT (automation_id, queue_id) DO NOTHING`,
			r.AutomationID, r.ResourceID, queueID, r.TS, r.Spec, r.State, r.Trail, now); err != nil {
			return mapErr(err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO automation_state (automation_id, resource_id, active, fired_at) VALUES ($1, $2, true, $3)
			ON CONFLICT (automation_id, resource_id) DO UPDATE SET active = true, fired_at = EXCLUDED.fired_at, retry_at = NULL`, r.AutomationID, r.ResourceID, now)
		return mapErr(err)
	})
}

// TakeRuns claims due runs for lease. A run whose server died is claimed
// again when the others notice, or at the latest when its lease ends, and
// goes on where it stopped.
func (s *Store) TakeRuns(ctx context.Context, server int64, now time.Time, lease time.Duration, limit int) ([]Run, error) {
	return collectRuns(s.db.Query(ctx, `WITH due AS (
			SELECT id FROM automation_runs WHERE status IN ('queued', 'running', 'waiting') AND next_at <= $1
			ORDER BY next_at LIMIT $3 FOR UPDATE SKIP LOCKED), r AS (
			UPDATE automation_runs SET status = 'running', next_at = $2, server = $4, epoch = nextval('engine_epoch') WHERE id IN (SELECT id FROM due) RETURNING *)
		SELECT `+runCols+` FROM r JOIN resources d ON d.id = r.resource_id`, now, now.Add(lease), limit, server))
}

// SaveRun stores a run's progress. It returns ErrTaken when another server
// carries the run out now.
func (s *Store) SaveRun(ctx context.Context, r Run) error {
	tag, err := s.db.Exec(ctx, `UPDATE automation_runs SET status = $2, state = $3, log = $4, error = $5, attempts = $6, next_at = $7,
		finished_at = $8 WHERE id = $1::uuid AND epoch = $9`, r.ID, r.Status, r.State, r.Log, r.Error, r.Attempts, r.NextAt, r.FinishedAt, r.epoch)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrTaken // or it was deleted with its automation
	}
	return err
}

// RunLog lists an automation's newest runs.
func (s *Store) RunLog(ctx context.Context, automationID string, limit int) ([]Run, error) {
	return collectRuns(s.db.Query(ctx, `SELECT `+runCols+` FROM automation_runs r JOIN resources d ON d.id = r.resource_id
		WHERE r.automation_id::text = $1 ORDER BY r.created_at DESC, r.id LIMIT $2`, automationID, limit))
}

// PruneRuns deletes finished runs from before then.
func (s *Store) PruneRuns(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM automation_runs WHERE status IN ('done', 'failed') AND created_at < $1`, before)
	return err
}
