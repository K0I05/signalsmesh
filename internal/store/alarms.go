package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AlarmRule is a stored alarm rule; Spec is decoded by the engine.
type AlarmRule struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	CreatedAt   time.Time       `json:"createdAt"`
}

const ruleCols = `id::text, workspace_id::text, name, spec, enabled, created_at`

func scanRule(r pgx.Row) (AlarmRule, error) {
	var a AlarmRule
	err := r.Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Spec, &a.Enabled, &a.CreatedAt)
	return a, mapErr(err)
}

func collectRules(rows pgx.Rows, err error) ([]AlarmRule, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AlarmRule, error) { return scanRule(r) })
}

// CreateAlarmRule inserts a rule.
func (s *Store) CreateAlarmRule(ctx context.Context, a AlarmRule) (AlarmRule, error) {
	return scanRule(s.db.QueryRow(ctx, `INSERT INTO alarm_rules (workspace_id, name, spec, enabled) VALUES ($1, $2, $3, $4)
		RETURNING `+ruleCols, a.WorkspaceID, a.Name, a.Spec, a.Enabled))
}

// UpdateAlarmRule replaces a rule's name, spec and enabled flag, and forgets
// pending conditions so the new spec starts fresh.
func (s *Store) UpdateAlarmRule(ctx context.Context, a AlarmRule) (AlarmRule, error) {
	out, err := scanRule(s.db.QueryRow(ctx, `UPDATE alarm_rules SET name = $2, spec = $3, enabled = $4 WHERE id::text = $1 AND managed = ''
		RETURNING `+ruleCols, a.ID, a.Name, a.Spec, a.Enabled))
	if err == nil {
		_, err = s.db.Exec(ctx, `DELETE FROM alarm_pending WHERE rule_id::text = $1`, a.ID)
	}
	return out, err
}

// GetAlarmRule returns one rule.
func (s *Store) GetAlarmRule(ctx context.Context, id string) (AlarmRule, error) {
	return scanRule(s.db.QueryRow(ctx, `SELECT `+ruleCols+` FROM alarm_rules WHERE id::text = $1`, id))
}

// DeleteAlarmRule removes a rule and its alarms.
func (s *Store) DeleteAlarmRule(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM alarm_rules WHERE id::text = $1 AND managed = ''`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// AlarmRules lists a workspace's rules, without those that the engine keeps
// for official weather alerts.
func (s *Store) AlarmRules(ctx context.Context, workspaceID string) ([]AlarmRule, error) {
	return collectRules(s.db.Query(ctx, `SELECT `+ruleCols+` FROM alarm_rules WHERE workspace_id::text = $1 AND managed = '' ORDER BY name`, workspaceID))
}

// EnabledAlarmRules lists every enabled rule on the install.
func (s *Store) EnabledAlarmRules(ctx context.Context) ([]AlarmRule, error) {
	return collectRules(s.db.Query(ctx, `SELECT `+ruleCols+` FROM alarm_rules WHERE enabled ORDER BY created_at`))
}

// Pending returns, per resource, when the rule's condition started holding.
func (s *Store) Pending(ctx context.Context, ruleID string) (map[string]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, since FROM alarm_pending WHERE rule_id::text = $1`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// SetPending records when a condition started holding (kept if already set).
func (s *Store) SetPending(ctx context.Context, ruleID, resourceID string, since time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO alarm_pending (rule_id, resource_id, since) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, ruleID, resourceID, since)
	return err
}

// ClearPending forgets a pending condition.
func (s *Store) ClearPending(ctx context.Context, ruleID, resourceID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM alarm_pending WHERE rule_id = $1::uuid AND resource_id = $2::uuid`, ruleID, resourceID)
	return err
}

// Alarm is one raised alarm.
type Alarm struct {
	ID            string     `json:"id"`
	RuleID        string     `json:"ruleId"`
	RuleName      string     `json:"ruleName"`
	WorkspaceID   string     `json:"workspaceId"`
	WorkspaceName string     `json:"workspaceName"`
	ResourceID    string     `json:"resourceId"`
	ResourceName  string     `json:"resourceName"`
	Severity      string     `json:"severity"`
	RaisedAt      time.Time  `json:"raisedAt"`
	RaiseValue    *float64   `json:"raiseValue"`
	Suspect       bool       `json:"suspect,omitempty"` // raised by a suspect reading
	ClearedAt     *time.Time `json:"clearedAt"`
	AckedAt       *time.Time `json:"ackedAt"`
	AckedBy       *string    `json:"ackedBy"`
	AckedByName   string     `json:"ackedByName,omitempty"`
	AckNote       string     `json:"ackNote,omitempty"`
	// Shelved is set while the alarm is set aside.
	Shelved *AlarmShelf `json:"shelved,omitempty"`
	// Unsure is set while the newest reading of an open alarm is bad, so that
	// nobody can tell whether it is over.
	Unsure bool `json:"unsure,omitempty"`
	// Silent is set for alarms that say that a device sends nothing.
	Silent bool `json:"silent,omitempty"`
	// About is set for alarms of official weather alerts.
	About *AlarmAbout `json:"about,omitempty"`
}

// AlarmAbout is what the official alert behind an alarm says.
type AlarmAbout struct {
	Source   string    `json:"source"`
	AlertID  string    `json:"alertId"`
	Issuer   string    `json:"issuer"`
	Headline string    `json:"headline,omitempty"`
	Text     string    `json:"text"`
	Area     string    `json:"area"`
	Until    time.Time `json:"until,omitzero"`
	URL      string    `json:"url,omitempty"`
}

// AlarmShelf is for how long an alarm is set aside, and why.
type AlarmShelf struct {
	ID     string    `json:"id"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
	SetBy  string    `json:"setBy"`
}

const alarmSelect = `SELECT a.id::text, a.rule_id::text, r.name, a.workspace_id::text, w.name, a.resource_id::text, res.name,
	a.severity, a.raised_at, a.raise_value, a.suspect, a.cleared_at, a.acked_at, a.acked_by::text, COALESCE(au.email, a.acked_name), a.ack_note,
	sh.id::text, sh.until, sh.reason, sh.set_by_name,
	a.cleared_at IS NULL AND r.spec->'condition'->>'op' <> 'silent' AND COALESCE(l.mark = 2, false), COALESCE(r.spec->'condition'->>'op' = 'silent', false), a.about
	FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id JOIN resources res ON res.id = a.resource_id JOIN workspaces w ON w.id = a.workspace_id
	LEFT JOIN users au ON au.id = a.acked_by
	LEFT JOIN alarm_shelves sh ON sh.rule_id = a.rule_id AND sh.resource_id = a.resource_id AND sh.until > now() AND a.cleared_at IS NULL
	LEFT JOIN stream_latest l ON a.cleared_at IS NULL AND l.resource_id = a.resource_id AND l.stream = r.spec->'source'->>'stream' `

func scanAlarm(r pgx.Row) (Alarm, error) {
	var a Alarm
	var id, reason, by *string
	var until *time.Time
	err := r.Scan(&a.ID, &a.RuleID, &a.RuleName, &a.WorkspaceID, &a.WorkspaceName, &a.ResourceID, &a.ResourceName,
		&a.Severity, &a.RaisedAt, &a.RaiseValue, &a.Suspect, &a.ClearedAt, &a.AckedAt, &a.AckedBy, &a.AckedByName, &a.AckNote,
		&id, &until, &reason, &by, &a.Unsure, &a.Silent, &a.About)
	if err == nil && id != nil {
		a.Shelved = &AlarmShelf{ID: *id, Until: *until, Reason: *reason, SetBy: *by}
	}
	return a, mapErr(err)
}

// OpenAlarms returns a rule's uncleared alarms by resource.
func (s *Store) OpenAlarms(ctx context.Context, ruleID string) (map[string]Alarm, error) {
	rows, err := s.db.Query(ctx, alarmSelect+`WHERE a.rule_id::text = $1 AND a.cleared_at IS NULL`, ruleID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alarm, error) { return scanAlarm(r) })
	out := map[string]Alarm{}
	for _, a := range list {
		out[a.ResourceID] = a
	}
	return out, err
}

// OpenAlarmsOn returns the uncleared alarms on some devices and assets.
func (s *Store) OpenAlarmsOn(ctx context.Context, ids []string) ([]Alarm, error) {
	rows, err := s.db.Query(ctx, alarmSelect+`WHERE a.resource_id = ANY($1::uuid[]) AND a.cleared_at IS NULL ORDER BY a.raised_at, a.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alarm, error) { return scanAlarm(r) })
}

// RaiseAlarm opens an alarm, which suspect says a suspect reading raised;
// ErrConflict if one is already open.
func (s *Store) RaiseAlarm(ctx context.Context, rule AlarmRule, resourceID, severity string, at time.Time, value *float64, suspect bool) (Alarm, error) {
	var id string
	err := s.db.QueryRow(ctx, `INSERT INTO alarms (rule_id, workspace_id, resource_id, severity, raised_at, raise_value, suspect)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (rule_id, resource_id) WHERE cleared_at IS NULL DO NOTHING
		RETURNING id::text`, rule.ID, rule.WorkspaceID, resourceID, severity, at, value, suspect).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Alarm{}, ErrConflict
	} else if err != nil {
		return Alarm{}, mapErr(err)
	}
	return s.alarmChanged(ctx, id)
}

// alarmChanged reloads an alarm and records a live change for its resource.
func (s *Store) alarmChanged(ctx context.Context, id string) (Alarm, error) {
	a, err := s.GetAlarm(ctx, id)
	if err == nil {
		s.touch(ChangeAlarm, a.ResourceID)
	}
	return a, err
}

// ClearAlarm closes an alarm; ErrConflict if it was closed already.
func (s *Store) ClearAlarm(ctx context.Context, id string, at time.Time) (Alarm, error) {
	tag, err := s.db.Exec(ctx, `UPDATE alarms SET cleared_at = $2 WHERE id = $1::uuid AND cleared_at IS NULL`, id, at)
	if err != nil {
		return Alarm{}, err
	}
	if tag.RowsAffected() == 0 {
		return Alarm{}, ErrConflict
	}
	return s.alarmChanged(ctx, id)
}

// AckAlarm records who acknowledged an alarm, and what they wrote (first ack
// wins).
func (s *Store) AckAlarm(ctx context.Context, id, userID, note string, at time.Time) (Alarm, error) {
	if _, err := s.db.Exec(ctx, `UPDATE alarms SET acked_at = $3, acked_by = $2, ack_note = $4 WHERE id::text = $1 AND acked_at IS NULL`, id, userID, at, note); err != nil {
		return Alarm{}, mapErr(err)
	}
	return s.alarmChanged(ctx, id)
}

// GetAlarm returns one alarm.
func (s *Store) GetAlarm(ctx context.Context, id string) (Alarm, error) {
	return scanAlarm(s.db.QueryRow(ctx, alarmSelect+`WHERE a.id = $1::uuid`, uid(id)))
}

// AlarmFilter narrows an alarm listing.
type AlarmFilter struct {
	Workspace string
	Below     bool // also the workspaces inside it, at any depth
	OpenOnly  bool
	Limit     int
}

// Alarms lists a workspace's alarms, newest first.
func (s *Store) Alarms(ctx context.Context, f AlarmFilter) ([]Alarm, error) {
	rows, err := s.db.Query(ctx, `WITH RECURSIVE tree AS (
			SELECT id FROM workspaces WHERE id::text = $1
			UNION SELECT c.id FROM workspaces c JOIN tree t ON c.parent_id = t.id WHERE $4
		) `+alarmSelect+`WHERE a.workspace_id IN (SELECT id FROM tree) AND (NOT $2 OR a.cleared_at IS NULL)
		ORDER BY a.raised_at DESC LIMIT $3`, f.Workspace, f.OpenOnly, f.Limit, f.Below)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alarm, error) { return scanAlarm(r) })
}
