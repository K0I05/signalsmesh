package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// How an incident ended.
const (
	OutcomeResolved   = "resolved"
	OutcomeFalseAlarm = "false-alarm"
	OutcomeDuplicate  = "duplicate"
)

// Kinds of log entries.
const (
	LogNote   = "note"   // what a person wrote
	LogStatus = "status" // opened, a time was reached, closed
	LogChange = "change" // details were corrected
	LogAction = "action" // something was sent to a device or taken back
	LogTask   = "task"   // a task or call was done
	LogShare  = "share"  // another workspace may follow it, or no longer
)

// Incident is one event that people respond to.
type Incident struct {
	ID           string            `json:"id"`
	WorkspaceID  string            `json:"workspaceId"`
	Number       int               `json:"number"`
	Title        string            `json:"title"`
	Kind         string            `json:"kind"`
	Severity     string            `json:"severity"`
	Location     string            `json:"location"`
	Lanes        string            `json:"lanes"`
	Labels       map[string]string `json:"labels"`
	Lat          *float64          `json:"lat,omitempty"`
	Lon          *float64          `json:"lon,omitempty"`
	ResourceID   *string           `json:"resourceId,omitempty"`
	ResourceName string            `json:"resourceName,omitempty"`
	AlarmID      *string           `json:"alarmId,omitempty"`
	CreatedAt    time.Time         `json:"createdAt"`
	CreatedBy    string            `json:"createdBy"`
	StartedAt    time.Time         `json:"startedAt"`
	ConfirmedAt  *time.Time        `json:"confirmedAt,omitempty"`
	RespondedAt  *time.Time        `json:"respondedAt,omitempty"`
	LanesOpenAt  *time.Time        `json:"lanesOpenAt,omitempty"`
	ClearedAt    *time.Time        `json:"clearedAt,omitempty"`
	ClosedAt     *time.Time        `json:"closedAt,omitempty"`
	ClosedBy     string            `json:"closedBy,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
	// Active is how many devices do something for it now.
	Active int `json:"active"`
}

// IncidentTask is something to do, or someone to call.
type IncidentTask struct {
	ID       string          `json:"id"`
	PlanName string          `json:"planName,omitempty"`
	Title    string          `json:"title"`
	Contact  json.RawMessage `json:"contact,omitempty"`
	DoneAt   *time.Time      `json:"doneAt,omitempty"`
	DoneBy   string          `json:"doneBy,omitempty"`
	Result   string          `json:"result,omitempty"`
}

// IncidentAction is a command that was sent to a device for an incident.
// With Undo it stays in effect, and is kept up, until it is ended.
type IncidentAction struct {
	ID         string           `json:"id"`
	IncidentID string           `json:"-"`
	PlanName   string           `json:"planName,omitempty"`
	Title      string           `json:"title"`
	DeviceID   *string          `json:"deviceId,omitempty"`
	DeviceName string           `json:"deviceName"`
	Command    string           `json:"command"`
	Params     json.RawMessage  `json:"params"`
	Undo       json.RawMessage  `json:"undo,omitempty"`
	TTL        time.Duration    `json:"-"`
	Lasts      time.Duration    `json:"-"`
	CreatedAt  time.Time        `json:"createdAt"`
	UserID     *string          `json:"-"`
	CreatedBy  string           `json:"createdBy"`
	SentAt     time.Time        `json:"sentAt"`
	Renewals   int              `json:"renewals"`
	LastsUntil *time.Time       `json:"lastsUntil,omitempty"`
	EndedAt    *time.Time       `json:"endedAt,omitempty"`
	EndedBy    string           `json:"endedBy,omitempty"`
	EndReason  string           `json:"endReason,omitempty"`
	Sent       *ApprovalCommand `json:"sent,omitempty"`
	End        *ApprovalCommand `json:"end,omitempty"`
}

// IncidentEntry is a line of an incident's log.
type IncidentEntry struct {
	ID   int64     `json:"id"`
	At   time.Time `json:"at"`
	By   string    `json:"by,omitempty"` // empty when no person did it
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	// Shared is whether those the incident is shared with see it.
	Shared bool `json:"shared,omitempty"`
	// FromWorkspace and From are who wrote it, when that is one of them.
	FromWorkspace *string `json:"-"`
	From          string  `json:"from,omitempty"`
}

// isActive picks the actions a that devices still carry out.
const isActive = `a.ended_at IS NULL AND a.undo IS NOT NULL`

const incidentCols = `i.id::text, i.workspace_id::text, i.number, i.title, i.kind, i.severity, i.location, i.lanes, i.labels, i.lat, i.lon,
	i.resource_id::text, i.resource_name, i.alarm_id::text, i.created_at, i.created_by_name, i.started_at, i.confirmed_at, i.responded_at,
	i.lanes_open_at, i.cleared_at, i.closed_at, i.closed_by_name, i.outcome,
	(SELECT count(DISTINCT a.device_id) FROM incident_actions a WHERE a.incident_id = i.id AND ` + isActive + `)`

func scanIncident(r pgx.Row) (Incident, error) {
	var i Incident
	err := r.Scan(&i.ID, &i.WorkspaceID, &i.Number, &i.Title, &i.Kind, &i.Severity, &i.Location, &i.Lanes, &i.Labels, &i.Lat, &i.Lon,
		&i.ResourceID, &i.ResourceName, &i.AlarmID, &i.CreatedAt, &i.CreatedBy, &i.StartedAt, &i.ConfirmedAt, &i.RespondedAt,
		&i.LanesOpenAt, &i.ClearedAt, &i.ClosedAt, &i.ClosedBy, &i.Outcome, &i.Active)
	return i, mapErr(err)
}

// commandJSON is the command whose ID is in a column of incident_actions a.
func commandJSON(id string) string {
	return `(SELECT jsonb_build_object('id', c.id, 'deviceId', c.resource_id, 'status', c.status, 'doneAt', c.done_at,
		'error', c.error, 'result', c.result) FROM device_commands c WHERE c.id = a.` + id + `)`
}

var actionCols = `a.id::text, a.incident_id::text, a.plan_name, a.title, a.device_id::text, a.device_name, a.command, a.params, a.undo,
	a.ttl_seconds, a.lasts_seconds, a.created_at, a.created_by::text, a.created_by_name, a.sent_at, a.renewals, a.lasts_until, a.ended_at,
	a.ended_by_name, a.end_reason, ` + commandJSON("command_id") + `, ` + commandJSON("end_command_id")

func scanAction(r pgx.Row) (IncidentAction, error) {
	var a IncidentAction
	var ttl, lasts int
	err := r.Scan(&a.ID, &a.IncidentID, &a.PlanName, &a.Title, &a.DeviceID, &a.DeviceName, &a.Command, &a.Params, &a.Undo, &ttl, &lasts,
		&a.CreatedAt, &a.UserID, &a.CreatedBy, &a.SentAt, &a.Renewals, &a.LastsUntil, &a.EndedAt, &a.EndedBy, &a.EndReason, &a.Sent, &a.End)
	a.TTL, a.Lasts = time.Duration(ttl)*time.Second, time.Duration(lasts)*time.Second
	return a, mapErr(err)
}

func (s *Store) actions(ctx context.Context, sql string, args ...any) ([]IncidentAction, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (IncidentAction, error) { return scanAction(r) })
}

// touchIncident tells open pages that an incident, or what it does to
// devices, changed.
func (s *Store) touchIncident(id string, actions ...IncidentAction) {
	s.touch(ChangeIncident, id)
	for _, a := range actions {
		if a.DeviceID != nil {
			s.touch(ChangeApproval, *a.DeviceID) // the holds on it
		}
	}
}

// log writes a line. What happened is also for those the incident is shared
// with; what was done and written about it is not.
func (s *Store) log(ctx context.Context, incident string, at time.Time, by, kind, text string) error {
	return s.logEntry(ctx, incident, IncidentEntry{At: at, By: by, Kind: kind, Text: text, Shared: kind == LogStatus || kind == LogChange})
}

func (s *Store) logEntry(ctx context.Context, incident string, e IncidentEntry) error {
	_, err := s.db.Exec(ctx, `INSERT INTO incident_log (incident_id, at, by_name, kind, text, shared, from_workspace, from_name)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)`, incident, e.At, e.By, e.Kind, e.Text, e.Shared, e.FromWorkspace, e.From)
	return err
}

// CreateIncident opens an incident. ErrConflict means that the alarm it is
// about has an open one already.
func (s *Store) CreateIncident(ctx context.Context, i Incident) (Incident, error) {
	var out Incident
	err := s.InTx(ctx, func(tx *Store) error {
		// One at a time, so that every one gets the next number.
		if _, err := tx.db.Exec(ctx, `SELECT 1 FROM workspaces WHERE id = $1::uuid FOR NO KEY UPDATE`, uid(i.WorkspaceID)); err != nil {
			return err
		}
		var id string
		if err := tx.db.QueryRow(ctx, `INSERT INTO incidents (workspace_id, number, title, kind, severity, location, lanes, labels, lat, lon,
				resource_id, resource_name, alarm_id, created_at, created_by_name, started_at)
			VALUES ($1, (SELECT COALESCE(max(number), 0) + 1 FROM incidents WHERE workspace_id = $1), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING id::text`, i.WorkspaceID, i.Title, i.Kind, i.Severity, i.Location, i.Lanes, labelsJSON(i.Labels), i.Lat, i.Lon,
			i.ResourceID, i.ResourceName, i.AlarmID, i.CreatedAt, i.CreatedBy, i.StartedAt).Scan(&id); err != nil {
			return mapErr(err)
		}
		if err := tx.log(ctx, id, i.CreatedAt, i.CreatedBy, LogStatus, "Opened"); err != nil {
			return err
		}
		var err error
		out, err = tx.GetIncident(ctx, id)
		return err
	})
	if err == nil {
		s.touchIncident(out.ID)
	}
	return out, err
}

// GetIncident returns one incident.
func (s *Store) GetIncident(ctx context.Context, id string) (Incident, error) {
	return scanIncident(s.db.QueryRow(ctx, `SELECT `+incidentCols+` FROM incidents i WHERE i.id = $1::uuid`, uid(id)))
}

// Incidents lists the incidents of workspaces, open or closed, the newest first.
func (s *Store) Incidents(ctx context.Context, workspaces []string, open bool, limit int) ([]Incident, error) {
	rows, err := s.db.Query(ctx, `SELECT `+incidentCols+` FROM incidents i WHERE i.workspace_id = ANY($1::uuid[]) AND (i.closed_at IS NULL) = $2
		ORDER BY i.created_at DESC, i.number DESC LIMIT $3`, uids(workspaces), open, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Incident, error) { return scanIncident(r) })
}

// IncidentActions lists what was sent for an incident, the oldest first.
func (s *Store) IncidentActions(ctx context.Context, id string) ([]IncidentAction, error) {
	return s.actions(ctx, `SELECT `+actionCols+` FROM incident_actions a WHERE a.incident_id = $1::uuid ORDER BY a.seq`, uid(id))
}

// IncidentTasks lists an incident's tasks and calls.
func (s *Store) IncidentTasks(ctx context.Context, id string) ([]IncidentTask, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, plan_name, title, contact, done_at, done_by_name, result FROM incident_tasks
		WHERE incident_id = $1::uuid ORDER BY seq`, uid(id))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IncidentTask])
}

// IncidentLog lists what happened, the oldest first.
func (s *Store) IncidentLog(ctx context.Context, id string) ([]IncidentEntry, error) {
	rows, err := s.db.Query(ctx, `SELECT id, at, by_name, kind, text, shared, from_workspace::text, from_name FROM incident_log WHERE incident_id = $1::uuid ORDER BY id`, uid(id))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IncidentEntry])
}

// ChangeIncident has fn change an open incident while nobody else does, and
// logs what fn says about it. ErrNotFound means that it is closed or gone.
func (s *Store) ChangeIncident(ctx context.Context, id, by string, now time.Time, fn func(*Incident) (entries []IncidentEntry, err error)) (Incident, error) {
	var out Incident
	err := s.InTx(ctx, func(tx *Store) error {
		i, err := tx.lockIncident(ctx, id)
		if err != nil {
			return err
		}
		entries, err := fn(&i)
		if err != nil {
			return err
		}
		if _, err := tx.db.Exec(ctx, `UPDATE incidents SET title = $2, kind = $3, severity = $4, location = $5, lanes = $6, labels = $7, lat = $8, lon = $9,
				started_at = $10, confirmed_at = $11, responded_at = $12, lanes_open_at = $13, cleared_at = $14 WHERE id = $1::uuid`,
			id, i.Title, i.Kind, i.Severity, i.Location, i.Lanes, labelsJSON(i.Labels), i.Lat, i.Lon,
			i.StartedAt, i.ConfirmedAt, i.RespondedAt, i.LanesOpenAt, i.ClearedAt); err != nil {
			return mapErr(err)
		}
		for _, e := range entries {
			if err := tx.log(ctx, id, now, by, e.Kind, e.Text); err != nil {
				return err
			}
		}
		out, err = tx.GetIncident(ctx, id)
		return err
	})
	if err == nil {
		s.touchIncident(id)
	}
	return out, err
}

// lockIncident returns an open incident that stays open until the
// transaction is over.
func (s *Store) lockIncident(ctx context.Context, id string) (Incident, error) {
	return scanIncident(s.db.QueryRow(ctx, `SELECT `+incidentCols+` FROM incidents i WHERE i.id = $1::uuid AND i.closed_at IS NULL FOR NO KEY UPDATE`, uid(id)))
}

// AddNote writes a line into the log, also of a closed incident.
func (s *Store) AddNote(ctx context.Context, id string, e IncidentEntry) error {
	e.Kind = LogNote
	err := s.logEntry(ctx, id, e)
	if err == nil {
		s.touchIncident(id)
	}
	return mapErr(err)
}

// Response is what a person sends and plans to do for an incident.
type Response struct {
	PlanName string
	Actions  []IncidentAction
	Tasks    []IncidentTask
	UserID   string
	User     string
}

// kept says of which stream of a device a command is, so that a later one
// takes its place.
func kept(params json.RawMessage) string {
	var p struct {
		Stream string `json:"stream"`
	}
	_ = json.Unmarshal(params, &p)
	return p.Stream
}

// Respond sends commands to devices for an incident, all or none, and adds
// tasks. What the same or another incident did there before is replaced.
func (s *Store) Respond(ctx context.Context, id string, r Response, now time.Time) error {
	var touched []IncidentAction
	others := map[string]bool{}
	err := s.InTx(ctx, func(tx *Store) error {
		i, err := tx.lockIncident(ctx, id)
		if err != nil {
			return err
		}
		if r.PlanName != "" {
			if err := tx.log(ctx, id, now, r.User, LogAction, "Used the plan "+r.PlanName); err != nil {
				return err
			}
		}
		var devices []string
		for _, a := range r.Actions {
			devices = append(devices, *a.DeviceID)
		}
		// As with a hold: nothing automatic slips out once this has begun.
		if err := tx.lockTargets(ctx, devices, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		for _, a := range r.Actions {
			old, err := tx.actions(ctx, `UPDATE incident_actions a SET ended_at = $1, ended_by_name = $2, end_reason = $3
				WHERE `+isActive+` AND a.device_id = $4::uuid AND a.command = $5 AND COALESCE(a.params->>'stream', '') = $6 RETURNING `+actionCols,
				now, r.User, fmt.Sprintf("replaced for incident %d", i.Number), a.DeviceID, a.Command, kept(a.Params))
			if err != nil {
				return err
			}
			for _, o := range old {
				if o.IncidentID != id && !others[o.IncidentID] {
					others[o.IncidentID] = true
					if err := tx.log(ctx, o.IncidentID, now, r.User, LogAction, fmt.Sprintf("%s: %s was replaced for incident %d", o.Title, o.DeviceName, i.Number)); err != nil {
						return err
					}
				}
			}
			undo, lasts := undoOf(a.Command, a.Params, a.Undo)
			if string(undo) == "null" {
				undo = nil
			}
			c, err := tx.CreateCommand(ctx, Command{ResourceID: *a.DeviceID, Name: a.Command, Params: a.Params, CreatedBy: &r.UserID}, a.TTL)
			if err != nil {
				return err
			}
			if _, err := tx.db.Exec(ctx, `INSERT INTO incident_actions (incident_id, plan_name, title, device_id, device_name, command, params, undo,
					ttl_seconds, lasts_seconds, created_at, created_by, created_by_name, command_id, sent_at, lasts_until)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $11, $15)`,
				id, r.PlanName, a.Title, a.DeviceID, a.DeviceName, a.Command, a.Params, undo, int(a.TTL.Seconds()), int(lasts.Seconds()),
				now, r.UserID, r.User, c.ID, until(now, lasts)); err != nil {
				return mapErr(err)
			}
			if err := tx.log(ctx, id, now, r.User, LogAction, fmt.Sprintf("%s: sent to %s", a.Title, a.DeviceName)); err != nil {
				return err
			}
			touched = append(touched, a)
		}
		for _, t := range r.Tasks {
			if err := tx.addTask(ctx, id, t); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.touchIncident(id, touched...)
		for o := range others {
			s.touchIncident(o)
		}
	}
	return err
}

func until(now time.Time, lasts time.Duration) *time.Time {
	if lasts <= 0 {
		return nil
	}
	t := now.Add(lasts)
	return &t
}

func (s *Store) addTask(ctx context.Context, id string, t IncidentTask) error {
	_, err := s.db.Exec(ctx, `INSERT INTO incident_tasks (incident_id, plan_name, title, contact) VALUES ($1::uuid, $2, $3, $4)`, id, t.PlanName, t.Title, t.Contact)
	return mapErr(err)
}

// AddTask adds something to do to an open incident.
func (s *Store) AddTask(ctx context.Context, id string, t IncidentTask) error {
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.lockIncident(ctx, id); err != nil {
			return err
		}
		return tx.addTask(ctx, id, t)
	})
	if err == nil {
		s.touchIncident(id)
	}
	return err
}

// FinishTask marks a task of an open incident as done, or not done after all.
func (s *Store) FinishTask(ctx context.Context, id, task string, done bool, result, by string, now time.Time) error {
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.lockIncident(ctx, id); err != nil {
			return err
		}
		var at *time.Time
		who := ""
		if done {
			at, who = &now, by
		} else {
			result = ""
		}
		var title string
		var contact json.RawMessage
		if err := tx.db.QueryRow(ctx, `UPDATE incident_tasks SET done_at = $3, done_by_name = $4, result = $5
			WHERE id = $2::uuid AND incident_id = $1::uuid RETURNING title, contact`, id, uid(task), at, who, result).Scan(&title, &contact); err != nil {
			return mapErr(err)
		}
		text := "Done: " + title
		if contact != nil {
			text = "Called " + title
		}
		if !done {
			text = "Not done after all: " + title
		}
		if result != "" {
			text += ". " + result
		}
		return tx.log(ctx, id, now, by, LogTask, text)
	})
	if err == nil {
		s.touchIncident(id)
	}
	return err
}

// EndActions takes back what an incident did to devices: the actions with
// the IDs, or all that are in effect when ids is nil. It returns them.
func (s *Store) EndActions(ctx context.Context, id string, ids []string, user, userID, reason string, now time.Time) ([]IncidentAction, error) {
	var ended []IncidentAction
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.lockIncident(ctx, id); err != nil {
			return err
		}
		var err error
		ended, err = tx.endActions(ctx, id, ids, user, userID, reason, now)
		return err
	})
	if err == nil {
		s.touchIncident(id, ended...)
	}
	return ended, err
}

func (s *Store) endActions(ctx context.Context, id string, ids []string, user, userID, reason string, now time.Time) ([]IncidentAction, error) {
	// The state first, in the same order as SendAutomatic: what waited for the
	// devices to be free tries again. If they are not, it finds that out.
	if _, err := s.db.Exec(ctx, `UPDATE automation_state SET retry_at = $1 WHERE retry_at > $1
		AND EXISTS (SELECT 1 FROM incident_actions a WHERE a.incident_id = $2::uuid AND `+isActive+` AND ($3::uuid[] IS NULL OR a.id = ANY($3::uuid[])))`,
		now, id, uids(ids)); err != nil {
		return nil, err
	}
	if err := s.giveBack(ctx, `a.incident_id = $2::uuid AND `+isActive+` AND ($3::uuid[] IS NULL OR a.id = ANY($3::uuid[]))`, now, id, uids(ids)); err != nil {
		return nil, err
	}
	list, err := s.actions(ctx, `UPDATE incident_actions a SET ended_at = $1, ended_by_name = $2, end_reason = $3
		WHERE a.incident_id = $4::uuid AND `+isActive+` AND ($5::uuid[] IS NULL OR a.id = ANY($5::uuid[])) RETURNING `+actionCols, now, user, reason, id, uids(ids))
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.DeviceID == nil {
			continue
		}
		// Not answered yet: no longer needed, and not to be delivered again later.
		if a.Sent != nil {
			if _, err := s.db.Exec(ctx, `UPDATE device_commands SET status = 'cancelled', done_at = now()
				WHERE id = $1::uuid AND status IN ('queued', 'sent')`, a.Sent.ID); err != nil {
				return nil, err
			}
		}
		ttl := 24 * time.Hour
		if a.LastsUntil != nil {
			ttl = min(ttl, max(time.Minute, a.LastsUntil.Sub(now)))
		}
		c, err := s.CreateCommand(ctx, Command{ResourceID: *a.DeviceID, Name: a.Command, Params: a.Undo, CreatedBy: &userID}, ttl)
		if IsBlocked(err) {
			// The incident lets go of it all the same; who tagged it decides.
			if err := s.log(ctx, id, now, user, LogAction, fmt.Sprintf("%s: not taken back on %s. %s", a.Title, a.DeviceName, err)); err != nil {
				return nil, err
			}
			continue
		} else if err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(ctx, `UPDATE incident_actions SET end_command_id = $2::uuid WHERE id = $1::uuid`, a.ID, c.ID); err != nil {
			return nil, err
		}
		text := fmt.Sprintf("%s: taken back on %s", a.Title, a.DeviceName)
		if reason != "" {
			text += ". " + reason
		}
		if err := s.log(ctx, id, now, user, LogAction, text); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// giveBack has automations fire again, without waiting for their cooldown,
// when an incident took the place of what they have in effect on a device and
// is done with it. Their conditions still decide whether it is needed. picked
// says which actions a of incidents are over; $1 is now.
func (s *Store) giveBack(ctx context.Context, picked string, args ...any) error {
	_, err := s.db.Exec(ctx, `UPDATE automation_state SET retry_at = $1 WHERE (automation_id, resource_id) IN (
		SELECT p.automation_id, p.resource_id FROM incident_actions a, LATERAL (SELECT a.* FROM approvals a WHERE `+isLive+`) p
		WHERE `+picked+` AND p.targets @> jsonb_build_array(jsonb_build_object('id', a.device_id::text)) AND p.decided_at <= a.created_at
			AND p.command = a.command AND COALESCE(p.sent_params->>'stream', '') = COALESCE(a.params->>'stream', ''))`, args...)
	return err
}

// CloseIncident ends an incident and everything it does to devices.
// ErrNotFound means that it is closed already.
func (s *Store) CloseIncident(ctx context.Context, id, outcome, note, user, userID string, now time.Time) (Incident, []IncidentAction, error) {
	var out Incident
	var ended []IncidentAction
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.lockIncident(ctx, id); err != nil {
			return err
		}
		var err error
		if ended, err = tx.endActions(ctx, id, nil, user, userID, "", now); err != nil {
			return err
		}
		if _, err := tx.db.Exec(ctx, `UPDATE incidents SET closed_at = $2, closed_by_name = $3, outcome = $4 WHERE id = $1::uuid`, id, now, user, outcome); err != nil {
			return err
		}
		text := map[string]string{OutcomeResolved: "Closed", OutcomeFalseAlarm: "Closed as a false alarm", OutcomeDuplicate: "Closed as a duplicate"}[outcome]
		if err := tx.log(ctx, id, now, user, LogStatus, text); err != nil {
			return err
		}
		if note != "" { // a line of its own, as others may see that it was closed
			if err := tx.log(ctx, id, now, user, LogNote, note); err != nil {
				return err
			}
		}
		out, err = tx.GetIncident(ctx, id)
		return err
	})
	if err == nil {
		s.touchIncident(id, ended...)
	}
	return out, ended, err
}

// ReopenIncident opens a closed incident again. What was taken back stays
// so. ErrNotFound means that it is open, ErrConflict that its alarm has
// another open incident by now.
func (s *Store) ReopenIncident(ctx context.Context, id, user string, now time.Time) (Incident, error) {
	var out Incident
	err := s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `UPDATE incidents SET closed_at = NULL, closed_by_name = '', outcome = '' WHERE id = $1::uuid AND closed_at IS NOT NULL`, uid(id))
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := tx.log(ctx, id, now, user, LogStatus, "Opened again"); err != nil {
			return err
		}
		out, err = tx.GetIncident(ctx, id)
		return err
	})
	if err == nil {
		s.touchIncident(id)
	}
	return out, err
}

// newer is a later command for the same thing on the device of an action a,
// whose command is c. Those that only take back something else do not count.
const newer = `FROM device_commands n WHERE n.resource_id = a.device_id AND n.name = a.command AND n.id <> c.id AND n.created_at > c.created_at
	AND COALESCE(n.params->>'stream', '') = COALESCE(a.params->>'stream', '')
	AND NOT COALESCE(jsonb_typeof(n.params->'value') = 'object' AND n.params->'value' ? 'replaces', false)`

// KeepUp has what incidents did to devices go on for as long as they are
// open: it sends again what would soon run out. After unattended without
// anyone working on the incident it lets that run out. It ends what never
// worked, what a later command took the place of, and what has run out.
func (s *Store) KeepUp(ctx context.Context, now time.Time, unattended time.Duration) error {
	failed, err := s.actions(ctx, `UPDATE incident_actions a SET ended_at = $1, end_reason = CASE c.status WHEN 'failed' THEN 'the device refused it' ELSE 'the device did not answer in time' END
		FROM device_commands c WHERE c.id = a.command_id AND `+isActive+` AND a.renewals = 0 AND c.status IN ('failed', 'expired') RETURNING `+actionCols, now)
	if err != nil {
		return err
	}
	gone, err := s.actions(ctx, `UPDATE incident_actions a SET ended_at = $1, end_reason = 'something else was sent there since'
		FROM device_commands c WHERE c.id = a.command_id AND `+isActive+` AND EXISTS (SELECT 1 `+newer+` AND n.status = 'succeeded') RETURNING `+actionCols, now)
	if err != nil {
		return err
	}
	over, err := s.actions(ctx, `UPDATE incident_actions a SET ended_at = $1, end_reason = 'its time was up' WHERE `+isActive+` AND a.lasts_until <= $1 RETURNING `+actionCols, now)
	if err != nil {
		return err
	}
	if len(over) > 0 {
		ids := make([]string, len(over))
		for n, a := range over {
			ids[n] = a.ID
		}
		if err := s.giveBack(ctx, `a.id = ANY($2::uuid[])`, now, uids(ids)); err != nil {
			return err
		}
	}
	for n, a := range slices.Concat(failed, gone, over) {
		what := "no longer on"
		if n < len(failed) {
			what = "did not work on"
		}
		if err := s.log(ctx, a.IncidentID, now, "", LogAction, fmt.Sprintf("%s: %s %s, %s", a.Title, what, a.DeviceName, a.EndReason)); err != nil {
			return err
		}
		s.touchIncident(a.IncidentID, a)
	}
	// Early enough that a device that is away for a moment gets it in time.
	due, err := s.actions(ctx, `SELECT `+actionCols+` FROM incident_actions a JOIN device_commands c ON c.id = a.command_id JOIN incidents i ON i.id = a.incident_id
		WHERE `+isActive+` AND i.closed_at IS NULL AND a.lasts_seconds > 0
			AND (c.status = 'succeeded' AND a.lasts_until - LEAST(interval '10 minutes', a.lasts_seconds * interval '1 second' / 3) <= $1
				OR a.renewals > 0 AND c.status IN ('failed', 'expired') AND a.sent_at <= $1 - interval '1 minute')
			AND NOT EXISTS (SELECT 1 `+newer+` AND n.status IN ('queued', 'sent'))
			AND (SELECT max(l.at) FROM incident_log l WHERE l.incident_id = i.id AND l.by_name <> '' AND l.from_workspace IS NULL) > $2`, now, now.Add(-unattended))
	if err != nil {
		return err
	}
	for _, a := range due {
		if err := s.renew(ctx, a, now); err != nil && !errors.Is(err, ErrNotFound) && !IsBlocked(err) {
			return err
		}
	}
	return nil
}

// renew sends an action again. A sign takes it only if it still shows that
// message, so that nothing more urgent is replaced.
func (s *Store) renew(ctx context.Context, a IncidentAction, now time.Time) error {
	params, err := again(a.Params)
	if err != nil {
		return err
	}
	err = s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.lockIncident(ctx, a.IncidentID); err != nil {
			return err
		}
		c, err := tx.CreateCommand(ctx, Command{ResourceID: *a.DeviceID, Name: a.Command, Params: params, CreatedBy: a.UserID}, min(a.TTL, a.Lasts))
		if err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `UPDATE incident_actions a SET command_id = $2::uuid, sent_at = $3, renewals = renewals + 1, lasts_until = $4
			WHERE a.id = $1::uuid AND `+isActive, a.ID, c.ID, now, until(now, a.Lasts))
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound // someone just took it back
		}
		return err
	})
	if err == nil {
		s.touchIncident(a.IncidentID)
	}
	return err
}

// again is the params to send a command a second time with.
func again(params json.RawMessage) (json.RawMessage, error) {
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil || p["stream"] != "message" {
		return params, err
	}
	value, _ := p["value"].(map[string]any)
	if text, ok := p["value"].(string); ok {
		value = map[string]any{"text": text}
	}
	text, _ := value["text"].(string)
	if text == "" {
		text, _ = value["multi"].(string)
	}
	if text == "" {
		return params, nil
	}
	value["replaces"] = text
	p["value"] = value
	return json.Marshal(p)
}

// ---- Response plans ----

// ResponsePlan is a prepared response; Spec is decoded by the engine.
type ResponsePlan struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Spec        json.RawMessage `json:"spec"`
	Enabled     bool            `json:"enabled"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

const planCols = `id::text, workspace_id::text, name, spec, enabled, updated_at`

func scanPlan(r pgx.Row) (ResponsePlan, error) {
	var p ResponsePlan
	err := r.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Spec, &p.Enabled, &p.UpdatedAt)
	return p, mapErr(err)
}

// ResponsePlans lists the plans of the workspaces.
func (s *Store) ResponsePlans(ctx context.Context, workspaces []string) ([]ResponsePlan, error) {
	rows, err := s.db.Query(ctx, `SELECT `+planCols+` FROM response_plans WHERE workspace_id = ANY($1::uuid[]) ORDER BY name, id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ResponsePlan, error) { return scanPlan(r) })
}

// GetResponsePlan returns one plan.
func (s *Store) GetResponsePlan(ctx context.Context, id string) (ResponsePlan, error) {
	return scanPlan(s.db.QueryRow(ctx, `SELECT `+planCols+` FROM response_plans WHERE id = $1::uuid`, uid(id)))
}

// CreateResponsePlan inserts a plan.
func (s *Store) CreateResponsePlan(ctx context.Context, p ResponsePlan) (ResponsePlan, error) {
	return scanPlan(s.db.QueryRow(ctx, `INSERT INTO response_plans (workspace_id, name, spec, enabled) VALUES ($1, $2, $3, $4) RETURNING `+planCols,
		p.WorkspaceID, p.Name, p.Spec, p.Enabled))
}

// UpdateResponsePlan replaces a plan's name, spec and enabled flag.
func (s *Store) UpdateResponsePlan(ctx context.Context, p ResponsePlan) (ResponsePlan, error) {
	return scanPlan(s.db.QueryRow(ctx, `UPDATE response_plans SET name = $2, spec = $3, enabled = $4, updated_at = now() WHERE id = $1::uuid RETURNING `+planCols,
		p.ID, p.Name, p.Spec, p.Enabled))
}

// DeleteResponsePlan removes a plan. Incidents keep what they took from it.
func (s *Store) DeleteResponsePlan(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM response_plans WHERE id = $1::uuid`, uid(id))
	return err
}
