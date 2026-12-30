package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/radar"
)

// RadarWatch is a device or asset that the weather radar is watched for.
type RadarWatch struct {
	ID       string
	Asset    bool
	Owner    string // its workspace
	Setup    json.RawMessage
	At       time.Time // of the last radar picture
	Problem  string
	Soon     bool
	Misses   int
	Freezing bool
	Outlook  *radar.Outlook
}

const radarWatchCols = `d.id::text, d.kind = 'asset', d.owner_workspace::text, coalesce(a.value, '{}'), coalesce(r.at, 'epoch'), coalesce(r.problem, ''), coalesce(r.soon, false), coalesce(r.misses, 0),
	coalesce(r.freezing, false), r.outlook
	FROM resources d LEFT JOIN device_attributes a ON a.resource_id = d.id AND a.scope = 'server' AND a.key = '` + radar.SetupKey + `'
	LEFT JOIN radar_watches r ON r.resource_id = d.id`

func scanRadarWatch(r pgx.CollectableRow) (RadarWatch, error) {
	var x RadarWatch
	return x, r.Scan(&x.ID, &x.Asset, &x.Owner, &x.Setup, &x.At, &x.Problem, &x.Soon, &x.Misses, &x.Freezing, &x.Outlook)
}

// RadarWatches returns what is watched, and what no longer is but still says
// that something comes.
func (s *Store) RadarWatches(ctx context.Context) ([]RadarWatch, error) {
	rows, err := s.db.Query(ctx, `SELECT `+radarWatchCols+` WHERE d.id IN (
			SELECT resource_id FROM device_attributes WHERE scope = 'server' AND key = '`+radar.SetupKey+`' AND value @> '{"enabled": true}'
			UNION SELECT resource_id FROM radar_watches WHERE soon OR freezing) ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRadarWatch)
}

// RadarWatch returns one. What has no setup is not found.
func (s *Store) RadarWatch(ctx context.Context, id string) (RadarWatch, error) {
	rows, err := s.db.Query(ctx, `SELECT `+radarWatchCols+` WHERE a.key IS NOT NULL AND d.id = $1::uuid`, uid(id))
	if err != nil {
		return RadarWatch{}, mapErr(err)
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanRadarWatch)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return x, err
}

// SetRadarWatch keeps what was found, and not the setup.
func (s *Store) SetRadarWatch(ctx context.Context, x RadarWatch) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `INSERT INTO radar_watches (resource_id, at, problem, soon, misses, freezing, outlook) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (resource_id) DO UPDATE SET at = EXCLUDED.at, problem = EXCLUDED.problem, soon = EXCLUDED.soon, misses = EXCLUDED.misses,
				freezing = EXCLUDED.freezing, outlook = EXCLUDED.outlook`, uid(x.ID), x.At, x.Problem, x.Soon, x.Misses, x.Freezing, x.Outlook)
		return mapErr(err)
	})
}

// RadarState is how asking for the radar goes.
type RadarState struct {
	Done      time.Time // the newest picture that all was looked at with
	CheckedAt time.Time
	Problem   string
}

// RadarState returns it.
func (s *Store) RadarState(ctx context.Context) (RadarState, error) {
	var x RadarState
	err := s.db.QueryRow(ctx, `SELECT coalesce(done, 'epoch'), coalesce(checked_at, 'epoch'), problem FROM radar_state`).Scan(&x.Done, &x.CheckedAt, &x.Problem)
	return x, err
}

// SetRadarState keeps it.
func (s *Store) SetRadarState(ctx context.Context, x RadarState) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `UPDATE radar_state SET done = $1, checked_at = $2, problem = $3`, x.Done, x.CheckedAt, x.Problem)
		return err
	})
}

// TakeWeatherRequests counts n requests to the public weather service, unless
// that makes more than most on this day, for the whole install.
func (s *Store) TakeWeatherRequests(ctx context.Context, now time.Time, n, most int) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE road_weather_state SET requests = CASE WHEN day = $1::date THEN requests ELSE 0 END + $2, day = $1::date
		WHERE CASE WHEN day = $1::date THEN requests ELSE 0 END + $2 <= $3`, now.UTC(), n, most)
	return tag.RowsAffected() == 1, err
}

// LastSent returns when some devices last sent something themselves, leaving
// out what the server worked out from the weather.
func (s *Store) LastSent(ctx context.Context, ids []string) (map[string]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT resource_id::text, max(ts) FROM stream_latest
		WHERE resource_id = ANY($1::uuid[]) AND stream NOT LIKE 'radar.%' AND stream NOT LIKE 'forecast.%' AND stream NOT LIKE 'weather_alert.%' GROUP BY 1`, uids(ids))
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	var id string
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &at}, func() error { out[id] = at; return nil })
	return out, err
}
