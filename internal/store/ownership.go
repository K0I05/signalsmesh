package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// ErrHasChildren means a workspace still has workspaces inside it.
var ErrHasChildren = errors.New("the workspace has workspaces inside it")

// ErrInRollout means a device is part of a firmware rollout that is not over.
var ErrInRollout = errors.New("the device is part of a firmware rollout that has not finished")

// DeleteWorkspace removes a workspace and everything it owns, including all
// device data. Its audit log stays.
func (s *Store) DeleteWorkspace(ctx context.Context, id string) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var children bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workspaces c WHERE c.parent_id = w.id)
			FROM workspaces w WHERE w.id::text = $1 FOR UPDATE`, id).Scan(&children); err != nil {
			return mapErr(err)
		}
		if children {
			return ErrHasChildren
		}
		for _, q := range []string{
			`DELETE FROM stream_points WHERE resource_id IN (SELECT id FROM resources WHERE owner_workspace::text = $1)`,
			`DELETE FROM rollouts WHERE workspace_id::text = $1`,
			`DELETE FROM resources WHERE owner_workspace::text = $1`,
			`DELETE FROM workspaces WHERE id::text = $1`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.quotaCache.forget()
	}
	return err
}

// ErrEdgeNode means that an edge node still reads devices.
var ErrEdgeNode = errors.New("this edge node reads devices that were set up in the app")

// MoveDevice gives a device, with its data, to another workspace. newChain is
// that workspace and its ancestors. Shares of the device by the old owner
// end, as do alarms from rules that no longer cover it and the link to the
// integration it came through; keepType says whether its device type stays.
func (s *Store) MoveDevice(ctx context.Context, id string, newChain []string, keepType bool) (model.Resource, error) {
	var d model.Resource
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		d, err = scanResource(tx.QueryRow(ctx, `
			UPDATE resources SET owner_workspace = $2, updated_at = now(),
				device_type_id = CASE WHEN $3 THEN device_type_id END
			WHERE id::text = $1 AND kind = 'device' RETURNING `+resourceCols, id, newChain[0], keepType))
		if err != nil {
			return err
		}
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM rollout_targets t JOIN rollouts r ON r.id = t.rollout_id
			WHERE t.resource_id::text = $1 AND r.status IN ('running', 'paused') AND t.status IN ('pending', 'sent')
			  AND NOT r.workspace_id::text = ANY($2))`, id, newChain).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrInRollout
		}
		if _, err := tx.Exec(ctx, `
			WITH RECURSIVE tree AS (
				SELECT id FROM grants WHERE resource_id::text = $1
				UNION
				SELECT g.id FROM grants g JOIN tree t ON g.parent_grant_id = t.id
			)
			UPDATE grants SET revoked_at = now() WHERE revoked_at IS NULL AND id IN (SELECT id FROM tree)`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE alarms SET cleared_at = now() WHERE resource_id::text = $1 AND cleared_at IS NULL
			AND NOT workspace_id::text = ANY($2)`, id, newChain); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM alarm_pending p USING alarm_rules r WHERE r.id = p.rule_id
			AND p.resource_id::text = $1 AND NOT r.workspace_id::text = ANY($2)`, id, newChain); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM integration_devices WHERE resource_id::text = $1`, id); err != nil {
			return err
		}
		// Edge nodes read devices of their own workspace and of those in it.
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM edge_devices WHERE node_id::text = $1)`, id).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrEdgeNode
		}
		_, err = tx.Exec(ctx, `DELETE FROM edge_devices e USING resources n WHERE n.id = e.node_id
			AND e.resource_id::text = $1 AND NOT n.owner_workspace::text = ANY($2)`, id, newChain)
		return err
	})
	return d, mapErr(err)
}
