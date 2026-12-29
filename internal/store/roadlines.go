package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/terrain"
)

// RoadLine is a road that is forecast stretch by stretch.
type RoadLine struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time // when to look again
	Hour      time.Time // of the forecast
	Problem   string    // why there is no new one
	Note      string    // what it had to do without
	Soon      bool      // ice is likely within hours
	Cells     []string  // of road_weather that it needs
	// Terrain and Memory are by stretch.Key of the places.
	Terrain   map[string]terrain.Land
	Memory    map[string]roadcast.StretchMemory
	Stretches []stretch.Stretch
}

const (
	roadLineFrom = ` FROM resources d LEFT JOIN device_attributes a ON a.resource_id = d.id AND a.scope = 'server' AND a.key = '` + stretch.SetupKey + `'
		LEFT JOIN road_lines r ON r.resource_id = d.id WHERE d.kind = 'asset'`
	roadLineCols = `d.id::text, d.owner_workspace::text, coalesce(a.value, '{}'), coalesce(r.due, 'epoch'), coalesce(r.hour, 'epoch'), coalesce(r.problem, ''), coalesce(r.note, ''),
		coalesce(r.soon, false), coalesce(r.cells, '{}')`
)

// DueRoadLines returns the ids of roads that need a forecast, or whose
// warning has to end because nobody wants one any more. Of parts, it looks at
// the roads of one, so that servers can share them.
func (s *Store) DueRoadLines(ctx context.Context, now time.Time, part, parts int) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT d.id::text`+roadLineFrom+` AND d.id IN (
			SELECT resource_id FROM device_attributes WHERE scope = 'server' AND key = '`+stretch.SetupKey+`' AND value @> '{"enabled": true}'
			UNION SELECT resource_id FROM road_lines WHERE soon)
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (r.due IS NULL OR r.due <= $1)
		ORDER BY coalesce(r.due, 'epoch'), d.id`, now, part, parts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RoadLine returns one road with all that is known. Its setup is {} if there
// is none.
func (s *Store) RoadLine(ctx context.Context, id string) (RoadLine, error) {
	var x RoadLine
	err := s.db.QueryRow(ctx, `SELECT `+roadLineCols+`, r.terrain, r.memory, r.stretches`+roadLineFrom+` AND d.id = $1::uuid`, uid(id)).
		Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &x.Hour, &x.Problem, &x.Note, &x.Soon, &x.Cells, &x.Terrain, &x.Memory, &x.Stretches)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, mapErr(err)
}

// RoadLines returns those of some assets whose roads are forecast, without
// Terrain and Memory.
func (s *Store) RoadLines(ctx context.Context, ids []string) ([]RoadLine, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roadLineCols+`, r.stretches`+roadLineFrom+` AND a.value @> '{"enabled": true}' AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RoadLine, error) {
		var x RoadLine
		return x, r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &x.Hour, &x.Problem, &x.Note, &x.Soon, &x.Cells, &x.Stretches)
	})
}

// RoadLineCells returns the cells of the public weather that roads need.
func (s *Store) RoadLineCells(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT unnest(r.cells)`+roadLineFrom+` AND a.value @> '{"enabled": true}'`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetRoadLine keeps what was found, and not the setup. seen is Due as it was
// read: if someone changed the road meanwhile, it stays due.
func (s *Store) SetRoadLine(ctx context.Context, x RoadLine, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var hour *time.Time
		if x.Hour.Unix() > 0 {
			hour = &x.Hour
		}
		if x.Cells == nil {
			x.Cells = []string{}
		}
		_, err := tx.db.Exec(ctx, `INSERT INTO road_lines AS r (resource_id, due, hour, problem, note, soon, cells, terrain, memory, stretches) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (resource_id) DO UPDATE SET due = CASE WHEN r.due = $11 THEN EXCLUDED.due ELSE r.due END, hour = EXCLUDED.hour, problem = EXCLUDED.problem,
				note = EXCLUDED.note, soon = EXCLUDED.soon, cells = EXCLUDED.cells, terrain = EXCLUDED.terrain, memory = EXCLUDED.memory, stretches = EXCLUDED.stretches`,
			uid(x.ID), x.Due, hour, x.Problem, x.Note, x.Soon, x.Cells, x.Terrain, x.Memory, x.Stretches, seen)
		return mapErr(err)
	})
}

// RoadStationsIn returns the stations of some workspaces whose road is
// forecast.
func (s *Store) RoadStationsIn(ctx context.Context, workspaces []string) ([]RoadStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roadStationCols+roadEnabled+` AND EXISTS (SELECT 1 FROM resources d WHERE d.id = a.resource_id AND d.owner_workspace = ANY($1::uuid[]))
		ORDER BY a.resource_id`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRoadStation)
}

// RoadForecastsAt returns what stations forecast at an hour, by station, each
// from the source that it uses.
func (s *Store) RoadForecastsAt(ctx context.Context, ids []string, hour time.Time) (map[string]RoadForecast, error) {
	rows, err := s.db.Query(ctx, `SELECT f.resource_id::text, f.source, f.made_at, f.forecast FROM road_forecasts f JOIN road_stations r ON r.resource_id = f.resource_id AND r.source = f.source
		WHERE f.resource_id = ANY($1::uuid[]) AND f.made_at = $2`, uids(ids), hour)
	if err != nil {
		return nil, err
	}
	out := map[string]RoadForecast{}
	var id string
	var f RoadForecast
	_, err = pgx.ForEachRow(rows, []any{&id, &f.Source, &f.MadeAt, &f.RoadForecastBody}, func() error {
		out[id] = f
		f = RoadForecast{}
		return nil
	})
	return out, err
}

// AddRoadForecast keeps a forecast for comparison only.
func (s *Store) AddRoadForecast(ctx context.Context, id string, f RoadForecast) error {
	_, err := s.db.Exec(ctx, `INSERT INTO road_forecasts (resource_id, source, made_at, forecast) VALUES ($1::uuid, $2, $3, $4)
		ON CONFLICT (resource_id, source, made_at) DO UPDATE SET forecast = EXCLUDED.forecast`, uid(id), f.Source, f.MadeAt, f.RoadForecastBody)
	return mapErr(err)
}
