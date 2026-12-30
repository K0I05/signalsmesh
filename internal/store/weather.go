package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

// WeatherChoice is what one workspace chose about the weather.
type WeatherChoice struct {
	WorkspaceID string
	Settings    wxalert.Settings
	UpdatedAt   time.Time
	MailProblem string // why the last email about an alert did not go out
}

// WeatherChoices are those of all workspaces that made any.
type WeatherChoices struct {
	By      map[string]WeatherChoice
	Parents map[string]string
}

// Of returns what counts for a workspace: its own choice, or that of the
// nearest one above it. The choice of a workspace without either has no
// WorkspaceID.
func (c WeatherChoices) Of(ws string) WeatherChoice {
	for _, id := range access.Ancestors(ws, func(x string) (string, bool) { p, ok := c.Parents[x]; return p, ok }) {
		if x, ok := c.By[id]; ok {
			return x
		}
	}
	return WeatherChoice{Settings: wxalert.Defaults()}
}

// WeatherChoices reads them.
func (s *Store) WeatherChoices(ctx context.Context) (WeatherChoices, error) {
	out := WeatherChoices{By: map[string]WeatherChoice{}}
	var err error
	if out.Parents, err = s.WorkspaceParents(ctx); err != nil {
		return out, err
	}
	rows, err := s.db.Query(ctx, `SELECT workspace_id::text, spec, updated_at, mail_problem FROM weather_settings`)
	if err != nil {
		return out, err
	}
	var x WeatherChoice
	var raw []byte
	_, err = pgx.ForEachRow(rows, []any{&x.WorkspaceID, &raw, &x.UpdatedAt, &x.MailProblem}, func() error {
		x.Settings = wxalert.Settings{}
		if err := json.Unmarshal(raw, &x.Settings); err != nil {
			return fmt.Errorf("weather settings of workspace %s: %w", x.WorkspaceID, err)
		}
		out.By[x.WorkspaceID] = x
		return nil
	})
	return out, err
}

// SetWeather keeps the choice of a workspace, or with nil drops it.
func (s *Store) SetWeather(ctx context.Context, ws string, settings *wxalert.Settings) error {
	return s.InTx(ctx, func(tx *Store) error {
		var err error
		if settings == nil {
			_, err = tx.db.Exec(ctx, `DELETE FROM weather_settings WHERE workspace_id = $1::uuid`, uid(ws))
		} else {
			_, err = tx.db.Exec(ctx, `INSERT INTO weather_settings (workspace_id, spec) VALUES ($1::uuid, $2)
				ON CONFLICT (workspace_id) DO UPDATE SET spec = EXCLUDED.spec, updated_at = clock_timestamp(), mail_problem = ''`, uid(ws), settings)
		}
		if err != nil {
			return mapErr(err)
		}
		// Alerts and the radar are looked at anew.
		if _, err := tx.db.Exec(ctx, `UPDATE weather_sources SET checked_at = NULL WHERE source = 'match'`); err != nil {
			return err
		}
		_, err = tx.db.Exec(ctx, `UPDATE radar_watches SET at = 'epoch'`)
		return err
	})
}

// SetMailProblem notes why an email about an alert did not go out, or that
// it works again.
func (s *Store) SetMailProblem(ctx context.Context, ws, problem string) error {
	_, err := s.db.Exec(ctx, `UPDATE weather_settings SET mail_problem = $2 WHERE workspace_id = $1::uuid AND mail_problem <> $2`, uid(ws), problem)
	return err
}

// WeatherSource is how reading a source of alerts went.
type WeatherSource struct {
	CheckedAt time.Time
	ReadAt    time.Time // last time that it worked
	Mark      string
	Problem   string
}

// WeatherSources returns them by ID. One that was never read is not there.
func (s *Store) WeatherSources(ctx context.Context) (map[string]WeatherSource, error) {
	rows, err := s.db.Query(ctx, `SELECT source, coalesce(checked_at, 'epoch'), coalesce(read_at, 'epoch'), mark, problem FROM weather_sources`)
	if err != nil {
		return nil, err
	}
	out := map[string]WeatherSource{}
	var id string
	var x WeatherSource
	_, err = pgx.ForEachRow(rows, []any{&id, &x.CheckedAt, &x.ReadAt, &x.Mark, &x.Problem}, func() error { out[id] = x; return nil })
	return out, err
}

// SetWeatherSource keeps how reading a source went.
func (s *Store) SetWeatherSource(ctx context.Context, id string, x WeatherSource) error {
	return s.InTx(ctx, func(tx *Store) error { return tx.setWeatherSource(ctx, id, x) })
}

func (s *Store) setWeatherSource(ctx context.Context, id string, x WeatherSource) error {
	_, err := s.db.Exec(ctx, `INSERT INTO weather_sources (source, checked_at, read_at, mark, problem) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (source) DO UPDATE SET checked_at = EXCLUDED.checked_at, read_at = EXCLUDED.read_at, mark = EXCLUDED.mark, problem = EXCLUDED.problem`,
		id, x.CheckedAt, x.ReadAt, x.Mark, x.Problem)
	return err
}

// ReplaceAlerts keeps the whole list that a source has now, together with
// how reading it went.
func (s *Store) ReplaceAlerts(ctx context.Context, source string, list []wxalert.Alert, x WeatherSource) error {
	return s.InTx(ctx, func(tx *Store) error {
		ids := make([]string, len(list))
		batch := &pgx.Batch{}
		for i, a := range list {
			ids[i] = a.ID
			var shape any
			if len(a.Shape) > 0 {
				shape = a.Shape
			}
			batch.Queue(`INSERT INTO weather_alerts (source, id, body, shape) VALUES ($1, $2, $3, $4)
				ON CONFLICT (source, id) DO UPDATE SET body = EXCLUDED.body, shape = EXCLUDED.shape, gone_at = NULL`, source, a.ID, a, shape)
		}
		batch.Queue(`UPDATE weather_alerts SET gone_at = $3 WHERE source = $1 AND NOT id = ANY($2) AND gone_at IS NULL`, source, ids, x.CheckedAt)
		if err := tx.db.(pgx.Tx).SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
		return tx.setWeatherSource(ctx, source, x)
	})
}

// PruneAlerts deletes those that are long gone.
func (s *Store) PruneAlerts(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM weather_alerts WHERE gone_at < $1`, before)
	return err
}

func (s *Store) alerts(ctx context.Context, shapes bool, where string, args ...any) ([]wxalert.Alert, error) {
	shape := `NULL::jsonb`
	if shapes {
		shape = `shape`
	}
	rows, err := s.db.Query(ctx, `SELECT body, `+shape+` FROM weather_alerts WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (wxalert.Alert, error) {
		var a wxalert.Alert
		var body, shape []byte
		if err := r.Scan(&body, &shape); err != nil {
			return a, err
		}
		if err := json.Unmarshal(body, &a); err != nil || shape == nil {
			return a, err
		}
		return a, json.Unmarshal(shape, &a.Shape)
	})
}

// Alerts returns those that are in force, with the area of each if shapes is
// set. Areas made of zones are put together; missing lists the zones whose
// shape is not known yet.
func (s *Store) Alerts(ctx context.Context, now time.Time, shapes bool) (list []wxalert.Alert, missing map[string]bool, err error) {
	if list, err = s.alerts(ctx, shapes, `gone_at IS NULL`); err != nil {
		return nil, nil, err
	}
	kept := list[:0]
	var names []string
	for _, a := range list {
		if !a.Over(now) {
			kept = append(kept, a)
			names = append(names, a.Zones...)
		}
	}
	if !shapes || len(names) == 0 {
		return kept, nil, nil
	}
	rows, err := s.db.Query(ctx, `SELECT name, shape FROM weather_zones WHERE name = ANY($1)`, names)
	if err != nil {
		return nil, nil, err
	}
	zones := map[string]wxalert.Shape{}
	var name string
	var raw []byte
	if _, err := pgx.ForEachRow(rows, []any{&name, &raw}, func() error {
		var z wxalert.Shape
		if raw != nil {
			if err := json.Unmarshal(raw, &z); err != nil {
				return err
			}
		}
		zones[name] = z
		return nil
	}); err != nil {
		return nil, nil, err
	}
	missing = map[string]bool{}
	for i := range kept {
		for _, n := range kept[i].Zones {
			if z, ok := zones[n]; ok {
				kept[i].Shape = append(kept[i].Shape, z...)
			} else {
				missing[n] = true
			}
		}
	}
	return kept, missing, nil
}

// AlertsVersion changes whenever what Alerts returns may have changed, apart
// from alerts whose time is up.
func (s *Store) AlertsVersion(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRow(ctx, `SELECT coalesce((SELECT string_agg(source || mark, ',' ORDER BY source) FROM weather_sources), '') ||
		(SELECT count(*)::text || coalesce(max(read_at)::text, '') FROM weather_zones)`).Scan(&v)
	return v, err
}

// Alert returns one, also when it is over, without its area.
func (s *Store) Alert(ctx context.Context, source, id string) (wxalert.Alert, bool, error) {
	list, err := s.alerts(ctx, false, `source = $1 AND id = $2`, source, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return wxalert.Alert{}, false, err
	}
	var gone bool
	err = s.db.QueryRow(ctx, `SELECT gone_at IS NOT NULL FROM weather_alerts WHERE source = $1 AND id = $2`, source, id).Scan(&gone)
	return list[0], gone, err
}

// SetZone keeps the shape of a zone; nil says that there is none.
func (s *Store) SetZone(ctx context.Context, name string, z wxalert.Shape, now time.Time) error {
	var shape any
	if len(z) > 0 {
		shape = z
	}
	_, err := s.db.Exec(ctx, `INSERT INTO weather_zones (name, shape, read_at) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET shape = EXCLUDED.shape, read_at = EXCLUDED.read_at`, name, shape, now)
	return err
}

// DropOldZones forgets zones so that they are read again: their borders
// change now and then, and one that was missing may exist by now.
func (s *Store) DropOldZones(ctx context.Context, before, missingBefore time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM weather_zones WHERE read_at < $1 OR shape IS NULL AND read_at < $2`, before, missingBefore)
	return err
}

// AlertPlace is a device or asset that an alert touches.
type AlertPlace struct {
	ResourceID string
	Source     string
	AlertID    string
	Acts       bool
}

// AlertPlaces returns all, or those of some resources.
func (s *Store) AlertPlaces(ctx context.Context, ids []string) ([]AlertPlace, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, source, alert_id, acts FROM weather_alert_places WHERE $1::uuid[] IS NULL OR resource_id = ANY($1::uuid[])`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AlertPlace])
}

// TouchedPlace is one with its name, for lists.
type TouchedPlace struct {
	AlertPlace
	Name      string
	Kind      string
	Workspace string
}

// TouchedIn lists the places in some workspaces that alerts touch.
func (s *Store) TouchedIn(ctx context.Context, workspaces []string) ([]TouchedPlace, error) {
	rows, err := s.db.Query(ctx, `SELECT p.resource_id::text, p.source, p.alert_id, p.acts, r.name, r.kind, r.owner_workspace::text
		FROM weather_alert_places p JOIN resources r ON r.id = p.resource_id WHERE r.owner_workspace = ANY($1::uuid[]) ORDER BY r.name, r.id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TouchedPlace, error) {
		var x TouchedPlace
		return x, r.Scan(&x.ResourceID, &x.Source, &x.AlertID, &x.Acts, &x.Name, &x.Kind, &x.Workspace)
	})
}

// SetAlertPlaces adds and drops touched places.
func (s *Store) SetAlertPlaces(ctx context.Context, add, drop []AlertPlace) error {
	if len(add)+len(drop) == 0 {
		return nil
	}
	return s.InTx(ctx, func(tx *Store) error {
		batch := &pgx.Batch{}
		for _, x := range drop {
			batch.Queue(`DELETE FROM weather_alert_places WHERE resource_id = $1::uuid AND source = $2 AND alert_id = $3`, x.ResourceID, x.Source, x.AlertID)
		}
		for _, x := range add {
			// The place may have been deleted meanwhile.
			batch.Queue(`INSERT INTO weather_alert_places (resource_id, source, alert_id, acts) SELECT $1::uuid, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM resources WHERE id = $1::uuid)
				ON CONFLICT (resource_id, source, alert_id) DO UPDATE SET acts = EXCLUDED.acts`, x.ResourceID, x.Source, x.AlertID, x.Acts)
		}
		return tx.db.(pgx.Tx).SendBatch(ctx, batch).Close()
	})
}

// AlertStreams is what the streams of a place last said.
type AlertStreams struct {
	ResourceID string
	Values     map[string]any
	TS         time.Time
}

// AlertStreams returns them by resource.
func (s *Store) AlertStreams(ctx context.Context) (map[string]AlertStreams, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, vals, ts FROM weather_alert_streams`)
	if err != nil {
		return nil, err
	}
	out := map[string]AlertStreams{}
	var x AlertStreams
	_, err = pgx.ForEachRow(rows, []any{&x.ResourceID, &x.Values, &x.TS}, func() error {
		out[x.ResourceID] = x
		x.Values = nil
		return nil
	})
	return out, err
}

// SetAlertStreams keeps them, and forgets those of the places in drop.
func (s *Store) SetAlertStreams(ctx context.Context, set []AlertStreams, drop []string) error {
	if len(set)+len(drop) == 0 {
		return nil
	}
	return s.InTx(ctx, func(tx *Store) error {
		batch := &pgx.Batch{}
		for _, x := range set {
			batch.Queue(`INSERT INTO weather_alert_streams (resource_id, vals, ts) SELECT $1::uuid, $2, $3 WHERE EXISTS (SELECT 1 FROM resources WHERE id = $1::uuid)
				ON CONFLICT (resource_id) DO UPDATE SET vals = EXCLUDED.vals, ts = EXCLUDED.ts`, x.ResourceID, x.Values, x.TS)
		}
		batch.Queue(`DELETE FROM weather_alert_streams WHERE resource_id = ANY($1::uuid[])`, uids(append([]string{}, drop...)))
		return tx.db.(pgx.Tx).SendBatch(ctx, batch).Close()
	})
}

// ManagedRule returns the rule that the engine keeps for something, and
// makes it if there is none.
func (s *Store) ManagedRule(ctx context.Context, ws, managed, name string, spec json.RawMessage) (AlarmRule, error) {
	return scanRule(s.db.QueryRow(ctx, `INSERT INTO alarm_rules (workspace_id, name, spec, enabled, managed) VALUES ($1::uuid, $2, $3, false, $4)
		ON CONFLICT (workspace_id, managed) WHERE managed <> '' DO UPDATE SET name = EXCLUDED.name RETURNING `+ruleCols, uid(ws), name, spec, managed))
}

// ManagedAlarm is an open alarm of such a rule.
type ManagedAlarm struct {
	ID, WorkspaceID, ResourceID, Managed string
}

// ManagedAlarms lists the open ones.
func (s *Store) ManagedAlarms(ctx context.Context) ([]ManagedAlarm, error) {
	rows, err := s.db.Query(ctx, `SELECT a.id::text, a.workspace_id::text, a.resource_id::text, r.managed FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id
		WHERE a.cleared_at IS NULL AND r.managed <> ''`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ManagedAlarm])
}

// SetAlarmAbout keeps the official words behind an alarm.
func (s *Store) SetAlarmAbout(ctx context.Context, id string, about AlarmAbout) error {
	_, err := s.db.Exec(ctx, `UPDATE alarms SET about = $2 WHERE id = $1::uuid AND about IS DISTINCT FROM $2::jsonb`, uid(id), about)
	return err
}

// AlertMail is an alert that the people of a workspace were told about.
type AlertMail struct {
	WorkspaceID string
	Key         string
	Level       int
	Places      []string
	Name        string
	GoneSince   *time.Time
}

// AlertMails returns all.
func (s *Store) AlertMails(ctx context.Context) ([]AlertMail, error) {
	rows, err := s.db.Query(ctx, `SELECT workspace_id::text, key, level, places, name, gone_since FROM weather_alert_mails`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AlertMail])
}

// SetAlertMail keeps one.
func (s *Store) SetAlertMail(ctx context.Context, m AlertMail) error {
	_, err := s.db.Exec(ctx, `INSERT INTO weather_alert_mails (workspace_id, key, level, places, name, gone_since) VALUES ($1::uuid, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id, key) DO UPDATE SET level = EXCLUDED.level, places = EXCLUDED.places, name = EXCLUDED.name, gone_since = EXCLUDED.gone_since`,
		uid(m.WorkspaceID), m.Key, m.Level, m.Places, m.Name, m.GoneSince)
	if err = mapErr(err); errors.Is(err, ErrNotFound) {
		return nil // the workspace was just deleted
	}
	return err
}

// DropAlertMail forgets one.
func (s *Store) DropAlertMail(ctx context.Context, ws, key string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM weather_alert_mails WHERE workspace_id = $1::uuid AND key = $2`, uid(ws), key)
	return err
}
