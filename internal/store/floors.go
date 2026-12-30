package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/images"
)

// Floor is a floor of a building, without its picture.
type Floor struct {
	ID string `json:"id"`
	building.Floor
	Width   int        `json:"width"` // of its picture; 0 without one
	Height  int        `json:"height"`
	DrawnAt *time.Time `json:"drawnAt,omitempty"`
}

// Floors returns the floors of a building, in the order that people gave them.
func (s *Store) Floors(ctx context.Context, buildingID string) ([]Floor, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, name, rooms, width, height, drawn_at FROM building_floors WHERE resource_id::text = $1 ORDER BY position, name, id`, buildingID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Floor, error) {
		var f Floor
		return f, r.Scan(&f.ID, &f.Name, &f.Rooms, &f.Width, &f.Height, &f.DrawnAt)
	})
}

// AddFloor adds a floor after the others. ErrConflict means that the
// building has as many as it can.
func (s *Store) AddFloor(ctx context.Context, buildingID string, f building.Floor) (string, error) {
	var id string
	err := s.InTx(ctx, func(tx *Store) error {
		if err := tx.lockTargets(ctx, []string{buildingID}, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		var n, last int
		if err := tx.db.QueryRow(ctx, `SELECT count(*), coalesce(max(position), 0) FROM building_floors WHERE resource_id = $1::uuid`, buildingID).Scan(&n, &last); err != nil {
			return err
		}
		if n >= building.MaxFloors {
			return ErrConflict
		}
		return mapErr(tx.db.QueryRow(ctx, `INSERT INTO building_floors (resource_id, position, name, rooms) VALUES ($1::uuid, $2, $3, $4) RETURNING id::text`,
			buildingID, last+1, f.Name, f.Rooms).Scan(&id))
	})
	return id, err
}

// SetFloor changes the name and the rooms of a floor.
func (s *Store) SetFloor(ctx context.Context, buildingID, id string, f building.Floor) error {
	return s.oneFloor(ctx, `UPDATE building_floors SET name = $3, rooms = $4 WHERE resource_id::text = $1 AND id::text = $2`, buildingID, id, f.Name, f.Rooms)
}

// SetFloorPicture replaces the drawing of a floor; nil removes it.
func (s *Store) SetFloorPicture(ctx context.Context, buildingID, id string, p *images.Picture, now time.Time) error {
	if p == nil {
		return s.oneFloor(ctx, `UPDATE building_floors SET picture = NULL, picture_type = '', width = 0, height = 0, drawn_at = NULL
			WHERE resource_id::text = $1 AND id::text = $2`, buildingID, id)
	}
	return s.oneFloor(ctx, `UPDATE building_floors SET picture = $3, picture_type = $4, width = $5, height = $6, drawn_at = $7
		WHERE resource_id::text = $1 AND id::text = $2`, buildingID, id, p.Data, p.ContentType, p.Width, p.Height, now)
}

// DeleteFloor removes a floor with its picture.
func (s *Store) DeleteFloor(ctx context.Context, buildingID, id string) error {
	return s.oneFloor(ctx, `DELETE FROM building_floors WHERE resource_id::text = $1 AND id::text = $2`, buildingID, id)
}

// WithFloors says which of some buildings have floors.
func (s *Store) WithFloors(ctx context.Context, buildingIDs []string) (map[string]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT resource_id::text FROM building_floors WHERE resource_id = ANY($1::uuid[])`, uids(buildingIDs))
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

func (s *Store) oneFloor(ctx context.Context, sql string, args ...any) error {
	tag, err := s.db.Exec(ctx, sql, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// FloorPicture returns the drawing of a floor and its type.
func (s *Store) FloorPicture(ctx context.Context, buildingID, id string) ([]byte, string, error) {
	var data []byte
	var kind string
	err := s.db.QueryRow(ctx, `SELECT picture, picture_type FROM building_floors WHERE resource_id::text = $1 AND id::text = $2 AND picture IS NOT NULL`, buildingID, id).Scan(&data, &kind)
	return data, kind, mapErr(err)
}
