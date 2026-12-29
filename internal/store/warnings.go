package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/warning"
)

// WarnedSystem is a system with the design it follows.
type WarnedSystem struct {
	model.System
	Design model.SystemDesign
}

// WarnedSystems lists one of several parts of the systems whose warning is
// on, or was and still has something to clear up.
func (s *Store) WarnedSystems(ctx context.Context, part, parts int) ([]WarnedSystem, error) {
	return s.warned(ctx, `(COALESCE(y.spec->>'warningMode', '') <> '' OR EXISTS (SELECT 1 FROM automations a WHERE a.system_id = y.id)
		OR EXISTS (SELECT 1 FROM warning_states w WHERE w.system_id = y.id))
		AND abs(hashtext(y.id::text)::bigint) % $2 = $1`, part, parts)
}

// WarnedSystem returns one system, whatever its warning.
func (s *Store) WarnedSystem(ctx context.Context, id string) (WarnedSystem, error) {
	list, err := s.warned(ctx, `y.id = $1::uuid`, uid(id))
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return WarnedSystem{}, err
	}
	return list[0], nil
}

func (s *Store) warned(ctx context.Context, where string, args ...any) ([]WarnedSystem, error) {
	rows, err := s.db.Query(ctx, `SELECT y.id::text, y.owner_workspace::text, y.name, y.labels, y.spec, y.template_id::text, t.spec
		FROM resources y LEFT JOIN resources t ON t.id = y.template_id AND t.kind = 'template' WHERE y.kind = 'system' AND `+where+` ORDER BY y.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WarnedSystem, error) {
		y := WarnedSystem{}
		y.Kind = model.KindSystem
		var labels, spec, design []byte
		if err := r.Scan(&y.ID, &y.OwnerWorkspace, &y.Name, &labels, &spec, &y.TemplateID, &design); err != nil {
			return y, err
		}
		if err := errors.Join(json.Unmarshal(labels, &y.Labels), json.Unmarshal(spec, &y.Spec)); err != nil {
			return y, err
		}
		if design != nil {
			return y, json.Unmarshal(design, &y.Design)
		}
		if y.Spec.Design != nil {
			y.Design = *y.Spec.Design
		}
		return y, nil
	})
}

// WarningState is what is kept of a system's warning.
type WarningState struct {
	State     warning.State
	Outcome   json.RawMessage
	Problem   string
	WrittenAt *time.Time
	UpdatedAt time.Time
}

// GetWarningState reads it. Before the first look it is empty.
func (s *Store) GetWarningState(ctx context.Context, system string) (WarningState, error) {
	var w WarningState
	var state []byte
	err := s.db.QueryRow(ctx, `SELECT state, outcome, problem, written_at, updated_at FROM warning_states WHERE system_id = $1::uuid`, uid(system)).
		Scan(&state, &w.Outcome, &w.Problem, &w.WrittenAt, &w.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, nil
	} else if err != nil {
		return w, err
	}
	return w, json.Unmarshal(state, &w.State)
}

// SaveWarningState keeps it. What a person set meanwhile stays.
func (s *Store) SaveWarningState(ctx context.Context, system string, w WarningState, manual *warning.Manual) error {
	state, err := json.Marshal(w.State)
	if err != nil {
		return err
	}
	seen, err := json.Marshal(manual)
	if err != nil {
		return err
	}
	if w.Outcome == nil {
		w.Outcome = json.RawMessage(`{}`)
	}
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `INSERT INTO warning_states AS w (system_id, state, outcome, problem, written_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (system_id) DO UPDATE SET outcome = EXCLUDED.outcome, problem = EXCLUDED.problem, written_at = EXCLUDED.written_at, updated_at = EXCLUDED.updated_at,
				state = CASE WHEN COALESCE(w.state->'manual', 'null') = $7::jsonb THEN EXCLUDED.state
					ELSE EXCLUDED.state - 'manual' || jsonb_strip_nulls(jsonb_build_object('manual', w.state->'manual')) END`,
			system, state, w.Outcome, w.Problem, w.WrittenAt, w.UpdatedAt, seen)
		return mapErr(err)
	})
}

// SetWarningLevel has a person set the level, or leave it to the readings
// again when m is nil.
func (s *Store) SetWarningLevel(ctx context.Context, system string, m *warning.Manual, now time.Time) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO warning_states AS w (system_id, state, updated_at)
		VALUES ($1, jsonb_strip_nulls(jsonb_build_object('at', 'epoch'::timestamptz, 'since', $4::timestamptz, 'level', 0, 'manual', $2::jsonb)), $3)
		ON CONFLICT (system_id) DO UPDATE SET state = w.state - 'manual' || jsonb_strip_nulls(jsonb_build_object('manual', $2::jsonb))`,
		system, raw, now, time.Time{})
	return mapErr(err)
}

// ForgetWarning drops what is kept of a warning that was switched off.
func (s *Store) ForgetWarning(ctx context.Context, system string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM warning_states WHERE system_id = $1::uuid`, uid(system))
	return err
}

// ResponsesOf lists the automations that carry out a system's warning.
func (s *Store) ResponsesOf(ctx context.Context, system string) ([]Processor, error) {
	return s.processors(ctx, `SELECT `+processorCols(Automations)+` FROM automations WHERE system_id = $1::uuid ORDER BY created_at, id`, uid(system))
}

// CreateResponse adds one.
func (s *Store) CreateResponse(ctx context.Context, p Processor) (Processor, error) {
	return scanProcessor(s.db.QueryRow(ctx, `INSERT INTO automations (workspace_id, name, spec, enabled, system_id, response)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+processorCols(Automations), p.WorkspaceID, p.Name, p.Spec, p.Enabled, p.SystemID, p.Response))
}

// LiveIDs lists what an automation did that is still in effect.
func (s *Store) LiveIDs(ctx context.Context, automationID string, now time.Time) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT a.id::text FROM approvals a WHERE `+isLive+` AND a.automation_id = $2::uuid ORDER BY a.created_at`, now, automationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RetryResponses has the responses of a system that go out by themselves act
// again where a device did not take the command, such as a sign that showed
// something more important or did not answer. A question that ran out while
// nobody could ask it anew, as when the server stood still, is asked again.
func (s *Store) RetryResponses(ctx context.Context, system string, since, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE automation_state t SET fired_at = NULL FROM automations m
		WHERE m.system_id = $2::uuid AND t.automation_id = m.id AND t.active AND t.fired_at < $3
			AND (EXISTS (SELECT 1 FROM approvals a JOIN device_commands c ON c.id = ANY(a.command_ids)
				WHERE `+isLive+` AND a.automation_id = m.id AND a.status = 'sent' AND c.status IN ('failed', 'expired'))
			OR (SELECT a.status FROM approvals a WHERE a.automation_id = m.id ORDER BY a.created_at DESC LIMIT 1) = 'expired'
				AND NOT EXISTS (SELECT 1 FROM automation_runs r WHERE r.automation_id = m.id AND r.status IN ('queued', 'running', 'waiting')))`, now, uid(system), since)
	return err
}

// LevelChange is when a warning got to a level.
type LevelChange struct {
	At    time.Time `json:"at"`
	Level int       `json:"level"`
	Name  string    `json:"name"`
}

// LevelChanges lists the changes of a system's level, the newest first.
func (s *Store) LevelChanges(ctx context.Context, system string, from, to time.Time, limit int) ([]LevelChange, error) {
	rows, err := s.db.Query(ctx, `SELECT ts, num::int, name FROM (
			SELECT l.ts, l.num, COALESCE(n.txt, '') AS name, lag(l.num) OVER (ORDER BY l.ts) AS before FROM stream_points l
			LEFT JOIN stream_points n ON n.resource_id = l.resource_id AND n.stream = $5 AND n.ts = l.ts
			WHERE l.resource_id = $1::uuid AND l.stream = $4 AND l.ts > $2 AND l.ts <= $3) x
		WHERE num IS DISTINCT FROM before ORDER BY ts DESC LIMIT $6`, uid(system), from, to, warning.StreamLevel, warning.StreamName, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LevelChange, error) {
		var c LevelChange
		return c, r.Scan(&c.At, &c.Level, &c.Name)
	})
}
