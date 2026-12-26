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
	Error    string          `json:"error,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
}

// Approval is a command that an automation proposes. It is sent only once a
// person approves it, exactly as they saw or changed it.
type Approval struct {
	ID             string            `json:"id"`
	WorkspaceID    string            `json:"workspaceId"`
	AutomationID   *string           `json:"automationId,omitempty"`
	AutomationName string            `json:"automationName"`
	RunID          *string           `json:"-"`
	Step           int               `json:"-"`
	ResourceID     *string           `json:"resourceId,omitempty"`
	ResourceName   string            `json:"resourceName"`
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
}

const approvalCols = `a.id::text, a.workspace_id::text, a.automation_id::text, a.automation_name, a.run_id::text, a.step,
	a.resource_id::text, a.resource_name, a.note, a.vals, a.command, a.params, a.ttl_seconds, a.targets, a.status, a.created_at,
	a.expires_at, a.decided_at, a.decided_by::text, a.decided_by_name, a.reason, a.sent_params,
	COALESCE((SELECT jsonb_agg(jsonb_build_object('id', c.id, 'deviceId', c.resource_id, 'status', c.status, 'error', c.error, 'result', c.result)
		ORDER BY c.created_at, c.id) FROM device_commands c WHERE c.id = ANY(a.command_ids)), '[]')`

func scanApproval(r pgx.Row) (Approval, error) {
	var a Approval
	var ttl int
	err := r.Scan(&a.ID, &a.WorkspaceID, &a.AutomationID, &a.AutomationName, &a.RunID, &a.Step, &a.ResourceID, &a.ResourceName,
		&a.Note, &a.Values, &a.Command, &a.Params, &ttl, &a.Targets, &a.Status, &a.CreatedAt, &a.ExpiresAt, &a.DecidedAt,
		&a.DecidedBy, &a.DecidedByName, &a.Reason, &a.SentParams, &a.Commands)
	a.TTL = time.Duration(ttl) * time.Second
	return a, mapErr(err)
}

func (s *Store) touchApproval(a Approval) {
	if a.ResourceID != nil {
		s.touch(ChangeApproval, *a.ResourceID)
	}
	for _, t := range a.Targets {
		s.touch(ChangeApproval, t.ID)
	}
}

// Propose stores an approval, and the run that waits for it, unless the
// same step already waits for an answer about the same device, or whileHeld
// is set and the automation's condition has ended meanwhile. It then
// returns ErrConflict or ErrNotFound.
func (s *Store) Propose(ctx context.Context, a Approval, run Run, whileHeld bool) error {
	err := s.InTx(ctx, func(tx *Store) error {
		if whileHeld {
			var active bool
			err := tx.db.QueryRow(ctx, `SELECT active FROM automation_state WHERE automation_id = $1::uuid AND resource_id = $2::uuid FOR UPDATE`,
				a.AutomationID, a.ResourceID).Scan(&active)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if !active {
				return ErrNotFound
			}
		}
		// One whose time is up no longer stands in the way.
		if _, err := tx.db.Exec(ctx, `UPDATE approvals SET status = 'expired', decided_at = expires_at
			WHERE automation_id = $1::uuid AND resource_id = $2::uuid AND step = $3 AND status = 'pending' AND expires_at <= $4`,
			a.AutomationID, a.ResourceID, a.Step, a.CreatedAt); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `INSERT INTO approvals (workspace_id, automation_id, automation_name, run_id, step, resource_id, resource_name,
				note, vals, command, params, ttl_seconds, targets, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (automation_id, resource_id, step) WHERE status = 'pending' DO NOTHING`,
			a.WorkspaceID, a.AutomationID, a.AutomationName, run.ID, a.Step, a.ResourceID, a.ResourceName, a.Note, a.Values, a.Command,
			a.Params, int(a.TTL.Seconds()), a.Targets, a.CreatedAt, a.ExpiresAt)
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
// or ErrNotFound.
func (s *Store) ApprovalOf(ctx context.Context, runID string, step int) (Approval, error) {
	return scanApproval(s.db.QueryRow(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.run_id = $1::uuid AND a.step = $2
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
	rows, err := s.db.Query(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.workspace_id = ANY($1::uuid[]) AND `+where+`
		ORDER BY `+order+` LIMIT $2`, uids(workspaces), limit, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Approval, error) { return scanApproval(r) })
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
		}
		a, err := scanApproval(tx.db.QueryRow(ctx, `UPDATE approvals a SET status = $2, decided_at = $3, decided_by = $4::uuid,
			decided_by_name = $5, reason = $6, sent_params = $7
			WHERE a.id::text = $1 AND a.status = 'pending' AND a.expires_at > $3 RETURNING `+approvalCols,
			id, status, now, d.UserID, d.UserName, d.Reason, d.Params))
		if err != nil {
			return err
		}
		if d.Approve {
			var ids []string
			for _, t := range a.Targets {
				c, err := tx.CreateCommand(ctx, Command{ResourceID: t.ID, Name: a.Command, Params: d.Params, CreatedBy: &d.UserID}, a.TTL)
				if err != nil {
					return err
				}
				ids = append(ids, c.ID)
			}
			if _, err := tx.db.Exec(ctx, `UPDATE approvals SET command_ids = $2::uuid[] WHERE id::text = $1`, id, ids); err != nil {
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
	rows, err := s.db.Query(ctx, `UPDATE approvals a SET status = 'withdrawn', decided_at = $4, reason = $3
		WHERE a.automation_id::text = $1 AND ($2 = '' OR a.resource_id::text = $2) AND a.status = 'pending' RETURNING `+approvalCols,
		automationID, resourceID, reason, now)
	if err != nil {
		return 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Approval, error) { return scanApproval(r) })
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
			ORDER BY created_at DESC, step DESC LIMIT 1`, automationID, resourceID).Scan(&last)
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
