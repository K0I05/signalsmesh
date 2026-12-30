package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/warning"
)

// ErrInUse means that something still needs what was to be deleted.
var ErrInUse = errors.New("still in use")

const systemCols = resourceCols + `, spec, updated_at, template_id::text`

func scanSystem(r pgx.Row) (model.System, error) {
	var s model.System
	var labels, spec []byte
	if err := r.Scan(&s.ID, &s.Kind, &s.OwnerWorkspace, &s.Name, &labels, &s.DeviceTypeID, &s.CreatedAt, &spec, &s.UpdatedAt, &s.TemplateID); err != nil {
		return s, mapErr(err)
	}
	return s, errors.Join(json.Unmarshal(labels, &s.Labels), json.Unmarshal(spec, &s.Spec))
}

// CreateSystem inserts a system.
func (s *Store) CreateSystem(ctx context.Context, y model.System) (model.System, error) {
	spec, _ := json.Marshal(y.Spec)
	return scanSystem(s.db.QueryRow(ctx, `INSERT INTO resources (kind, owner_workspace, name, labels, spec, template_id)
		VALUES ('system', $1, $2, $3, $4, $5) RETURNING `+systemCols, y.OwnerWorkspace, y.Name, labelsJSON(y.Labels), spec, y.TemplateID))
}

// UpdateSystem replaces a system's name, labels, spec and template.
func (s *Store) UpdateSystem(ctx context.Context, y model.System) (model.System, error) {
	spec, _ := json.Marshal(y.Spec)
	return scanSystem(s.db.QueryRow(ctx, `UPDATE resources SET name = $2, labels = $3, spec = $4, template_id = $5, updated_at = now()
		WHERE id = $1::uuid AND kind = 'system' RETURNING `+systemCols, uid(y.ID), y.Name, labelsJSON(y.Labels), spec, y.TemplateID))
}

// GetSystem returns one system.
func (s *Store) GetSystem(ctx context.Context, id string) (model.System, error) {
	return scanSystem(s.db.QueryRow(ctx, `SELECT `+systemCols+` FROM resources WHERE id = $1::uuid AND kind = 'system'`, uid(id)))
}

// Systems lists the systems of the workspaces by name, nil for all.
func (s *Store) Systems(ctx context.Context, workspaces []string) ([]model.System, error) {
	rows, err := s.db.Query(ctx, `SELECT `+systemCols+` FROM resources
		WHERE kind = 'system' AND ($1::uuid[] IS NULL OR owner_workspace = ANY($1::uuid[])) ORDER BY name, id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.System, error) { return scanSystem(r) })
}

const templateCols = resourceCols + `, spec, updated_at, (SELECT count(*) FROM resources y WHERE y.template_id = resources.id)`

func scanTemplate(r pgx.Row) (model.SystemTemplate, error) {
	var t model.SystemTemplate
	var labels, spec []byte
	if err := r.Scan(&t.ID, &t.Kind, &t.OwnerWorkspace, &t.Name, &labels, &t.DeviceTypeID, &t.CreatedAt, &spec, &t.UpdatedAt, &t.Systems); err != nil {
		return t, mapErr(err)
	}
	return t, errors.Join(json.Unmarshal(labels, &t.Labels), json.Unmarshal(spec, &t.Design))
}

// CreateSystemTemplate inserts a template.
func (s *Store) CreateSystemTemplate(ctx context.Context, t model.SystemTemplate) (model.SystemTemplate, error) {
	spec, _ := json.Marshal(t.Design)
	return scanTemplate(s.db.QueryRow(ctx, `INSERT INTO resources (kind, owner_workspace, name, spec) VALUES ('template', $1, $2, $3)
		RETURNING `+templateCols, t.OwnerWorkspace, t.Name, spec))
}

// UpdateSystemTemplate replaces a template's name and design.
func (s *Store) UpdateSystemTemplate(ctx context.Context, t model.SystemTemplate) (model.SystemTemplate, error) {
	spec, _ := json.Marshal(t.Design)
	return scanTemplate(s.db.QueryRow(ctx, `UPDATE resources SET name = $2, spec = $3, updated_at = now()
		WHERE id = $1::uuid AND kind = 'template' RETURNING `+templateCols, uid(t.ID), t.Name, spec))
}

// GetSystemTemplate returns one template.
func (s *Store) GetSystemTemplate(ctx context.Context, id string) (model.SystemTemplate, error) {
	return scanTemplate(s.db.QueryRow(ctx, `SELECT `+templateCols+` FROM resources WHERE id = $1::uuid AND kind = 'template'`, uid(id)))
}

// SystemTemplates lists the templates of the workspaces by name, nil for all.
func (s *Store) SystemTemplates(ctx context.Context, workspaces []string) ([]model.SystemTemplate, error) {
	rows, err := s.db.Query(ctx, `SELECT `+templateCols+` FROM resources
		WHERE kind = 'template' AND ($1::uuid[] IS NULL OR owner_workspace = ANY($1::uuid[])) ORDER BY name, id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.SystemTemplate, error) { return scanTemplate(r) })
}

// DeleteSystemTemplate removes a template that no system follows, or returns
// ErrInUse.
func (s *Store) DeleteSystemTemplate(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The lock keeps new systems from following it meanwhile.
		if err := tx.QueryRow(ctx, `SELECT id::text FROM resources WHERE id = $1::uuid AND kind = 'template' FOR UPDATE`, uid(id)).Scan(&id); err != nil {
			return mapErr(err)
		}
		tag, err := tx.Exec(ctx, `DELETE FROM resources t WHERE id = $1::uuid AND NOT EXISTS (SELECT 1 FROM resources y WHERE y.template_id = t.id)`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrInUse
		}
		return err
	})
}

// ---- views of the map ----

// MapView is a set of filters and a part of the map that is kept.
type MapView struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Shared      bool            `json:"shared"` // everyone in the workspace has it
	Spec        json.RawMessage `json:"spec"`
}

const viewCols = `id::text, workspace_id::text, name, user_id IS NULL, spec`

func scanView(r pgx.Row) (MapView, error) {
	var v MapView
	return v, mapErr(r.Scan(&v.ID, &v.WorkspaceID, &v.Name, &v.Shared, &v.Spec))
}

// MapViews lists a user's own views of a workspace and the shared ones.
func (s *Store) MapViews(ctx context.Context, ws, user string) ([]MapView, error) {
	rows, err := s.db.Query(ctx, `SELECT `+viewCols+` FROM map_views
		WHERE workspace_id = $1::uuid AND (user_id IS NULL OR user_id = $2::uuid) ORDER BY name, id`, uid(ws), user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (MapView, error) { return scanView(r) })
}

// SaveMapView keeps a view, in place of the one of the same name if there is
// one.
func (s *Store) SaveMapView(ctx context.Context, v MapView, user string) (MapView, error) {
	var owner *string
	if !v.Shared {
		owner = &user
	}
	return scanView(s.db.QueryRow(ctx, `INSERT INTO map_views (workspace_id, user_id, name, spec) VALUES ($1, $2, $3, $4)
		ON CONFLICT (workspace_id, user_id, name) DO UPDATE SET spec = EXCLUDED.spec RETURNING `+viewCols, v.WorkspaceID, owner, v.Name, v.Spec))
}

// GetMapView returns a view that is shared or the user's own.
func (s *Store) GetMapView(ctx context.Context, id, user string) (MapView, error) {
	return scanView(s.db.QueryRow(ctx, `SELECT `+viewCols+` FROM map_views WHERE id = $1::uuid AND (user_id IS NULL OR user_id = $2::uuid)`, uid(id), user))
}

// DeleteMapView removes a view.
func (s *Store) DeleteMapView(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM map_views WHERE id = $1::uuid`, uid(id))
	return err
}

// ---- the whole install at a glance ----

// Glance is what the map and the list of what needs attention are made from.
type Glance struct {
	Resources []model.Resource // devices and assets, by ID
	Seen      map[string]time.Time
	Positions map[string]map[string]Point     // by resource and stream
	Notes     map[string]map[string]Attribute // by resource and scope/key
	Alarms    []OpenAlarm
	Systems   []model.System
	Templates map[string]model.SystemDesign
	Types     map[string]string           // names of device types
	States    map[string]map[string]Point // the streams that tell the state of systems
	Parents   map[string]string           // workspaces
}

// OpenAlarm is the little a map needs of an alarm that is open and not shelved.
type OpenAlarm struct {
	ID          string    `json:"id"`
	ResourceID  string    `json:"-"`
	WorkspaceID string    `json:"workspaceId"`
	Rule        string    `json:"rule,omitempty"`
	Severity    string    `json:"severity"`
	RaisedAt    time.Time `json:"raisedAt"`
	Acked       bool      `json:"acked,omitempty"`
}

// LookAround reads a Glance. positions and notes name the streams and
// attributes that say where something is.
func (s *Store) LookAround(ctx context.Context, positions, notes []string) (*Glance, error) {
	return s.look(ctx, nil, nil, positions, notes)
}

// look reads a Glance of some workspaces, or of all, now or as it was at a
// time.
func (s *Store) look(ctx context.Context, workspaces []string, at *time.Time, positions, notes []string) (*Glance, error) {
	g := &Glance{Seen: map[string]time.Time{}, Notes: map[string]map[string]Attribute{}, Templates: map[string]model.SystemDesign{}, Types: map[string]string{}}
	rows, err := s.db.Query(ctx, `SELECT `+resourceCols+` FROM resources
		WHERE kind IN ('device', 'asset') AND ($1::uuid[] IS NULL OR owner_workspace = ANY($1::uuid[])) ORDER BY id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	if g.Resources, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) }); err != nil {
		return nil, err
	}
	if at == nil {
		rows, err = s.db.Query(ctx, `SELECT resource_id::text, max(ts) FROM stream_latest GROUP BY resource_id`)
	} else {
		rows, err = s.db.Query(ctx, `SELECT x.id::text, max(x.ts) FROM (`+lastBefore("l.resource_id AS id, p.ts AS ts", `l.resource_id IN (SELECT id FROM resources WHERE owner_workspace = ANY($2::uuid[]))`)+`) x GROUP BY x.id`, *at, uids(workspaces))
	}
	if err != nil {
		return nil, err
	}
	var id string
	var seen time.Time
	if _, err = pgx.ForEachRow(rows, []any{&id, &seen}, func() error { g.Seen[id] = seen; return nil }); err != nil {
		return nil, err
	}
	latest := func(streams []string) (map[string]map[string]Point, error) {
		if at == nil {
			return s.latestOf(ctx, streams)
		}
		return s.latestBefore(ctx, *at, workspaces, streams)
	}
	if g.Positions, err = latest(positions); err != nil {
		return nil, err
	}
	if rows, err = s.db.Query(ctx, `SELECT resource_id::text, scope, key, value, updated_at FROM device_attributes
		WHERE key = ANY($1) AND ($2::uuid[] IS NULL OR resource_id IN (SELECT id FROM resources WHERE owner_workspace = ANY($2::uuid[])))`, notes, uids(workspaces)); err != nil {
		return nil, err
	}
	var a Attribute
	if _, err = pgx.ForEachRow(rows, []any{&id, &a.Scope, &a.Key, &a.Value, &a.UpdatedAt}, func() error {
		if g.Notes[id] == nil {
			g.Notes[id] = map[string]Attribute{}
		}
		a.Value = slices.Clone(a.Value)
		g.Notes[id][a.Scope+"/"+a.Key] = a
		return nil
	}); err != nil {
		return nil, err
	}
	if at == nil {
		rows, err = s.db.Query(ctx, `SELECT a.id::text, a.resource_id::text, a.workspace_id::text, r.name, a.severity, a.raised_at, a.acked_at IS NOT NULL
			FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id WHERE a.cleared_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM alarm_shelves s WHERE s.rule_id = a.rule_id AND s.resource_id = a.resource_id AND s.until > now())
			ORDER BY a.raised_at DESC, a.id`)
	} else {
		rows, err = s.db.Query(ctx, `SELECT a.id::text, a.resource_id::text, a.workspace_id::text, r.name, a.severity, a.raised_at, COALESCE(a.acked_at <= $1, false)
			FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id WHERE a.workspace_id = ANY($2::uuid[]) AND `+openThen+`
			ORDER BY a.raised_at DESC, a.id`, *at, uids(workspaces))
	}
	if err != nil {
		return nil, err
	}
	var o OpenAlarm
	if _, err = pgx.ForEachRow(rows, []any{&o.ID, &o.ResourceID, &o.WorkspaceID, &o.Rule, &o.Severity, &o.RaisedAt, &o.Acked}, func() error {
		g.Alarms = append(g.Alarms, o)
		return nil
	}); err != nil {
		return nil, err
	}
	if g.Systems, err = s.Systems(ctx, workspaces); err != nil {
		return nil, err
	}
	if rows, err = s.db.Query(ctx, `SELECT id::text, name FROM device_types`); err != nil {
		return nil, err
	}
	var name string
	if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { g.Types[id] = name; return nil }); err != nil {
		return nil, err
	}
	templates, err := s.SystemTemplates(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, t := range templates {
		g.Templates[t.ID] = t.Design
	}
	telling := []string{warning.StreamLevel, warning.StreamMissing}
	for _, y := range g.Systems {
		if d := g.DesignOf(y); d.State != nil && !slices.Contains(telling, d.State.Stream) {
			telling = append(telling, d.State.Stream)
		}
	}
	if g.States, err = latest(telling); err != nil {
		return nil, err
	}
	g.Parents, err = s.WorkspaceParents(ctx)
	return g, err
}

// DesignOf returns the design a system follows.
func (g *Glance) DesignOf(y model.System) model.SystemDesign {
	if y.TemplateID != nil {
		return g.Templates[*y.TemplateID]
	}
	if y.Spec.Design != nil {
		return *y.Spec.Design
	}
	return model.SystemDesign{}
}

// latestOf returns the last values of some streams, of every resource, without
// bad ones.
func (s *Store) latestOf(ctx context.Context, streams []string) (map[string]map[string]Point, error) {
	if len(streams) == 0 {
		return map[string]map[string]Point{}, nil
	}
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, stream, ts, num, txt FROM stream_latest WHERE stream = ANY($1) AND `+notBad, streams)
	if err != nil {
		return nil, err
	}
	return collectPoints(rows)
}

func collectPoints(rows pgx.Rows) (map[string]map[string]Point, error) {
	out := map[string]map[string]Point{}
	var id, stream string
	var p Point
	var num *float64
	var txt *string
	_, err := pgx.ForEachRow(rows, []any{&id, &stream, &p.TS, &num, &txt}, func() error {
		if out[id] == nil {
			out[id] = map[string]Point{}
		}
		p.Value = joinValue(num, txt)
		out[id][stream] = p
		return nil
	})
	return out, err
}
