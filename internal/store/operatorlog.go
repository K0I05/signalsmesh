package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Kinds of entries in the operator log.
const (
	LogAlarm       = "alarm"       // raised, cleared or acknowledged
	LogCommand     = "command"     // sent to a device
	LogTag         = "tag"         // a tag was added or removed
	LogShelf       = "shelf"       // an alarm was set aside, or came back
	LogNoteText    = "note"        // written by a person
	LogHandover    = "handover"    // a note for the next shift
	LogQuality     = "quality"     // someone trusted a sensor, or took it out of use
	LogCalibration = "calibration" // of an instrument
)

// OperatorLogKinds are all of them.
var OperatorLogKinds = []string{LogAlarm, LogCommand, LogTag, LogShelf, LogNoteText, LogHandover, LogQuality, LogCalibration}

// LogLine is one entry of the operator log.
type LogLine struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	Kind          string    `json:"kind"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
	DeviceID      *string   `json:"deviceId,omitempty"`
	DeviceName    string    `json:"deviceName,omitempty"`
	By            string    `json:"by,omitempty"` // empty: not by a person
	Text          string    `json:"text"`
	Severity      string    `json:"severity,omitempty"` // of an alarm
	Status        string    `json:"status,omitempty"`   // of a command, or what happened to an alarm
}

// logIn adds an entry to a workspace's log.
func (s *Store) logIn(ctx context.Context, ws, deviceID, deviceName string, at time.Time, kind, text, by string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO operator_log (workspace_id, resource_id, resource_name, at, kind, text, by_name)
		VALUES ($1::uuid, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7)`, ws, deviceID, deviceName, at, kind, text, by)
	return mapErr(err)
}

// logFor adds an entry about a device to the log of its owner.
func (s *Store) logFor(ctx context.Context, deviceID string, at time.Time, kind, text, by string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO operator_log (workspace_id, resource_id, resource_name, at, kind, text, by_name)
		SELECT owner_workspace, id, name, $2, $3, $4, $5 FROM resources WHERE id = $1::uuid`, deviceID, at, kind, text, by)
	return mapErr(err)
}

// WriteLog adds what a person wrote.
func (s *Store) WriteLog(ctx context.Context, ws, deviceID, deviceName, kind, text, by string, at time.Time) error {
	return s.logIn(ctx, ws, deviceID, deviceName, at, kind, text, by)
}

// LogQuery picks entries of the operator log, the newest first.
type LogQuery struct {
	Workspaces []string
	From, To   time.Time // [From, To)
	Kinds      []string  // empty: all
	DeviceID   string
	Devices    []string // nil: all
	Text       string   // in the text, or the name of a device or person
	After      string   // the cursor of an earlier page
	Limit      int
}

// Each source gives the same columns. Times are plain columns, so that the
// range is looked up in an index.
var logSources = []struct{ kind, sql string }{
	{LogAlarm, `SELECT 'ra' || a.id AS id, a.raised_at AS at, 'alarm' AS kind, a.workspace_id AS ws, a.resource_id AS dev, res.name AS dev_name, '' AS by_name,
		r.name AS text, a.severity AS severity, 'raised' AS status, a.raise_value AS num, NULL::jsonb AS params, '' AS extra
		FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id JOIN resources res ON res.id = a.resource_id`},
	{LogAlarm, `SELECT 'cl' || a.id AS id, a.cleared_at AS at, 'alarm' AS kind, a.workspace_id AS ws, a.resource_id AS dev, res.name AS dev_name, '' AS by_name,
		r.name AS text, a.severity AS severity, 'cleared' AS status, NULL::float8 AS num, NULL::jsonb AS params, '' AS extra
		FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id JOIN resources res ON res.id = a.resource_id WHERE a.cleared_at IS NOT NULL`},
	{LogAlarm, `SELECT 'ac' || a.id AS id, a.acked_at AS at, 'alarm' AS kind, a.workspace_id AS ws, a.resource_id AS dev, res.name AS dev_name, COALESCE(u.email, NULLIF(a.acked_name, ''), 'someone') AS by_name,
		r.name AS text, a.severity AS severity, 'acknowledged' AS status, NULL::float8 AS num, NULL::jsonb AS params, a.ack_note AS extra
		FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id JOIN resources res ON res.id = a.resource_id LEFT JOIN users u ON u.id = a.acked_by WHERE a.acked_at IS NOT NULL`},
	{LogCommand, `SELECT 'co' || c.id AS id, c.created_at AS at, 'command' AS kind, res.owner_workspace AS ws, c.resource_id AS dev, res.name AS dev_name, COALESCE(u.email, '') AS by_name,
		c.name AS text, '' AS severity, c.status AS status, NULL::float8 AS num, c.params AS params, concat_ws('. ', NULLIF(c.reason, ''), NULLIF(c.error, '')) AS extra
		FROM device_commands c JOIN resources res ON res.id = c.resource_id LEFT JOIN users u ON u.id = c.created_by WHERE c.rollout_id IS NULL`},
	{"", `SELECT 'lo' || o.id AS id, o.at AS at, o.kind AS kind, o.workspace_id AS ws, o.resource_id AS dev, o.resource_name AS dev_name, o.by_name AS by_name,
		o.text AS text, '' AS severity, '' AS status, NULL::float8 AS num, NULL::jsonb AS params, '' AS extra FROM operator_log o`},
}

// OperatorLog returns a page of the log, and the cursor for the next one if
// there is more.
func (s *Store) OperatorLog(ctx context.Context, q LogQuery) ([]LogLine, string, error) {
	kinds := q.Kinds
	if len(kinds) == 0 {
		kinds = OperatorLogKinds
	}
	wanted := map[string]bool{}
	for _, k := range kinds {
		wanted[k] = true
	}
	lastAt, lastID := q.To, ""
	if q.After != "" {
		at, id, ok := strings.Cut(q.After, "~")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil {
			return nil, "", &InvalidError{Msg: "after is not a cursor of this log"}
		}
		lastAt, lastID = t, id
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(q.Text)) + "%"
	var parts []string
	for _, src := range logSources {
		if src.kind != "" && !wanted[src.kind] {
			continue
		}
		parts = append(parts, `(SELECT * FROM (`+src.sql+`) x WHERE x.at >= $1 AND x.at <= $2 AND (x.at < $2 OR x.id < $3) AND x.ws = ANY($4::uuid[])
			AND x.kind = ANY($5) AND ($6::uuid[] IS NULL OR x.dev = ANY($6::uuid[])) AND ($7 = '%%' OR concat_ws(' ', x.text, x.dev_name, x.by_name, x.extra, x.params::text) ILIKE $7)
			ORDER BY x.at DESC, x.id DESC LIMIT $8)`)
	}
	devices := q.Devices
	if q.DeviceID != "" {
		devices = []string{q.DeviceID}
	}
	rows, err := s.db.Query(ctx, `SELECT l.id, l.at, l.kind, l.ws::text, w.name, l.dev::text, l.dev_name, l.by_name, l.text, l.severity, l.status, l.num, l.params, l.extra
		FROM (`+strings.Join(parts, " UNION ALL ")+`) l JOIN workspaces w ON w.id = l.ws ORDER BY l.at DESC, l.id DESC LIMIT $8`,
		q.From, lastAt, lastID, uids(q.Workspaces), kinds, uids(devices), like, q.Limit+1)
	if err != nil {
		return nil, "", err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (LogLine, error) {
		var l LogLine
		var num *float64
		var params json.RawMessage
		var extra string
		err := r.Scan(&l.ID, &l.At, &l.Kind, &l.WorkspaceID, &l.WorkspaceName, &l.DeviceID, &l.DeviceName, &l.By, &l.Text, &l.Severity, &l.Status, &num, &params, &extra)
		if num != nil {
			l.Text += fmt.Sprintf(" at %.6g", *num)
		}
		if p := string(params); p != "" && p != "{}" && p != "null" {
			if len(p) > 500 {
				p = strings.ToValidUTF8(p[:500], "") + "…"
			}
			l.Text += " " + p
		}
		if extra != "" {
			l.Text += ": " + extra
		}
		return l, err
	})
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > q.Limit {
		out = out[:q.Limit]
		last := out[len(out)-1]
		next = last.At.UTC().Format(time.RFC3339Nano) + "~" + last.ID
	}
	return out, next, nil
}

// LastHandover returns the newest handover note of a workspace, nil if none.
func (s *Store) LastHandover(ctx context.Context, workspaces []string, now time.Time) (*LogLine, error) {
	list, _, err := s.OperatorLog(ctx, LogQuery{Workspaces: workspaces, From: now.Add(-7 * 24 * time.Hour), To: now.Add(time.Minute), Kinds: []string{LogHandover}, Limit: 1})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}
