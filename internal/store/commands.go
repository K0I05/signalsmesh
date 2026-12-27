package store

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Command is an instruction for one device.
type Command struct {
	ID         string          `json:"id"`
	ResourceID string          `json:"deviceId"`
	Name       string          `json:"name"`
	Params     json.RawMessage `json:"params"`
	Status     string          `json:"status"`
	CreatedBy  *string         `json:"createdBy,omitempty"`
	RolloutID  *string         `json:"rolloutId,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	SentAt     *time.Time      `json:"sentAt,omitempty"`
	DoneAt     *time.Time      `json:"doneAt,omitempty"`
	ExpiresAt  time.Time       `json:"expiresAt"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	Reason     string          `json:"reason,omitempty"` // why, in the words of who sent it
}

const commandCols = `id::text, resource_id::text, name, params, status, created_by::text, rollout_id::text,
	created_at, sent_at, done_at, expires_at, result, error, reason`

func scanCommand(r pgx.Row) (Command, error) {
	var c Command
	err := r.Scan(&c.ID, &c.ResourceID, &c.Name, &c.Params, &c.Status, &c.CreatedBy, &c.RolloutID,
		&c.CreatedAt, &c.SentAt, &c.DoneAt, &c.ExpiresAt, &c.Result, &c.Error, &c.Reason)
	return c, mapErr(err)
}

func collectCommands(rows pgx.Rows, err error) ([]Command, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Command, error) { return scanCommand(r) })
}

// CreateCommand queues a command for a device. Whoever or whatever sends it:
// a tag on the device or an interlock of its type can stop it, with a
// BlockedError.
func (s *Store) CreateCommand(ctx context.Context, c Command, ttl time.Duration) (Command, error) {
	if len(c.Params) == 0 {
		c.Params = json.RawMessage(`{}`)
	}
	defer s.touch(ChangeCommand, c.ResourceID)
	err := s.InTx(ctx, func(tx *Store) error {
		wait, err := tx.guard(ctx, c.ResourceID, c.Name, c.Params, ttl)
		if err != nil {
			return err
		}
		c, err = scanCommand(tx.db.QueryRow(ctx, `
			INSERT INTO device_commands (resource_id, name, params, created_by, rollout_id, expires_at, reason)
			VALUES ($1, $2, $3, $4, $5, now() + $6::interval, $7) RETURNING `+commandCols,
			c.ResourceID, c.Name, c.Params, c.CreatedBy, c.RolloutID, wait.String(), c.Reason))
		return err
	})
	return c, err
}

// Commands lists a device's newest commands.
func (s *Store) Commands(ctx context.Context, deviceID string, limit int) ([]Command, error) {
	rows, err := s.db.Query(ctx, `SELECT `+commandCols+` FROM device_commands WHERE resource_id = $1::uuid
		ORDER BY created_at DESC LIMIT $2`, uid(deviceID), limit)
	return collectCommands(rows, err)
}

// GetCommand returns one command.
func (s *Store) GetCommand(ctx context.Context, id string) (Command, error) {
	return scanCommand(s.db.QueryRow(ctx, `SELECT `+commandCols+` FROM device_commands WHERE id::text = $1`, id))
}

// deliverable picks the commands c that a device should get now: those that
// wait, and after $2 again those it did not answer. A write is not sent again
// once a later one for the same thing went out, because the old value would
// replace the new: for the same lane, section or reason, if it names one.
const deliverable = `c.expires_at > now() AND (c.status = 'queued' OR (c.status = 'sent' AND c.sent_at < now() - $2::interval
	AND NOT (c.name IN ('write', 'modbus_write') AND EXISTS (SELECT 1 FROM device_commands n
		WHERE n.resource_id = c.resource_id AND n.created_at > c.created_at AND n.sent_at IS NOT NULL
		  AND n.name IN ('write', 'modbus_write') AND n.params->>'stream' = c.params->>'stream'
		  AND (n.params->'value'->>'lane' IS NULL OR n.params->'value'->>'lane' = c.params->'value'->>'lane')
		  AND n.params->'value'->>'section' IS NOT DISTINCT FROM c.params->'value'->>'section'
		  AND n.params->'value'->>'reason' IS NOT DISTINCT FROM c.params->'value'->>'reason'))))`

// TakeCommands marks a device's queued, unexpired commands as sent and
// returns them, oldest first. Commands already sent but not answered are
// returned again after redeliverAfter, in case the device missed them.
func (s *Store) TakeCommands(ctx context.Context, deviceID string, redeliverAfter time.Duration) ([]Command, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE device_commands SET status = 'sent', sent_at = now()
		WHERE id IN (
			SELECT id FROM device_commands c
			WHERE c.resource_id = $1::uuid AND `+deliverable+`
			ORDER BY c.created_at LIMIT 100 FOR UPDATE SKIP LOCKED)
		RETURNING `+commandCols, uid(deviceID), redeliverAfter.String())
	cmds, err := collectCommands(rows, err)
	if err != nil {
		return nil, err
	}
	if len(cmds) > 0 {
		s.touch(ChangeCommand, deviceID)
	}
	// UPDATE ... RETURNING has no order; keep the order commands were made in.
	for i := 1; i < len(cmds); i++ {
		for j := i; j > 0 && cmds[j].CreatedAt.Before(cmds[j-1].CreatedAt); j-- {
			cmds[j], cmds[j-1] = cmds[j-1], cmds[j]
		}
	}
	return cmds, nil
}

// PendingFor returns which of the given devices have commands to deliver.
func (s *Store) PendingFor(ctx context.Context, deviceIDs []string, redeliverAfter time.Duration) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT c.resource_id::text FROM device_commands c
		WHERE c.resource_id = ANY($1::uuid[]) AND `+deliverable, uids(deviceIDs), redeliverAfter.String())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// FinishCommand records a device's answer. Only the device the command is
// for may answer, and only once. An answer to one that was cancelled or
// expired after the device got it still counts: it was carried out, or not.
func (s *Store) FinishCommand(ctx context.Context, deviceID, id string, ok bool, result json.RawMessage, errMsg string) (Command, error) {
	status := "failed"
	if ok {
		status = "succeeded"
	}
	if len(result) == 0 {
		result = nil
	}
	// Postgres has no NUL character. Refused for that, the result would be
	// lost, and the command sent again.
	errMsg = strings.ReplaceAll(strings.ToValidUTF8(errMsg, ""), "\x00", "")
	if bytes.Contains(result, []byte(`\u0000`)) {
		result = nil
	}
	defer s.touch(ChangeCommand, deviceID)
	c, err := scanCommand(s.db.QueryRow(ctx, `
		UPDATE device_commands SET status = $3, done_at = now(), result = $4, error = $5
		WHERE id::text = $1 AND resource_id::text = $2 AND (status IN ('queued', 'sent')
			OR status IN ('cancelled', 'expired') AND sent_at IS NOT NULL AND rollout_id IS NULL)
		RETURNING `+commandCols, id, deviceID, status, result, errMsg))
	if err != nil {
		return c, err
	}
	if c.RolloutID != nil {
		_, err = s.db.Exec(ctx, `UPDATE rollout_targets SET status = $3, error = $4, updated_at = now()
			WHERE rollout_id = $1 AND command_id = $2`, *c.RolloutID, c.ID, status, errMsg)
	}
	return c, err
}

// CancelCommand cancels a command that has not been answered.
func (s *Store) CancelCommand(ctx context.Context, id string) (Command, error) {
	c, err := scanCommand(s.db.QueryRow(ctx, `
		UPDATE device_commands SET status = 'cancelled', done_at = now()
		WHERE id::text = $1 AND status IN ('queued', 'sent') RETURNING `+commandCols, id))
	if err == nil {
		s.touch(ChangeCommand, c.ResourceID)
	}
	return c, err
}

// ExpireCommands marks unanswered commands past their time as expired, and
// their rollout targets as failed. It returns how many commands expired.
func (s *Store) ExpireCommands(ctx context.Context) (int64, error) {
	var n int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE device_commands SET status = 'expired', done_at = now()
			WHERE status IN ('queued', 'sent') AND expires_at <= now()
			RETURNING id::text, coalesce(rollout_id::text, '')`)
		if err != nil {
			return err
		}
		type gone struct{ id, rollout string }
		var expired []gone
		for rows.Next() {
			var g gone
			if err := rows.Scan(&g.id, &g.rollout); err != nil {
				return err
			}
			expired = append(expired, g)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		n = int64(len(expired))
		for _, g := range expired {
			if g.rollout == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE rollout_targets SET status = 'failed', error = 'device did not answer in time', updated_at = now()
				WHERE rollout_id::text = $1 AND command_id::text = $2`, g.rollout, g.id); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}
