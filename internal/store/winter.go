package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/winter"
)

// WinterRoute is an asset for which the server advises on winter maintenance.
type WinterRoute struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time // when to look again
	Hour      time.Time // of the plan
	Problem   string    // why there is no new one
	Note      string    // what it had to do without
	Soon      bool      // a round is advised within hours
	Plan      *winter.Plan
	State     *winter.State
}

const (
	winterFrom = ` FROM resources d LEFT JOIN device_attributes a ON a.resource_id = d.id AND a.scope = 'server' AND a.key = '` + winter.SetupKey + `'
		LEFT JOIN winter_routes r ON r.resource_id = d.id WHERE d.kind = 'asset'`
	winterCols = `d.id::text, d.owner_workspace::text, coalesce(a.value, '{}'), coalesce(r.due, 'epoch'), coalesce(r.hour, 'epoch'), coalesce(r.problem, ''), coalesce(r.note, ''), coalesce(r.soon, false), r.plan`
)

func scanWinter(r pgx.CollectableRow) (WinterRoute, error) {
	var x WinterRoute
	return x, r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &x.Hour, &x.Problem, &x.Note, &x.Soon, &x.Plan)
}

// DueWinterRoutes returns the ids of routes that need a new plan, or whose
// warning has to end. Of parts, it looks at the routes of one.
func (s *Store) DueWinterRoutes(ctx context.Context, now time.Time, part, parts int) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT d.id::text`+winterFrom+` AND d.id IN (
			SELECT resource_id FROM device_attributes WHERE scope = 'server' AND key = '`+winter.SetupKey+`' AND value @> '{"enabled": true}'
			UNION SELECT resource_id FROM winter_routes WHERE soon)
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (r.due IS NULL OR r.due <= $1)
		ORDER BY coalesce(r.due, 'epoch'), d.id`, now, part, parts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// WinterRoute returns one with its state. Its setup is {} if there is none.
func (s *Store) WinterRoute(ctx context.Context, id string) (WinterRoute, error) {
	var x WinterRoute
	err := s.db.QueryRow(ctx, `SELECT `+winterCols+`, r.state`+winterFrom+` AND d.id = $1::uuid`, uid(id)).
		Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &x.Hour, &x.Problem, &x.Note, &x.Soon, &x.Plan, &x.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, mapErr(err)
}

// WinterRoutes returns those of some assets that are routes, without State.
func (s *Store) WinterRoutes(ctx context.Context, ids []string) ([]WinterRoute, error) {
	rows, err := s.db.Query(ctx, `SELECT `+winterCols+winterFrom+` AND a.value IS NOT NULL AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWinter)
}

// SetWinterRoute keeps what was worked out, and not the setup. seen is Due as
// it was read: if someone changed the route meanwhile, it stays due.
func (s *Store) SetWinterRoute(ctx context.Context, x WinterRoute, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var hour *time.Time
		if x.Hour.Unix() > 0 {
			hour = &x.Hour
		}
		_, err := tx.db.Exec(ctx, `INSERT INTO winter_routes AS r (resource_id, due, hour, problem, note, soon, plan, state) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (resource_id) DO UPDATE SET due = CASE WHEN r.due = $9 THEN EXCLUDED.due ELSE r.due END, hour = EXCLUDED.hour, problem = EXCLUDED.problem,
				note = EXCLUDED.note, soon = EXCLUDED.soon, plan = EXCLUDED.plan, state = EXCLUDED.state`,
			uid(x.ID), x.Due, hour, x.Problem, x.Note, x.Soon, x.Plan, x.State, seen)
		return mapErr(err)
	})
}

// PlanAgain makes a route due.
func (s *Store) PlanAgain(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE winter_routes SET due = LEAST(due, $2) WHERE resource_id = $1::uuid`, uid(id), now)
	return err
}

// RoadForecastIs makes the routes due that go over a road with a new forecast
// if they have waited for it: those whose plan is from an earlier hour, or all
// if the road had nothing to plan with before.
func (s *Store) RoadForecastIs(ctx context.Context, road string, hour time.Time, first bool, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE winter_routes r SET due = $4 FROM device_attributes a
		WHERE a.resource_id = r.resource_id AND a.scope = 'server' AND a.key = '`+winter.SetupKey+`' AND a.value->'roads' ? $1
			AND r.due > $4 AND ($3 OR r.hour IS NULL OR r.hour < $2)`, road, hour, first, now)
	return err
}

// ---- the guide ----

// WinterGuide is what a workspace spreads.
type WinterGuide struct {
	winter.Guide
	// Workspace is the one that set it: the one asked for or one it is
	// inside of. It is empty for the guide that everybody starts with.
	Workspace string     `json:"workspace,omitempty"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// WinterGuide returns the guide that holds in a workspace.
func (s *Store) WinterGuide(ctx context.Context, workspace string) (WinterGuide, error) {
	up, err := s.Ancestors(ctx, workspace)
	if err != nil {
		return WinterGuide{}, err
	}
	g := WinterGuide{Guide: winter.Usual()}
	err = s.db.QueryRow(ctx, `SELECT g.workspace_id::text, g.guide, g.updated_by, g.updated_at FROM winter_guides g
		WHERE g.workspace_id = ANY($1::uuid[]) ORDER BY array_position($1::uuid[], g.workspace_id) LIMIT 1`, uids(up)).Scan(&g.Workspace, &g.Guide, &g.UpdatedBy, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, nil
	}
	return g, mapErr(err)
}

// SetWinterGuide sets the guide of a workspace, or takes it back with nil.
// The routes that it is for are looked at again.
func (s *Store) SetWinterGuide(ctx context.Context, workspace string, g *winter.Guide, by string, now time.Time) error {
	down, err := s.Descendants(ctx, workspace)
	if err != nil {
		return err
	}
	return s.InTx(ctx, func(tx *Store) error {
		var err error
		if g == nil {
			_, err = tx.db.Exec(ctx, `DELETE FROM winter_guides WHERE workspace_id = $1::uuid`, uid(workspace))
		} else {
			_, err = tx.db.Exec(ctx, `INSERT INTO winter_guides (workspace_id, guide, updated_by, updated_at) VALUES ($1::uuid, $2, $3, $4)
				ON CONFLICT (workspace_id) DO UPDATE SET guide = EXCLUDED.guide, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`, uid(workspace), g, by, now)
		}
		if err != nil {
			return mapErr(err)
		}
		_, err = tx.db.Exec(ctx, `UPDATE winter_routes r SET due = 'epoch' FROM resources d WHERE d.id = r.resource_id AND d.owner_workspace = ANY($1::uuid[])`, uids(down))
		return mapErr(err)
	})
}

// ---- the record ----

// WinterEntry is advice that was due, or a round that somebody recorded.
type WinterEntry struct {
	ID       string     `json:"id"`
	RouteID  string     `json:"-"`
	Kind     string     `json:"kind"` // advice or done
	At       time.Time  `json:"at"`
	Again    *time.Time `json:"again,omitempty"` // when the same was advised last
	Act      winter.Act `json:"act"`
	Decision string     `json:"decision,omitempty"` // follow, change or decline
	Note     string     `json:"note,omitempty"`
	By       string     `json:"by,omitempty"`
	SaidAt   *time.Time `json:"saidAt,omitempty"`
}

const winterLogCols = `id::text, resource_id::text, kind, at, again, act, decision, note, by_name, said_at`

func scanWinterEntry(r pgx.CollectableRow) (WinterEntry, error) {
	var x WinterEntry
	return x, r.Scan(&x.ID, &x.RouteID, &x.Kind, &x.At, &x.Again, &x.Act, &x.Decision, &x.Note, &x.By, &x.SaidAt)
}

// WinterLog returns the entries of routes from one time up to another, the
// newest first.
func (s *Store) WinterLog(ctx context.Context, routes []string, from, to time.Time, limit int) ([]WinterEntry, error) {
	rows, err := s.db.Query(ctx, `SELECT `+winterLogCols+` FROM winter_log WHERE resource_id = ANY($1::uuid[]) AND at >= $2 AND at < $3 ORDER BY at DESC, id DESC LIMIT $4`, uids(routes), from, to, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWinterEntry)
}

// AddWinterEntry records one.
func (s *Store) AddWinterEntry(ctx context.Context, x *WinterEntry) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := tx.db.QueryRow(ctx, `INSERT INTO winter_log (resource_id, kind, at, act, decision, note, by_name, said_at) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8) RETURNING id::text`,
			uid(x.RouteID), x.Kind, x.At, x.Act, x.Decision, x.Note, x.By, x.SaidAt).Scan(&x.ID); err != nil {
			return mapErr(err)
		}
		if x.Kind != "done" {
			return nil
		}
		_, err := tx.db.Exec(ctx, `UPDATE winter_routes SET due = 'epoch' WHERE resource_id = $1::uuid`, uid(x.RouteID))
		return mapErr(err)
	})
}

// AdviseAgain notes that advice still holds, as it is now.
func (s *Store) AdviseAgain(ctx context.Context, id string, again time.Time, act winter.Act) error {
	_, err := s.db.Exec(ctx, `UPDATE winter_log SET again = $2, act = $3 WHERE id = $1::uuid AND kind = 'advice'`, uid(id), again, act)
	return mapErr(err)
}

// DecideWinter notes what a supervisor said to advice.
func (s *Store) DecideWinter(ctx context.Context, route, id, decision, note, by string, now time.Time) (WinterEntry, error) {
	rows, err := s.db.Query(ctx, `UPDATE winter_log SET decision = $3, note = $4, by_name = $5, said_at = $6 WHERE id = $1::uuid AND resource_id = $2::uuid AND kind = 'advice'
		RETURNING `+winterLogCols, uid(id), uid(route), decision, note, by, now)
	if err != nil {
		return WinterEntry{}, mapErr(err)
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanWinterEntry)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, mapErr(err)
}

// DeleteWinterRound takes back a round that somebody recorded.
func (s *Store) DeleteWinterRound(ctx context.Context, route, id string) error {
	return s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `DELETE FROM winter_log WHERE id = $1::uuid AND resource_id = $2::uuid AND kind = 'done'`, uid(id), uid(route))
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		// What lies on the route was worked out with it.
		_, err = tx.db.Exec(ctx, `UPDATE winter_routes SET due = 'epoch', state = NULL WHERE resource_id = $1::uuid`, uid(route))
		return mapErr(err)
	})
}
