package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// What became of an approval.
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"
	ApprovalRejected  = "rejected"
	ApprovalWithdrawn = "withdrawn" // no longer needed, before anyone answered
	ApprovalExpired   = "expired"   // nobody answered in time
	ApprovalSent      = "sent"      // sent automatically, without asking
)

// ApprovalTarget is a device that an approved command goes to.
type ApprovalTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ApprovalCommand says how a command that was approved went.
type ApprovalCommand struct {
	ID       string          `json:"id"`
	DeviceID string          `json:"deviceId"`
	Status   string          `json:"status"`
	DoneAt   *time.Time      `json:"doneAt,omitempty"`
	Error    string          `json:"error,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
}

// Approval is a command that an automation proposes, sent only once a person
// approves it, exactly as they saw or changed it. Where someone allowed the
// automation to go ahead, it is the record of what it sent.
type Approval struct {
	ID             string            `json:"id"`
	WorkspaceID    string            `json:"workspaceId"`
	AutomationID   *string           `json:"automationId,omitempty"`
	AutomationName string            `json:"automationName"`
	RunID          *string           `json:"-"`
	Step           int               `json:"-"`
	ResourceID     *string           `json:"resourceId,omitempty"`
	ResourceName   string            `json:"resourceName"`
	ResourceKind   string            `json:"resourceKind,omitempty"` // "system" for the warning of one
	Note           string            `json:"note"`
	Values         json.RawMessage   `json:"values"`
	Command        string            `json:"command"`
	Params         json.RawMessage   `json:"params"`
	TTL            time.Duration     `json:"-"`
	Targets        []ApprovalTarget  `json:"targets"`
	Status         string            `json:"status"`
	CreatedAt      time.Time         `json:"createdAt"`
	ExpiresAt      time.Time         `json:"expiresAt"`
	DecidedAt      *time.Time        `json:"decidedAt,omitempty"`
	DecidedBy      *string           `json:"-"`
	DecidedByName  string            `json:"decidedBy,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	SentParams     json.RawMessage   `json:"sentParams,omitempty"`
	Commands       []ApprovalCommand `json:"commands"`

	// Undo holds the params of the command that takes it back; without it,
	// nothing can. EndWhen is when that happens by itself.
	Undo        json.RawMessage   `json:"undo,omitempty"`
	EndWhen     string            `json:"endWhen,omitempty"`
	LastsUntil  *time.Time        `json:"lastsUntil,omitempty"`
	EndedAt     *time.Time        `json:"endedAt,omitempty"`
	EndedBy     string            `json:"endedBy,omitempty"` // empty when no person did it
	EndReason   string            `json:"endReason,omitempty"`
	EndCommands []ApprovalCommand `json:"endCommands,omitempty"`
}

// commandsJSON lists the commands whose IDs are in a column of approvals a.
func commandsJSON(ids string) string {
	return `COALESCE((SELECT jsonb_agg(jsonb_build_object('id', c.id, 'deviceId', c.resource_id, 'status', c.status, 'doneAt', c.done_at,
		'error', c.error, 'result', c.result) ORDER BY c.created_at, c.id) FROM device_commands c WHERE c.id = ANY(a.` + ids + `)), '[]')`
}

var approvalCols = `a.id::text, a.workspace_id::text, a.automation_id::text, a.automation_name, a.run_id::text, a.step,
	a.resource_id::text, a.resource_name, COALESCE((SELECT r.kind FROM resources r WHERE r.id = a.resource_id), ''), a.note, a.vals, a.command, a.params, a.ttl_seconds, a.targets, a.status, a.created_at,
	a.expires_at, a.decided_at, a.decided_by::text, a.decided_by_name, a.reason, a.sent_params, a.undo, a.end_when, a.lasts_until,
	a.ended_at, a.ended_by_name, a.end_reason, ` + commandsJSON("command_ids") + `, ` + commandsJSON("end_command_ids")

func scanApproval(r pgx.Row) (Approval, error) {
	var a Approval
	var ttl int
	err := r.Scan(&a.ID, &a.WorkspaceID, &a.AutomationID, &a.AutomationName, &a.RunID, &a.Step, &a.ResourceID, &a.ResourceName, &a.ResourceKind,
		&a.Note, &a.Values, &a.Command, &a.Params, &ttl, &a.Targets, &a.Status, &a.CreatedAt, &a.ExpiresAt, &a.DecidedAt,
		&a.DecidedBy, &a.DecidedByName, &a.Reason, &a.SentParams, &a.Undo, &a.EndWhen, &a.LastsUntil,
		&a.EndedAt, &a.EndedBy, &a.EndReason, &a.Commands, &a.EndCommands)
	a.TTL = time.Duration(ttl) * time.Second
	return a, mapErr(err)
}

func (s *Store) approvals(ctx context.Context, sql string, args ...any) ([]Approval, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Approval, error) { return scanApproval(r) })
}

func (s *Store) touchApproval(a Approval) {
	if a.ResourceID != nil {
		s.touch(ChangeApproval, *a.ResourceID)
	}
	for _, t := range a.Targets {
		s.touch(ChangeApproval, t.ID)
	}
}

// stillHolds returns ErrNotFound when the condition of an automation has
// ended for the device, and keeps it from ending until the transaction is
// over. Automations without such a condition pass whileHeld as false.
func (s *Store) stillHolds(ctx context.Context, a Approval, whileHeld bool) error {
	if !whileHeld {
		return nil
	}
	var active bool
	err := s.db.QueryRow(ctx, `SELECT active FROM automation_state WHERE automation_id = $1::uuid AND resource_id = $2::uuid FOR UPDATE`,
		a.AutomationID, a.ResourceID).Scan(&active)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !active {
		return ErrNotFound
	}
	return nil
}

// Propose stores an approval, and the run that waits for it, unless the
// same step already waits for an answer about the same device, or whileHeld
// is set and the automation's condition has ended meanwhile. It then
// returns ErrConflict or ErrNotFound.
func (s *Store) Propose(ctx context.Context, a Approval, run Run, whileHeld bool) error {
	err := s.InTx(ctx, func(tx *Store) error {
		if err := tx.stillHolds(ctx, a, whileHeld); err != nil {
			return err
		}
		// One whose time is up no longer stands in the way.
		if _, err := tx.db.Exec(ctx, `UPDATE approvals SET status = 'expired', decided_at = expires_at
			WHERE automation_id = $1::uuid AND resource_id = $2::uuid AND step = $3 AND status = 'pending' AND expires_at <= $4`,
			a.AutomationID, a.ResourceID, a.Step, a.CreatedAt); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `INSERT INTO approvals (workspace_id, automation_id, automation_name, run_id, step, resource_id, resource_name,
				note, vals, command, params, ttl_seconds, targets, created_at, expires_at, undo, end_when)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			ON CONFLICT (automation_id, resource_id, step) WHERE status = 'pending' DO NOTHING`,
			a.WorkspaceID, a.AutomationID, a.AutomationName, run.ID, a.Step, a.ResourceID, a.ResourceName, a.Note, a.Values, a.Command,
			a.Params, int(a.TTL.Seconds()), a.Targets, a.CreatedAt, a.ExpiresAt, a.Undo, a.EndWhen)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict
		}
		return tx.SaveRun(ctx, run)
	})
	if err == nil {
		s.touchApproval(a)
	}
	return err
}

// ApprovalOf returns the newest approval that a step of a run asked for,
// or ErrNotFound. What it sent without asking does not count.
func (s *Store) ApprovalOf(ctx context.Context, runID string, step int) (Approval, error) {
	return scanApproval(s.db.QueryRow(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.run_id = $1::uuid AND a.step = $2 AND a.status <> 'sent'
		ORDER BY a.created_at DESC, a.id LIMIT 1`, runID, step))
}

// GetApproval returns one approval.
func (s *Store) GetApproval(ctx context.Context, id string) (Approval, error) {
	return scanApproval(s.db.QueryRow(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.id::text = $1`, id))
}

// Approvals lists the approvals of automations in the workspaces: those that
// still can be answered, the most pressing first, or the newest of all.
func (s *Store) Approvals(ctx context.Context, workspaces []string, pending bool, now time.Time, limit int) ([]Approval, error) {
	where, order := `true`, `a.created_at DESC, a.id`
	if pending {
		where, order = `a.status = 'pending' AND a.expires_at > $3`, `a.expires_at, a.id`
	} else {
		where = `$3::timestamptz IS NOT NULL`
	}
	return s.approvals(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.workspace_id = ANY($1::uuid[]) AND `+where+`
		ORDER BY `+order+` LIMIT $2`, uids(workspaces), limit, now)
}

// Decision is a person's answer to an approval.
type Decision struct {
	Approve  bool
	Params   json.RawMessage // what to send, when approved
	UserID   string
	UserName string
	Reason   string
}

// Decide answers an approval that is still pending. Approving it sends the
// command to every target in the person's name. The automation's run goes
// on either way. ErrNotFound means it can no longer be answered.
func (s *Store) Decide(ctx context.Context, id string, d Decision, now time.Time) (Approval, error) {
	var out Approval
	err := s.InTx(ctx, func(tx *Store) error {
		status := ApprovalRejected
		if d.Approve {
			status = ApprovalApproved
		} else {
			d.Params = nil
			// A no also counts once a hold is over. The state first, in the
			// same order as EndCondition.
			if _, err := tx.db.Exec(ctx, `UPDATE automation_state s SET retry_at = NULL FROM approvals a WHERE a.id::text = $1
				AND s.automation_id = a.automation_id AND s.resource_id = a.resource_id`, id); err != nil {
				return err
			}
		}
		a, err := scanApproval(tx.db.QueryRow(ctx, `UPDATE approvals a SET status = $2, decided_at = $3, decided_by = $4::uuid,
			decided_by_name = $5, reason = $6, sent_params = $7
			WHERE a.id::text = $1 AND a.status = 'pending' AND a.expires_at > $3 RETURNING `+approvalCols,
			id, status, now, d.UserID, d.UserName, d.Reason, d.Params))
		if err != nil {
			return err
		}
		if d.Approve {
			if err := tx.send(ctx, a, now); err != nil {
				return err
			}
		}
		if a.RunID != nil {
			if err := tx.wakeRuns(ctx, []string{*a.RunID}, now); err != nil {
				return err
			}
		}
		out, err = tx.GetApproval(ctx, id)
		return err
	})
	if err == nil {
		s.touchApproval(out)
	}
	return out, err
}

// wakeRuns has waiting runs go on now.
func (s *Store) wakeRuns(ctx context.Context, ids []string, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE automation_runs SET next_at = $2 WHERE id = ANY($1::uuid[]) AND status = 'waiting'`, ids, now)
	return err
}

// ExpireApproval closes an approval that nobody answered. It reports false
// when someone just did.
func (s *Store) ExpireApproval(ctx context.Context, a Approval, now time.Time) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE approvals SET status = 'expired', decided_at = $2 WHERE id::text = $1 AND status = 'pending'`, a.ID, now)
	if err == nil && tag.RowsAffected() > 0 {
		s.touchApproval(a)
		return true, nil
	}
	return false, err
}

// WithdrawApprovals takes back what an automation asked about a device, or
// about all of them when resourceID is empty, and returns how many there
// were. Their runs end.
func (s *Store) WithdrawApprovals(ctx context.Context, automationID, resourceID, reason string, now time.Time) (int, error) {
	return s.withdraw(ctx, automationID, resourceID, -1, reason, now)
}

// withdraw does so for one step, or for all when step is negative.
func (s *Store) withdraw(ctx context.Context, automationID, resourceID string, step int, reason string, now time.Time) (int, error) {
	list, err := s.approvals(ctx, `UPDATE approvals a SET status = 'withdrawn', decided_at = $4, reason = $3
		WHERE a.automation_id::text = $1 AND ($2 = '' OR a.resource_id::text = $2) AND ($5::int < 0 OR a.step = $5) AND a.status = 'pending'
		RETURNING `+approvalCols, automationID, resourceID, reason, now, step)
	if err != nil || len(list) == 0 {
		return 0, err
	}
	var runs []string
	for _, a := range list {
		if a.RunID != nil {
			runs = append(runs, *a.RunID)
		}
		s.touchApproval(a)
	}
	return len(list), s.wakeRuns(ctx, runs, now)
}

// EndCondition records that an automation's condition no longer holds for a
// device, and withdraws what it asked about it. If it asked and was not
// turned down, the cooldown ends too, so that it asks again as soon as the
// condition is back. A no counts for as long as the cooldown lasts.
func (s *Store) EndCondition(ctx context.Context, automationID, resourceID string, now time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		// The state first, in the same order as Propose.
		if err := tx.SetAutomationActive(ctx, automationID, resourceID, false); err != nil {
			return err
		}
		if _, err := tx.WithdrawApprovals(ctx, automationID, resourceID, "the condition ended", now); err != nil {
			return err
		}
		var last string
		err := tx.db.QueryRow(ctx, `SELECT status FROM approvals WHERE automation_id::text = $1 AND resource_id::text = $2
			ORDER BY created_at DESC, step DESC, status = 'rejected' DESC LIMIT 1`, automationID, resourceID).Scan(&last)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && last == ApprovalRejected) {
			return nil
		} else if err != nil {
			return err
		}
		return tx.ForgetFired(ctx, automationID, resourceID)
	})
}

// ForgetFired lets an automation run again for a device without waiting for
// its cooldown.
func (s *Store) ForgetFired(ctx context.Context, automationID, resourceID string) error {
	_, err := s.db.Exec(ctx, `UPDATE automation_state SET fired_at = NULL WHERE automation_id = $1::uuid AND resource_id = $2::uuid`,
		automationID, resourceID)
	return err
}
