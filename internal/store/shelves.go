package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Shelf sets a rule's alarms on one device aside for a while. They are still
// raised and cleared, but nobody is told.
type Shelf struct {
	ID            string    `json:"id"`
	RuleID        string    `json:"ruleId"`
	RuleName      string    `json:"ruleName"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
	ResourceID    string    `json:"resourceId"`
	ResourceName  string    `json:"resourceName"`
	Since         time.Time `json:"since"`
	Until         time.Time `json:"until"`
	Reason        string    `json:"reason"`
	SetBy         string    `json:"setBy"`
	SetAt         time.Time `json:"setAt"`
	Open          bool      `json:"open"` // the alarm is on now
	EndedEarly    bool      `json:"-"`
}

const shelfSelect = `SELECT s.id::text, s.rule_id::text, r.name, r.workspace_id::text, w.name, s.resource_id::text, res.name, s.since, s.until,
	s.reason, s.set_by_name, s.set_at, EXISTS (SELECT 1 FROM alarms a WHERE a.rule_id = s.rule_id AND a.resource_id = s.resource_id AND a.cleared_at IS NULL), s.ended_early
	FROM alarm_shelves s JOIN alarm_rules r ON r.id = s.rule_id JOIN workspaces w ON w.id = r.workspace_id JOIN resources res ON res.id = s.resource_id `

func scanShelf(r pgx.Row) (Shelf, error) {
	var s Shelf
	err := r.Scan(&s.ID, &s.RuleID, &s.RuleName, &s.WorkspaceID, &s.WorkspaceName, &s.ResourceID, &s.ResourceName, &s.Since, &s.Until,
		&s.Reason, &s.SetBy, &s.SetAt, &s.Open, &s.EndedEarly)
	return s, mapErr(err)
}

func (s *Store) shelves(ctx context.Context, sql string, args ...any) ([]Shelf, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Shelf, error) { return scanShelf(r) })
}

// Shelves lists what is set aside now in the workspaces, what ends first first.
func (s *Store) Shelves(ctx context.Context, workspaces []string, now time.Time) ([]Shelf, error) {
	return s.shelves(ctx, shelfSelect+`WHERE r.workspace_id = ANY($1::uuid[]) AND s.until > $2 ORDER BY s.until, r.name LIMIT 1000`, uids(workspaces), now)
}

// GetShelf returns one shelf.
func (s *Store) GetShelf(ctx context.Context, id string) (Shelf, error) {
	return scanShelf(s.db.QueryRow(ctx, shelfSelect+`WHERE s.id = $1::uuid`, uid(id)))
}

// ShelveAlarm sets an alarm aside, and whatever its rule raises on that device
// until then. Doing it again changes for how long.
func (s *Store) ShelveAlarm(ctx context.Context, a Alarm, until time.Time, reason, by string, now time.Time) (Alarm, error) {
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `INSERT INTO alarm_shelves (rule_id, resource_id, since, until, reason, set_by_name, set_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $3)
			ON CONFLICT (rule_id, resource_id) DO UPDATE SET until = EXCLUDED.until, reason = EXCLUDED.reason,
				set_by_name = EXCLUDED.set_by_name, set_at = EXCLUDED.set_at, ended_early = false`,
			a.RuleID, a.ResourceID, now, until, reason, by); err != nil {
			return mapErr(err)
		}
		return tx.logIn(ctx, a.WorkspaceID, a.ResourceID, a.ResourceName, now, LogShelf,
			fmt.Sprintf("Alarm %s shelved until %s: %s", a.RuleName, until.UTC().Format("Jan 2 15:04 MST"), reason), by)
	})
	if err != nil {
		return a, err
	}
	return s.alarmChanged(ctx, a.ID)
}

// Unshelve ends a shelf before its time. The engine tells people about it if
// the alarm is still on.
func (s *Store) Unshelve(ctx context.Context, x Shelf, by string, now time.Time) error {
	err := s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `UPDATE alarm_shelves SET until = $2, ended_early = true WHERE id = $1::uuid AND until > $2`, x.ID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return tx.logIn(ctx, x.WorkspaceID, x.ResourceID, x.ResourceName, now, LogShelf, fmt.Sprintf("Alarm %s taken off the shelf", x.RuleName), by)
	})
	if err == nil {
		s.touch(ChangeAlarm, x.ResourceID)
	}
	return err
}

// Hushed reports whether people are not told about an alarm: it was raised
// while its rule was shelved for the device. Inside a transaction, the shelf
// stays until that is over, so that EndShelves sees the alarm.
func (s *Store) Hushed(ctx context.Context, a Alarm) (bool, error) {
	tag, err := s.db.Exec(ctx, `SELECT 1 FROM alarm_shelves WHERE rule_id = $1::uuid AND resource_id = $2::uuid AND since < $3 FOR SHARE`,
		a.RuleID, a.ResourceID, a.RaisedAt)
	return tag.RowsAffected() > 0, err
}

// EndShelves removes the shelves whose time is over, and returns the alarms
// that are on by then and that nobody was told about. Each is returned once,
// whichever server asks.
func (s *Store) EndShelves(ctx context.Context, now time.Time) ([]Alarm, error) {
	var out []Alarm
	var over []Shelf
	err := s.InTx(ctx, func(tx *Store) error {
		var err error
		if over, err = tx.shelves(ctx, shelfSelect+`WHERE s.until <= $1 ORDER BY s.until LIMIT 500 FOR UPDATE OF s SKIP LOCKED`, now); err != nil {
			return err
		}
		for _, x := range over {
			if _, err := tx.db.Exec(ctx, `DELETE FROM alarm_shelves WHERE id = $1::uuid`, x.ID); err != nil {
				return err
			}
			if !x.EndedEarly {
				if err := tx.logIn(ctx, x.WorkspaceID, x.ResourceID, x.ResourceName, now, LogShelf, fmt.Sprintf("Alarm %s is off the shelf: its time was up", x.RuleName), ""); err != nil {
					return err
				}
			}
			open, err := tx.OpenAlarms(ctx, x.RuleID)
			if err != nil {
				return err
			}
			if a, ok := open[x.ResourceID]; ok && a.RaisedAt.After(x.Since) {
				out = append(out, a)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, x := range over {
		s.touch(ChangeAlarm, x.ResourceID)
	}
	return out, nil
}
