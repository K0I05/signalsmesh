package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/phone"
)

// PhoneService is what a workspace texts and calls with.
type PhoneService struct {
	WorkspaceID string // whose it is
	Service     phone.Service
	UpdatedAt   time.Time
}

// PhoneService returns the service of a workspace, or of the nearest one
// above it.
func (s *Store) PhoneService(ctx context.Context, ws string) (PhoneService, error) {
	var out PhoneService
	chain, err := s.Ancestors(ctx, uid(ws))
	if err != nil {
		return out, err
	}
	var raw []byte
	err = s.db.QueryRow(ctx, `SELECT workspace_id::text, spec, updated_at FROM phone_services
		WHERE workspace_id = ANY($1::uuid[]) ORDER BY array_position($1::uuid[], workspace_id) LIMIT 1`, chain).Scan(&out.WorkspaceID, &raw, &out.UpdatedAt)
	if err != nil {
		return out, mapErr(err)
	}
	return out, json.Unmarshal(raw, &out.Service)
}

// PutPhoneService stores the service of a workspace.
func (s *Store) PutPhoneService(ctx context.Context, ws string, v phone.Service) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO phone_services (workspace_id, spec) VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO UPDATE SET spec = EXCLUDED.spec, updated_at = now()`, ws, raw)
	return mapErr(err)
}

// DeletePhoneService removes it, so that the one above counts again.
func (s *Store) DeletePhoneService(ctx context.Context, ws string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM phone_services WHERE workspace_id = $1`, uid(ws))
	return err
}

// CallList says whom to text and call about alarms, one after the other.
type CallList struct {
	ID          string
	WorkspaceID string
	Name        string
	Spec        json.RawMessage
	UpdatedAt   time.Time
}

const callListCols = `SELECT id::text, workspace_id::text, name, spec, updated_at FROM call_lists `

func scanCallList(r pgx.Row) (CallList, error) {
	var l CallList
	err := r.Scan(&l.ID, &l.WorkspaceID, &l.Name, &l.Spec, &l.UpdatedAt)
	return l, mapErr(err)
}

// CallLists returns the lists that rules of a workspace can use: its own and
// those above it, the nearest first.
func (s *Store) CallLists(ctx context.Context, ws string) ([]CallList, error) {
	chain, err := s.Ancestors(ctx, uid(ws))
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, callListCols+`WHERE workspace_id = ANY($1::uuid[]) ORDER BY array_position($1::uuid[], workspace_id), name`, chain)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (CallList, error) { return scanCallList(r) })
}

// FindCallList returns the nearest list with a name.
func (s *Store) FindCallList(ctx context.Context, ws, name string) (CallList, error) {
	list, err := s.CallLists(ctx, ws)
	for _, l := range list {
		if l.Name == name {
			return l, nil
		}
	}
	if err == nil {
		err = ErrNotFound
	}
	return CallList{}, err
}

// GetCallList returns one list.
func (s *Store) GetCallList(ctx context.Context, id string) (CallList, error) {
	return scanCallList(s.db.QueryRow(ctx, callListCols+`WHERE id = $1`, uid(id)))
}

// SaveCallList stores a list, a new one if it has no ID.
func (s *Store) SaveCallList(ctx context.Context, l CallList) (CallList, error) {
	if l.ID == "" {
		return scanCallList(s.db.QueryRow(ctx, `INSERT INTO call_lists (workspace_id, name, spec) VALUES ($1, $2, $3)
			RETURNING id::text, workspace_id::text, name, spec, updated_at`, l.WorkspaceID, l.Name, l.Spec))
	}
	return scanCallList(s.db.QueryRow(ctx, `UPDATE call_lists SET name = $2, spec = $3, updated_at = now() WHERE id = $1
		RETURNING id::text, workspace_id::text, name, spec, updated_at`, uid(l.ID), l.Name, l.Spec))
}

// DeleteCallList removes a list with the record of what it sent.
func (s *Store) DeleteCallList(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM call_lists WHERE id = $1`, uid(id))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// MissingCallLists names the lists that alarm rules of a workspace ask for and
// that it cannot use, each with the names of those rules.
func (s *Store) MissingCallLists(ctx context.Context, workspaceID string) (map[string][]string, error) {
	lists, err := s.CallLists(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, l := range lists {
		have[l.Name] = true
	}
	rows, err := s.db.Query(ctx, `SELECT spec->'notify'->>'callList', name FROM alarm_rules
		WHERE workspace_id = $1 AND COALESCE(spec->'notify'->>'callList', '') <> '' ORDER BY name`, uid(workspaceID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var list, rule string
		if err := rows.Scan(&list, &rule); err != nil {
			return nil, err
		}
		if !have[list] {
			out[list] = append(out[list], rule)
		}
	}
	return out, rows.Err()
}

// CallListRules names the alarm rules that use a list, by workspace.
func (s *Store) CallListRules(ctx context.Context, l CallList) (map[string][]string, error) {
	rows, err := s.db.Query(ctx, `WITH RECURSIVE tree AS (
			SELECT $1::uuid AS id
			UNION SELECT c.id FROM workspaces c JOIN tree t ON c.parent_id = t.id
				WHERE NOT EXISTS (SELECT 1 FROM call_lists o WHERE o.workspace_id = c.id AND o.name = $2)
		) SELECT r.workspace_id::text, r.name FROM alarm_rules r JOIN tree ON tree.id = r.workspace_id
		WHERE r.spec->'notify'->>'callList' = $2 ORDER BY r.name`, uid(l.WorkspaceID), l.Name)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	var ws, name string
	_, err = pgx.ForEachRow(rows, []any{&ws, &name}, func() error { out[ws] = append(out[ws], name); return nil })
	return out, err
}

// How a call run stands.
const (
	RunCalling = "calling" // people are told, one after the other
	RunTaken   = "taken"   // somebody takes care of it
	RunNobody  = "nobody"  // all had their turns and nobody answered
	RunOver    = "over"    // the alarms are over
)

// CallRun is one time that a list is gone through.
type CallRun struct {
	ID        string
	ListID    string
	Test      string
	StartedAt time.Time
	State     string
	Turn      int
	NextAt    time.Time
	TakenBy   string
	TakenAt   *time.Time
	Note      string
	EndedAt   *time.Time
}

const callRunCols = `id::text, list_id::text, test, started_at, state, turn, next_at, taken_by, taken_at, note, ended_at`

func scanCallRun(r pgx.Row) (CallRun, error) {
	var x CallRun
	err := r.Scan(&x.ID, &x.ListID, &x.Test, &x.StartedAt, &x.State, &x.Turn, &x.NextAt, &x.TakenBy, &x.TakenAt, &x.Note, &x.EndedAt)
	return x, mapErr(err)
}

func collectCallRuns(rows pgx.Rows, err error) ([]CallRun, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (CallRun, error) { return scanCallRun(r) })
}

// StartCallTest starts a run that tests one person of a list.
func (s *Store) StartCallTest(ctx context.Context, list, number string, now time.Time) (CallRun, error) {
	return scanCallRun(s.db.QueryRow(ctx, `INSERT INTO call_runs (list_id, test, started_at, next_at, look_at) VALUES ($1, $2, $3, $3, $3) RETURNING `+callRunCols, uid(list), number, now))
}

// CallAbout adds an alarm to the run of a list that is under way, or starts
// one. Earlier runs about the alarm leave it to this one.
func (s *Store) CallAbout(ctx context.Context, list, alarm string, now time.Time) error {
	var id string
	// The empty update waits for whoever has the run, and finds it changed.
	err := s.db.QueryRow(ctx, `INSERT INTO call_runs (list_id, started_at, next_at, look_at) VALUES ($1, $2, $2, $2)
		ON CONFLICT (list_id) WHERE state = 'calling' AND test = '' DO UPDATE SET look_at = LEAST(call_runs.look_at, EXCLUDED.look_at) RETURNING id::text`, uid(list), now).Scan(&id)
	if err != nil {
		return mapErr(err)
	}
	if _, err = s.db.Exec(ctx, `INSERT INTO call_run_alarms (run_id, alarm_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, uid(alarm)); err != nil {
		return mapErr(err)
	}
	_, err = s.db.Exec(ctx, `UPDATE call_runs SET ended_at = $3 WHERE ended_at IS NULL AND state <> 'calling' AND list_id = $4 AND id <> $1
		AND id IN (SELECT run_id FROM call_run_alarms WHERE alarm_id = $2)`, id, uid(alarm), now, uid(list))
	return err
}

// TakeCallRuns hands out the runs that are due to be looked at, to one server
// for as long as lease says.
func (s *Store) TakeCallRuns(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]CallRun, error) {
	return collectCallRuns(s.db.Query(ctx, `UPDATE call_runs SET look_at = $2 WHERE id IN (
			SELECT id FROM call_runs WHERE ended_at IS NULL AND look_at <= $1 ORDER BY look_at LIMIT $3 FOR UPDATE SKIP LOCKED
		) RETURNING `+callRunCols, now, now.Add(lease), limit))
}

// LockCallRun returns a run and keeps others from changing it until the
// transaction ends.
func (s *Store) LockCallRun(ctx context.Context, id string) (CallRun, error) {
	return scanCallRun(s.db.QueryRow(ctx, `SELECT `+callRunCols+` FROM call_runs WHERE id = $1 FOR UPDATE`, uid(id)))
}

// SaveCallRun stores how a run stands.
func (s *Store) SaveCallRun(ctx context.Context, x CallRun) error {
	_, err := s.db.Exec(ctx, `UPDATE call_runs SET state = $2, turn = $3, next_at = $4, taken_by = $5, taken_at = $6, note = $7, ended_at = $8 WHERE id = $1`,
		x.ID, x.State, x.Turn, x.NextAt, x.TakenBy, x.TakenAt, x.Note, x.EndedAt)
	return mapErr(err)
}

// LookAtCallRun says when the next look at a run is due.
func (s *Store) LookAtCallRun(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE call_runs SET look_at = $2 WHERE id = $1`, uid(id), at)
	return err
}

// CallRunAlarms returns the alarms of a run, oldest first, and which of them
// people were told.
func (s *Store) CallRunAlarms(ctx context.Context, id string) ([]Alarm, map[string]bool, error) {
	rows, err := s.db.Query(ctx, alarmSelect+`WHERE a.id IN (SELECT alarm_id FROM call_run_alarms WHERE run_id = $1) ORDER BY a.raised_at, a.id`, uid(id))
	if err != nil {
		return nil, nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alarm, error) { return scanAlarm(r) })
	if err != nil {
		return nil, nil, err
	}
	told := map[string]bool{}
	rows, err = s.db.Query(ctx, `SELECT alarm_id::text FROM call_run_alarms WHERE run_id = $1 AND told`, uid(id))
	if err != nil {
		return nil, nil, err
	}
	var a string
	_, err = pgx.ForEachRow(rows, []any{&a}, func() error { told[a] = true; return nil })
	return list, told, err
}

// ToldAlarms records that people were told some alarms of a run.
func (s *Store) ToldAlarms(ctx context.Context, run string, ids []string) error {
	_, err := s.db.Exec(ctx, `UPDATE call_run_alarms SET told = true WHERE run_id = $1 AND alarm_id = ANY($2::uuid[])`, uid(run), uids(ids))
	return err
}

// AckAlarmByPhone acknowledges an alarm for somebody who answered a text or
// a call.
func (s *Store) AckAlarmByPhone(ctx context.Context, id, name, note string, at time.Time) error {
	if _, err := s.db.Exec(ctx, `UPDATE alarms SET acked_at = $3, acked_name = $2, ack_note = $4 WHERE id = $1 AND acked_at IS NULL`, uid(id), name, at, note); err != nil {
		return mapErr(err)
	}
	_, err := s.alarmChanged(ctx, id)
	return err
}

// CallMessage is one text or call of a run.
type CallMessage struct {
	ID       int64
	ListID   string
	RunID    string
	Person   string
	Phone    string
	Way      string // text or call
	Kind     string
	Turn     int
	Body     string
	Key      string
	SID      string
	Status   string
	Error    string
	Done     bool
	SentAt   time.Time
	TheirAt  *time.Time
	Answered *time.Time
}

const callMessageCols = `SELECT id, list_id::text, run_id::text, person, phone, way, kind, turn, body, key, sid, status, error, done, sent_at, their_at, answered FROM call_messages `

func scanCallMessage(r pgx.Row) (CallMessage, error) {
	var m CallMessage
	err := r.Scan(&m.ID, &m.ListID, &m.RunID, &m.Person, &m.Phone, &m.Way, &m.Kind, &m.Turn, &m.Body, &m.Key, &m.SID, &m.Status, &m.Error, &m.Done, &m.SentAt, &m.TheirAt, &m.Answered)
	return m, mapErr(err)
}

// AddCallMessage queues a text or call.
func (s *Store) AddCallMessage(ctx context.Context, m CallMessage) error {
	_, err := s.db.Exec(ctx, `INSERT INTO call_messages (list_id, run_id, person, phone, way, kind, turn, body, key, sent_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, uid(m.ListID), uid(m.RunID), m.Person, m.Phone, m.Way, m.Kind, m.Turn, m.Body, m.Key, m.SentAt)
	return mapErr(err)
}

// SaveCallMessage stores what became of it. Whether it was answered is not
// changed by this.
func (s *Store) SaveCallMessage(ctx context.Context, m CallMessage) error {
	_, err := s.db.Exec(ctx, `UPDATE call_messages SET sid = $2, status = $3, error = $4, done = $5, sent_at = $6, their_at = $7 WHERE id = $1`,
		m.ID, m.SID, m.Status, m.Error, m.Done, m.SentAt, m.TheirAt)
	return mapErr(err)
}

// CallMessageAnswered records that a text or call was answered.
func (s *Store) CallMessageAnswered(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE call_messages SET answered = COALESCE(answered, $2) WHERE id = $1`, id, at)
	return err
}

// CallMessages returns the texts and calls of some runs, oldest first.
func (s *Store) CallMessages(ctx context.Context, runs ...string) ([]CallMessage, error) {
	rows, err := s.db.Query(ctx, callMessageCols+`WHERE run_id = ANY($1::uuid[]) ORDER BY id`, uids(runs))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (CallMessage, error) { return scanCallMessage(r) })
}

// CallMessageOf returns the text or call with a key.
func (s *Store) CallMessageOf(ctx context.Context, key string) (CallMessage, error) {
	return scanCallMessage(s.db.QueryRow(ctx, callMessageCols+`WHERE key = $1`, key))
}

// CountCallMessages returns how many texts and calls a list made since then.
func (s *Store) CountCallMessages(ctx context.Context, list string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM call_messages WHERE list_id = $1 AND sent_at > $2`, uid(list), since).Scan(&n)
	return n, err
}

// CallRunsFilter picks runs: those of one list, or those about the alarms of
// some workspaces.
type CallRunsFilter struct {
	List       string
	Workspaces []string
	Limit      int
}

// CallRuns lists runs, newest first.
func (s *Store) CallRuns(ctx context.Context, f CallRunsFilter) ([]CallRun, error) {
	if f.List != "" {
		return collectCallRuns(s.db.Query(ctx, `SELECT `+callRunCols+` FROM call_runs WHERE list_id = $1 ORDER BY started_at DESC LIMIT $2`, uid(f.List), f.Limit))
	}
	return collectCallRuns(s.db.Query(ctx, `SELECT `+callRunCols+` FROM call_runs WHERE id IN (
			SELECT ra.run_id FROM call_run_alarms ra JOIN alarms a ON a.id = ra.alarm_id WHERE a.workspace_id = ANY($1::uuid[])
		) ORDER BY started_at DESC LIMIT $2`, uids(f.Workspaces), f.Limit))
}

// CallRunAlarmIDs returns the alarms of some runs with their workspaces.
func (s *Store) CallRunAlarmIDs(ctx context.Context, runs []string) (map[string][][2]string, error) {
	rows, err := s.db.Query(ctx, `SELECT ra.run_id::text, a.id::text, a.workspace_id::text FROM call_run_alarms ra JOIN alarms a ON a.id = ra.alarm_id
		WHERE ra.run_id = ANY($1::uuid[]) ORDER BY a.raised_at, a.id`, uids(runs))
	if err != nil {
		return nil, err
	}
	out := map[string][][2]string{}
	var run, id, ws string
	_, err = pgx.ForEachRow(rows, []any{&run, &id, &ws}, func() error { out[run] = append(out[run], [2]string{id, ws}); return nil })
	return out, err
}

// PruneCallRuns forgets runs that ended before then, with their texts and
// calls.
func (s *Store) PruneCallRuns(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM call_runs WHERE ended_at < $1`, before)
	return err
}
