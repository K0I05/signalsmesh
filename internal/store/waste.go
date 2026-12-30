package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/waste"
)

// wasteYears is for how many years it is kept when bins were emptied.
const wasteYears = 3

// mostBins is how many bins an area can have.
const mostBins = 5000

// WasteArea is an area with bins, with what was worked out.
type WasteArea struct {
	ID        string
	Workspace string
	Setup     json.RawMessage
	Due       time.Time
	State     *waste.State
	Bins      map[string]*waste.Bin
	Note      string
}

// WasteEmptied is one time that a bin was emptied.
type WasteEmptied struct {
	Device string `json:"device"`
	waste.Emptied
}

const wasteCols = `d.id::text, d.owner_workspace::text, a.value, coalesce(w.due, 'epoch'), w.state, w.bins, coalesce(w.note, '')
	FROM device_attributes a JOIN resources d ON d.id = a.resource_id AND d.kind = 'asset'
	LEFT JOIN waste_areas w ON w.resource_id = d.id
	WHERE a.scope = 'server' AND a.key = '` + waste.SetupKey + `'`

func scanWaste(r pgx.CollectableRow) (WasteArea, error) {
	var x WasteArea
	return x, r.Scan(&x.ID, &x.Workspace, &x.Setup, &x.Due, &x.State, &x.Bins, &x.Note)
}

// DueWaste returns areas that are to be looked at. Of parts, it looks at
// those of one, so that servers can share them.
func (s *Store) DueWaste(ctx context.Context, now time.Time, part, parts, limit int) ([]WasteArea, error) {
	rows, err := s.db.Query(ctx, `SELECT `+wasteCols+` AND a.value @> '{"enabled": true}'
		AND get_byte(uuid_send(d.id), 15) % $3 = $2 AND (w.due IS NULL OR w.due <= $1)
		ORDER BY coalesce(w.due, 'epoch'), d.id LIMIT $4`, now, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWaste)
}

// WasteAreas returns those of some assets that are areas with bins.
func (s *Store) WasteAreas(ctx context.Context, ids []string) ([]WasteArea, error) {
	rows, err := s.db.Query(ctx, `SELECT `+wasteCols+` AND d.id = ANY($1::uuid[]) ORDER BY d.id`, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWaste)
}

// WasteArea returns one area, or ErrNotFound if the asset is none.
func (s *Store) WasteArea(ctx context.Context, id string) (WasteArea, error) {
	list, err := s.WasteAreas(ctx, []string{id})
	if err != nil {
		return WasteArea{}, mapErr(err)
	}
	if len(list) == 0 {
		return WasteArea{}, ErrNotFound
	}
	return list[0], nil
}

// WasteBins returns the sensors in the bins of an area, in the workspace of
// the area and those inside it.
func (s *Store) WasteBins(ctx context.Context, workspace string, x waste.Setup) ([]model.Resource, error) {
	below, err := s.Descendants(ctx, workspace)
	if err != nil {
		return nil, err
	}
	list, err := s.Labelled(ctx, below, model.KindDevice, x.Bins)
	return list[:min(len(list), mostBins)], err
}

// SetWaste keeps what was worked out and when bins were emptied. What was
// known of the bins that are fresh goes. seen is Due as it was read: if
// someone changed the settings meanwhile, it stays due.
func (s *Store) SetWaste(ctx context.Context, x WasteArea, emptied []WasteEmptied, fresh []string, since, seen time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `INSERT INTO waste_areas AS w (resource_id, due, state, bins, note) VALUES ($1::uuid, $2, $3, $4, $5)
			ON CONFLICT (resource_id) DO UPDATE SET due = EXCLUDED.due, state = EXCLUDED.state, bins = EXCLUDED.bins, note = EXCLUDED.note
			WHERE w.due = $6`, uid(x.ID), x.Due, x.State, x.Bins, x.Note, seen)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict // of other settings
		}
		if len(fresh) > 0 {
			if _, err := tx.db.Exec(ctx, `DELETE FROM waste_emptied WHERE resource_id = $1::uuid AND device_id = ANY($2::uuid[]) AND at >= $3`, uid(x.ID), uids(fresh), since); err != nil {
				return mapErr(err)
			}
		}
		for _, e := range emptied {
			if _, err := tx.db.Exec(ctx, `INSERT INTO waste_emptied (resource_id, device_id, at, before, after, days)
				VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, uid(x.ID), uid(e.Device), e.Time, e.Before, e.After, e.Days); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// Emptied returns when bins of an area were emptied since a time, the newest
// first.
func (s *Store) Emptied(ctx context.Context, id string, since time.Time) ([]WasteEmptied, error) {
	rows, err := s.db.Query(ctx, `SELECT device_id::text, at, round(before::numeric, 1)::float8, round(after::numeric, 1)::float8, round(days::numeric, 1)::float8
		FROM waste_emptied WHERE resource_id = $1::uuid AND at >= $2 ORDER BY at DESC, device_id`, uid(id), since)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WasteEmptied, error) {
		var e WasteEmptied
		return e, r.Scan(&e.Device, &e.Time, &e.Before, &e.After, &e.Days)
	})
}

// PruneWaste deletes what is too old.
func (s *Store) PruneWaste(ctx context.Context, now time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM waste_emptied WHERE at < $1`, now.AddDate(-wasteYears, 0, 0))
	return err
}
