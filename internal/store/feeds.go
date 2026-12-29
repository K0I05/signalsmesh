package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/model"
)

// FeedStation is a device that a public station is read for.
type FeedStation struct {
	Device    model.Resource       `json:"-"`
	Source    string               `json:"source"`
	Station   string               `json:"station"`
	CheckedAt *time.Time           `json:"checkedAt,omitempty"`
	Problem   string               `json:"problem,omitempty"`
	Fails     int                  `json:"-"`
	Seen      map[string]time.Time `json:"-"`
}

// AddFeedStations makes devices for stations of a source. It leaves out those
// that the workspace has already.
func (s *Store) AddFeedStations(ctx context.Context, ws, source string, stations []feeds.Station, labels map[string]string) (made []model.Resource, had int, err error) {
	err = s.InTx(ctx, func(tx *Store) error {
		// Two people adding the same ones take turns.
		if _, err := tx.db.Exec(ctx, `SELECT 1 FROM workspaces WHERE id = $1::uuid FOR UPDATE`, uid(ws)); err != nil {
			return err
		}
		rows, err := tx.db.Query(ctx, `SELECT f.station, NULL FROM feed_stations f JOIN resources r ON r.id = f.resource_id WHERE r.owner_workspace = $1::uuid AND f.source = $2
			UNION ALL SELECT NULL, name FROM resources WHERE owner_workspace = $1::uuid AND kind = 'device'`, uid(ws), source)
		if err != nil {
			return err
		}
		there, names := map[string]bool{}, map[string]bool{}
		var station, name *string
		if _, err := pgx.ForEachRow(rows, []any{&station, &name}, func() error {
			if station != nil {
				there[*station] = true
			} else {
				names[*name] = true
			}
			return nil
		}); err != nil {
			return err
		}
		for _, x := range stations {
			if there[x.ID] {
				had++
				continue
			}
			there[x.ID] = true
			l := map[string]string{"kind": x.Kind, "feed": source}
			for k, v := range labels {
				l[k] = v
			}
			// Several stations may share the name of their town.
			title := x.Name
			if names[title] {
				title += " (" + x.ID + ")"
			}
			d, err := scanResource(tx.db.QueryRow(ctx, `INSERT INTO resources (kind, owner_workspace, name, labels) VALUES ('device', $1::uuid, $2, $3) RETURNING `+resourceCols, uid(ws), title, labelsJSON(l)))
			if err != nil {
				return err
			}
			names[title] = true
			if _, err := tx.db.Exec(ctx, `INSERT INTO feed_stations (resource_id, source, station) VALUES ($1::uuid, $2, $3)`, uid(d.ID), source, x.ID); err != nil {
				return mapErr(err)
			}
			at := map[string]json.RawMessage{}
			at["latitude"], _ = json.Marshal(x.Lat)
			at["longitude"], _ = json.Marshal(x.Lon)
			if err := tx.SetAttributes(ctx, d.ID, "server", at); err != nil {
				return err
			}
			made = append(made, d)
		}
		return nil
	})
	return made, had, err
}

const feedCols = `f.source, f.station, f.checked_at, f.problem, f.fails, f.seen, r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at
	FROM feed_stations f JOIN resources r ON r.id = f.resource_id`

func scanFeed(r pgx.CollectableRow) (FeedStation, error) {
	var x FeedStation
	var labels []byte
	d := &x.Device
	err := r.Scan(&x.Source, &x.Station, &x.CheckedAt, &x.Problem, &x.Fails, &x.Seen, &d.ID, &d.Kind, &d.OwnerWorkspace, &d.Name, &labels, &d.DeviceTypeID, &d.CreatedAt)
	if err == nil {
		err = json.Unmarshal(labels, &d.Labels)
	}
	return x, err
}

// DueFeeds returns the devices of a source whose stations are due, those that
// waited longest first. A station that several workspaces have comes with all
// its devices, so that it is asked for once.
func (s *Store) DueFeeds(ctx context.Context, source string, now time.Time, stations int) ([]FeedStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+feedCols+` WHERE f.source = $1 AND f.station IN (
			SELECT station FROM feed_stations WHERE source = $1 GROUP BY station HAVING min(due) <= $2 ORDER BY min(due), station LIMIT $3)
		ORDER BY f.station, r.id`, source, now, stations)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanFeed)
}

// FeedSources returns the sources that stations are due from.
func (s *Store) FeedSources(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT source FROM feed_stations WHERE due <= $1`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetFeed keeps how a look at a station went, and when the next one is due.
func (s *Store) SetFeed(ctx context.Context, x FeedStation, due time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `UPDATE feed_stations SET checked_at = $2, problem = $3, fails = $4, seen = $5, due = $6 WHERE resource_id = $1::uuid`,
			uid(x.Device.ID), x.CheckedAt, x.Problem, x.Fails, x.Seen, due)
		return err
	})
}

// Feed returns the station that a device is read from.
func (s *Store) Feed(ctx context.Context, device string) (FeedStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+feedCols+` WHERE f.resource_id = $1::uuid`, uid(device))
	if err != nil {
		return FeedStation{}, err
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanFeed)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return x, err
}
