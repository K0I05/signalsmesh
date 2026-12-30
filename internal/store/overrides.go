package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// What an automation did stays in effect, "live", from when it was sent until
// it is taken back or its time is up. Only what can be taken back counts.
const isLive = `a.status IN ('approved', 'sent') AND a.undo IS NOT NULL AND a.ended_at IS NULL
	AND (a.lasts_until IS NULL OR a.lasts_until > $1)`

// defaultMinutes is how long a message stays on a sign, and a beacon flashes,
// unless the command says so.
const defaultMinutes = 60

// undoOf works out how to take back a command, nil when it can't be, and how
// long what it does lasts, 0 for no end. A sign message is taken back by a
// blank one that leaves alone anything else the sign shows by then, and a
// beacon goes off for the reason that the command gave, not for others.
func undoOf(command string, params, given json.RawMessage) (json.RawMessage, time.Duration) {
	var p struct {
		Stream string `json:"stream"`
		Value  any    `json:"value"`
	}
	if command != "write" || json.Unmarshal(params, &p) != nil {
		return given, 0
	}
	value, _ := p.Value.(map[string]any)
	minutes, timed := value["minutes"].(float64)
	if on, _ := value["on"].(bool); on && p.Stream == "beacon" {
		if !timed {
			minutes = defaultMinutes
		}
		if given == nil {
			reason, _ := value["reason"].(string)
			if strings.TrimSpace(reason) == "" {
				reason = "command" // as smedge calls it
			}
			given, _ = json.Marshal(map[string]any{"stream": "beacon", "value": map[string]any{"on": false, "reason": reason}})
		}
		return given, time.Duration(minutes * float64(time.Minute))
	}
	if p.Stream != "message" {
		return given, time.Duration(minutes * float64(time.Minute))
	}
	text, _ := p.Value.(string)
	if value != nil {
		if text, _ = value["text"].(string); text == "" {
			text, _ = value["multi"].(string)
		}
	}
	if text == "" {
		return nil, 0 // it blanked the sign
	}
	if !timed {
		minutes = defaultMinutes
	}
	if given == nil {
		blank := map[string]any{"text": "", "replaces": text}
		if n, ok := value["priority"]; ok {
			blank["priority"] = n
		}
		given, _ = json.Marshal(map[string]any{"stream": "message", "value": blank})
	}
	return given, time.Duration(minutes * float64(time.Minute))
}

// send sends an approval's command to its targets as sent_params has it, and
// notes how it ends. What the same step sent there before is superseded.
func (s *Store) send(ctx context.Context, a Approval, now time.Time) error {
	ids, targets, reached := []string{}, []string{}, []ApprovalTarget{}
	var blocked error
	for _, t := range a.Targets {
		c, err := s.CreateCommand(ctx, Command{ResourceID: t.ID, Name: a.Command, Params: a.SentParams, CreatedBy: a.DecidedBy}, a.TTL)
		if IsBlocked(err) {
			blocked = err // tagged since it was asked: the others still get it
			continue
		} else if err != nil {
			return err
		}
		ids, targets, reached = append(ids, c.ID), append(targets, t.ID), append(reached, t)
	}
	if len(ids) == 0 && blocked != nil {
		return blocked
	}
	if _, err := s.db.Exec(ctx, `UPDATE approvals a SET ended_at = $1, end_reason = 'sent again'
		WHERE `+isLive+` AND a.automation_id = $2::uuid AND a.resource_id = $3::uuid AND a.step = $4 AND a.id <> $5::uuid
			AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(a.targets) t WHERE t->>'id' <> ALL($6::text[]))`,
		now, a.AutomationID, a.ResourceID, a.Step, a.ID, targets); err != nil {
		return err
	}
	if a.AutomationID == nil && a.AskedByName != "" {
		// A person's own changes to one setpoint follow each other.
		if _, err := s.db.Exec(ctx, `UPDATE approvals a SET ended_at = $1, end_reason = 'changed again'
			WHERE `+isLive+` AND a.automation_id IS NULL AND a.asked_by_name <> '' AND a.id <> $2::uuid AND a.targets @> $3
				AND a.command = $4 AND a.sent_params->>'stream' = $5::jsonb->>'stream'`, now, a.ID, sameTarget(targets[0]), a.Command, a.SentParams); err != nil {
			return err
		}
	}
	undo, lasts := undoOf(a.Command, a.SentParams, a.Undo)
	if a.BackAt == nil && a.AskedByName != "" {
		undo = nil // it is meant to stay
	}
	var until *time.Time
	if lasts > 0 {
		t := now.Add(lasts)
		until = &t
	}
	_, err := s.db.Exec(ctx, `UPDATE approvals SET command_ids = $2::uuid[], undo = $3, lasts_until = $4, targets = $5 WHERE id = $1::uuid`, a.ID, ids, undo, until, reached)
	return err
}

// lockTargets has sending to devices automatically and putting them on hold
// wait for each other, so that nothing slips out after a hold began.
func (s *Store) lockTargets(ctx context.Context, ids []string, mode string) error {
	_, err := s.db.Exec(ctx, `SELECT 1 FROM resources WHERE id = ANY($1::uuid[]) ORDER BY id `+mode, uids(ids))
	return err
}

func targetIDs(ts []ApprovalTarget) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

// SendAutomatic sends an approval's command without asking, and keeps the
// record and the run. ErrConflict means that someone put a target on hold or
// wants to be asked after all, ErrNotFound that the condition has ended.
func (s *Store) SendAutomatic(ctx context.Context, a Approval, run Run, whileHeld bool) error {
	err := s.InTx(ctx, func(tx *Store) error {
		if err := tx.stillHolds(ctx, a, whileHeld); err != nil {
			return err
		}
		ids := targetIDs(a.Targets)
		if err := tx.lockTargets(ctx, ids, "FOR SHARE"); err != nil {
			return err
		}
		auto, err := tx.IsAutomatic(ctx, *a.AutomationID, *a.ResourceID)
		if err != nil {
			return err
		}
		holds, err := tx.Holds(ctx, ids, a.CreatedAt)
		if err != nil {
			return err
		}
		if !auto || len(holds) > 0 {
			return ErrConflict
		}
		if _, err := tx.withdraw(ctx, *a.AutomationID, *a.ResourceID, a.Step, "sent automatically", a.CreatedAt); err != nil {
			return err
		}
		sent, err := scanApproval(tx.db.QueryRow(ctx, `INSERT INTO approvals AS a (workspace_id, automation_id, automation_name, run_id, step, resource_id,
				resource_name, note, vals, command, params, sent_params, ttl_seconds, targets, created_at, expires_at, decided_at, undo, end_when, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $12, $13, $14, $14, $14, $15, $16, 'sent') RETURNING `+approvalCols,
			a.WorkspaceID, a.AutomationID, a.AutomationName, run.ID, a.Step, a.ResourceID, a.ResourceName, a.Note, a.Values, a.Command,
			a.Params, int(a.TTL.Seconds()), a.Targets, a.CreatedAt, a.Undo, a.EndWhen))
		if err != nil {
			return err
		}
		if err := tx.send(ctx, sent, a.CreatedAt); err != nil {
			return err
		}
		return tx.SaveRun(ctx, run)
	})
	if err == nil {
		s.touchApproval(a)
	}
	return err
}

// Live lists what automations in the workspaces did that is still in effect,
// the newest first.
func (s *Store) Live(ctx context.Context, workspaces []string, now time.Time, limit int) ([]Approval, error) {
	return s.approvals(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE `+isLive+` AND a.workspace_id = ANY($2::uuid[])
		ORDER BY a.decided_at DESC, a.id LIMIT $3`, now, uids(workspaces), limit)
}

// LiveOf lists what an automation did about a device that is still in effect
// and ends on a condition.
func (s *Store) LiveOf(ctx context.Context, automationID, resourceID string, now time.Time) ([]Approval, error) {
	return s.approvals(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE `+isLive+` AND a.automation_id = $2::uuid AND a.resource_id = $3::uuid
		AND a.end_when <> '' ORDER BY a.created_at`, now, automationID, resourceID)
}

// Override is how something that is in effect ends.
type Override struct {
	Params json.RawMessage // sent instead of taking it back
	UserID *string         // nil when no person does it
	User   string
	Reason string
	Until  time.Time // keep automatic commands off its targets; zero does not
}

// End takes back what an automation did, or replaces it. ErrNotFound means
// that it is no longer in effect. A device that takes no commands now is left
// as it is; if none does, nothing changes and the error is a BlockedError.
func (s *Store) End(ctx context.Context, id string, o Override, now time.Time) (Approval, error) {
	var out Approval
	err := s.InTx(ctx, func(tx *Store) error {
		a, err := tx.GetApproval(ctx, id)
		if err != nil {
			return err
		}
		// The state, then the devices, in the same order as SendAutomatic.
		if !o.Until.IsZero() {
			if err := tx.retryAt(ctx, []Approval{a}, o.Until); err != nil {
				return err
			}
		}
		if err := tx.lockTargets(ctx, targetIDs(a.Targets), "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		if a, err = scanApproval(tx.db.QueryRow(ctx, `UPDATE approvals a SET ended_at = $1, ended_by_name = $3, end_reason = $4
			WHERE a.id::text = $2 AND `+isLive+` RETURNING `+approvalCols, now, id, o.User, o.Reason)); err != nil {
			return err
		}
		// Not answered yet: no longer needed, and not to be delivered again later.
		if _, err := tx.db.Exec(ctx, `UPDATE device_commands SET status = 'cancelled', done_at = now()
			WHERE id = ANY(SELECT unnest(command_ids) FROM approvals WHERE id::text = $1) AND status IN ('queued', 'sent')`, id); err != nil {
			return err
		}
		params, ttl := o.Params, a.TTL
		if params == nil {
			// Taking it back is worth doing for as long as it would last.
			params, ttl = a.Undo, 24*time.Hour
			if a.LastsUntil != nil {
				ttl = min(ttl, max(time.Minute, a.LastsUntil.Sub(now)))
			}
		}
		ids := []string{}
		var blocked error
		for _, t := range a.Targets {
			c, err := tx.CreateCommand(ctx, Command{ResourceID: t.ID, Name: a.Command, Params: params, CreatedBy: o.UserID}, ttl)
			if errors.Is(err, ErrNotFound) {
				continue // the device is gone
			} else if IsBlocked(err) {
				blocked = err
				continue
			} else if err != nil {
				return err
			}
			ids = append(ids, c.ID)
			if !o.Until.IsZero() && a.AutomationID != nil {
				if err := tx.hold(ctx, Hold{DeviceID: t.ID, Until: o.Until, Automations: []string{*a.AutomationID}, Reason: o.Reason, SetBy: o.User, SetAt: now}); err != nil {
					return err
				}
			}
		}
		if blocked != nil {
			if len(ids) == 0 {
				return blocked
			}
			if _, err := tx.db.Exec(ctx, `UPDATE approvals SET end_reason = concat_ws('. ', NULLIF(end_reason, ''), $2::text) WHERE id::text = $1`,
				id, "Not taken back everywhere: "+blocked.Error()); err != nil {
				return err
			}
		}
		if _, err := tx.db.Exec(ctx, `UPDATE approvals SET end_command_ids = $2::uuid[] WHERE id::text = $1`, id, ids); err != nil {
			return err
		}
		out, err = tx.GetApproval(ctx, id)
		return err
	})
	if err == nil {
		s.touchApproval(out)
	}
	return out, err
}

// ---- Holds ----

// Hold keeps automatic commands off a device. What was taken back stays so;
// anything else that automations want to send there is asked first.
type Hold struct {
	DeviceID    string    `json:"deviceId"`
	DeviceName  string    `json:"deviceName"`
	Until       time.Time `json:"until"`
	Automations []string  `json:"-"` // whose commands were taken back
	Reason      string    `json:"reason,omitempty"`
	SetBy       string    `json:"setBy"`
	SetAt       time.Time `json:"setAt"`
	// Incident is set when an incident uses the device, and nobody put it on
	// hold as well. It ends when the incident gives the device back.
	Incident *HoldIncident `json:"incident,omitempty"`
}

// HoldIncident is the incident that uses a device.
type HoldIncident struct {
	ID          string `json:"id,omitempty"`
	WorkspaceID string `json:"-"`
	Number      int    `json:"number"`
}

const incidentHoldCols = `h.resource_id::text, r.name, h.until, h.created_by_name, h.created_at, h.incident_id::text, h.workspace_id::text, h.number
	FROM incident_holds h JOIN resources r ON r.id = h.resource_id`

func scanIncidentHold(r pgx.CollectableRow) (Hold, error) {
	h := Hold{Incident: &HoldIncident{}}
	err := r.Scan(&h.DeviceID, &h.DeviceName, &h.Until, &h.SetBy, &h.SetAt, &h.Incident.ID, &h.Incident.WorkspaceID, &h.Incident.Number)
	h.Reason = fmt.Sprintf("it is used for incident %d", h.Incident.Number)
	return h, err
}

const holdCols = `h.resource_id::text, r.name, h.until, h.automation_ids::text[], h.reason, h.set_by_name, h.set_at
	FROM device_holds h JOIN resources r ON r.id = h.resource_id`

func scanHold(r pgx.CollectableRow) (Hold, error) {
	var h Hold
	err := r.Scan(&h.DeviceID, &h.DeviceName, &h.Until, &h.Automations, &h.Reason, &h.SetBy, &h.SetAt)
	return h, err
}

// Holds returns the holds on devices that are on now, by device.
func (s *Store) Holds(ctx context.Context, ids []string, now time.Time) (map[string]Hold, error) {
	rows, err := s.db.Query(ctx, `SELECT `+holdCols+` WHERE h.resource_id = ANY($1::uuid[]) AND h.until > $2`, uids(ids), now)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanHold)
	if err != nil {
		return nil, err
	}
	if rows, err = s.db.Query(ctx, `SELECT `+incidentHoldCols+` WHERE h.resource_id = ANY($1::uuid[]) AND h.until > $2`, uids(ids), now); err != nil {
		return nil, err
	}
	used, err := pgx.CollectRows(rows, scanIncidentHold)
	out := make(map[string]Hold, len(list)+len(used))
	for _, h := range append(used, list...) {
		out[h.DeviceID] = h
	}
	return out, err
}

// HoldsIn lists the holds on devices of the workspaces.
func (s *Store) HoldsIn(ctx context.Context, workspaces []string, now time.Time) ([]Hold, error) {
	rows, err := s.db.Query(ctx, `SELECT `+holdCols+` WHERE r.owner_workspace = ANY($1::uuid[]) AND h.until > $2 ORDER BY h.until, r.name LIMIT 500`,
		uids(workspaces), now)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanHold)
	if err != nil {
		return nil, err
	}
	if rows, err = s.db.Query(ctx, `SELECT `+incidentHoldCols+` WHERE r.owner_workspace = ANY($1::uuid[]) AND h.until > $2
		AND NOT EXISTS (SELECT 1 FROM device_holds d WHERE d.resource_id = h.resource_id AND d.until > $2) ORDER BY h.number, r.name LIMIT 500`,
		uids(workspaces), now); err != nil {
		return nil, err
	}
	used, err := pgx.CollectRows(rows, scanIncidentHold)
	return append(list, used...), err
}

// hold puts a device on hold. What was taken back during one that is still
// on is not forgotten, nor does a shorter one end it sooner than a person
// who took something back was told.
func (s *Store) hold(ctx context.Context, h Hold) error {
	if h.Automations == nil {
		h.Automations = []string{}
	}
	_, err := s.db.Exec(ctx, `INSERT INTO device_holds AS d (resource_id, until, automation_ids, reason, set_by_name, set_at)
		VALUES ($1, $2, $3::uuid[], $4, $5, $6)
		ON CONFLICT (resource_id) DO UPDATE SET reason = EXCLUDED.reason, set_by_name = EXCLUDED.set_by_name, set_at = EXCLUDED.set_at,
			until = CASE WHEN d.until > EXCLUDED.set_at THEN GREATEST(d.until, EXCLUDED.until) ELSE EXCLUDED.until END,
			automation_ids = CASE WHEN d.until > EXCLUDED.set_at
				THEN ARRAY(SELECT DISTINCT unnest(d.automation_ids || EXCLUDED.automation_ids)) ELSE EXCLUDED.automation_ids END`,
		h.DeviceID, h.Until, h.Automations, h.Reason, h.SetBy, h.SetAt)
	return mapErr(err)
}

// HoldDevice keeps automatic commands off a device. Whatever automations have
// in effect there does not come back by itself either.
func (s *Store) HoldDevice(ctx context.Context, h Hold) (Hold, error) {
	err := s.InTx(ctx, func(tx *Store) error {
		live, err := tx.approvals(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE `+isLive+` AND a.automation_id IS NOT NULL
			AND a.targets @> jsonb_build_array(jsonb_build_object('id', $2::text)) ORDER BY a.automation_id, a.resource_id`, h.SetAt, h.DeviceID)
		if err != nil {
			return err
		}
		if err := tx.retryAt(ctx, live, h.Until); err != nil {
			return err
		}
		for _, a := range live {
			h.Automations = append(h.Automations, *a.AutomationID)
		}
		if err := tx.lockTargets(ctx, []string{h.DeviceID}, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		if err := tx.hold(ctx, h); err != nil {
			return err
		}
		now, err := tx.Holds(ctx, []string{h.DeviceID}, h.SetAt)
		h = now[h.DeviceID]
		return err
	})
	if err == nil {
		s.touch(ChangeApproval, h.DeviceID)
	}
	return h, err
}

// ReleaseHold ends a hold before its time, and has the automations that it
// kept waiting try again. It reports false when there was none.
func (s *Store) ReleaseHold(ctx context.Context, deviceID string, now time.Time) (bool, error) {
	was := false
	err := s.InTx(ctx, func(tx *Store) error {
		holds, err := tx.Holds(ctx, []string{deviceID}, now)
		if err != nil || len(holds) == 0 {
			return err
		}
		// The state first, in the same order as SendAutomatic. Those kept
		// waiting by another hold just find that out again.
		if _, err := tx.db.Exec(ctx, `UPDATE automation_state SET retry_at = $1 WHERE retry_at > $1`, now); err != nil {
			return err
		}
		if err := tx.lockTargets(ctx, []string{deviceID}, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `DELETE FROM device_holds WHERE resource_id = $1::uuid`, deviceID)
		was = err == nil && tag.RowsAffected() > 0
		return err
	})
	if was && err == nil {
		s.touch(ChangeApproval, deviceID)
	}
	return was, err
}

// retryAt has the automations behind some approvals fire again from then on.
func (s *Store) retryAt(ctx context.Context, list []Approval, at time.Time) error {
	for _, a := range list {
		if _, err := s.db.Exec(ctx, `UPDATE automation_state SET retry_at = $3 WHERE automation_id = $1::uuid AND resource_id = $2::uuid`,
			a.AutomationID, a.ResourceID, at); err != nil {
			return err
		}
	}
	return nil
}

// RetryAfterHolds has an automation fire again for a source as soon as the
// first hold on one of the devices is over, without waiting for its cooldown.
func (s *Store) RetryAfterHolds(ctx context.Context, automationID, resourceID string, held []string, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE automation_state SET retry_at = COALESCE((SELECT min(until) FROM
			(SELECT resource_id, until FROM device_holds UNION ALL SELECT resource_id, until FROM incident_holds) h
			WHERE h.resource_id = ANY($3::uuid[]) AND h.until > $4), $4) WHERE automation_id = $1::uuid AND resource_id = $2::uuid`,
		automationID, resourceID, uids(held), now)
	return err
}

// ---- Asking or not ----

// Automatic says that an automation may send without asking what it would
// otherwise ask about a source.
type Automatic struct {
	AutomationID string
	ResourceID   string
	SetBy        string
	SetAt        time.Time
}

// IsAutomatic reports whether an automation may send without asking.
func (s *Store) IsAutomatic(ctx context.Context, automationID, resourceID string) (bool, error) {
	var yes bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_automatic WHERE automation_id = $1::uuid AND resource_id = $2::uuid)`,
		automationID, resourceID).Scan(&yes)
	return yes, err
}

// AutomaticOf lists for which sources an automation may.
func (s *Store) AutomaticOf(ctx context.Context, automationID string) (map[string]Automatic, error) {
	rows, err := s.db.Query(ctx, `SELECT automation_id::text, resource_id::text, set_by_name, set_at FROM automation_automatic WHERE automation_id = $1::uuid`, automationID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Automatic])
	out := make(map[string]Automatic, len(list))
	for _, a := range list {
		out[a.ResourceID] = a
	}
	return out, err
}

// SetAutomatic allows an automation to send without asking for some sources,
// or has it ask again. What waits for an answer is withdrawn when it no longer
// needs one, and sent with the next reading if it is still needed.
func (s *Store) SetAutomatic(ctx context.Context, automationID string, resourceIDs []string, on bool, by string, now time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if !on {
			_, err := tx.db.Exec(ctx, `DELETE FROM automation_automatic WHERE automation_id = $1::uuid AND resource_id = ANY($2::uuid[])`, automationID, uids(resourceIDs))
			return err
		}
		for _, id := range resourceIDs {
			tag, err := tx.db.Exec(ctx, `INSERT INTO automation_automatic (automation_id, resource_id, set_by_name, set_at) VALUES ($1, $2, $3, $4)
				ON CONFLICT DO NOTHING`, automationID, id, by, now)
			if err != nil {
				return mapErr(err)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			// The state first, in the same order as EndCondition.
			if _, err := tx.db.Exec(ctx, `SELECT 1 FROM automation_state WHERE automation_id = $1::uuid AND resource_id = $2::uuid FOR UPDATE`,
				automationID, id); err != nil {
				return err
			}
			n, err := tx.WithdrawApprovals(ctx, automationID, id, "it is now sent without asking", now)
			if err != nil {
				return err
			}
			if n > 0 {
				if _, err := tx.db.Exec(ctx, `UPDATE automation_state SET retry_at = $3 WHERE automation_id = $1::uuid AND resource_id = $2::uuid`,
					automationID, id, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
