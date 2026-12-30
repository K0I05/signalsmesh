package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/twin"
)

// Relation says how one device or asset hangs together with another.
type Relation struct {
	ID        string
	From, To  string
	Kind      string // see twin.Kinds
	Medium    string // what flows, for feeds
	StartsAt  time.Time
	EndsAt    *time.Time // it does not hold from then on
	Note      string
	CreatedBy string // a user
	CreatedAt time.Time
}

const (
	relationCols = `r.id::text, r.from_id::text, r.to_id::text, r.kind, r.medium, r.starts_at, r.ends_at, r.note, coalesce(r.created_by::text, ''), r.created_at`
	relationNow  = `r.starts_at <= $2 AND (r.ends_at IS NULL OR r.ends_at > $2)`
)

// MaxRelations is how many relations a list gives.
const MaxRelations = 10000

func scanRelation(r pgx.CollectableRow) (Relation, error) {
	var x Relation
	return x, r.Scan(&x.ID, &x.From, &x.To, &x.Kind, &x.Medium, &x.StartsAt, &x.EndsAt, &x.Note, &x.CreatedBy, &x.CreatedAt)
}

func (s *Store) relations(ctx context.Context, where string, args ...any) ([]Relation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+relationCols+` FROM relations r WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRelation)
}

// EdgesOf returns the relations that hold at a time and touch any of some
// things. It makes the store a twin.Source.
func (s *Store) EdgesOf(ctx context.Context, ids []string, at time.Time) ([]twin.Edge, error) {
	list, err := s.relations(ctx, `(r.from_id = ANY($1::uuid[]) OR r.to_id = ANY($1::uuid[])) AND `+relationNow+` ORDER BY r.created_at, r.id`, uids(ids), at)
	out := make([]twin.Edge, len(list))
	for i, r := range list {
		out[i] = twin.Edge{ID: r.ID, From: r.From, To: r.To, Kind: r.Kind, Medium: r.Medium}
	}
	return out, err
}

// RelationsIn returns the relations of which an end is in one of some
// workspaces. Unless ended is set, those that are over by now are left out.
func (s *Store) RelationsIn(ctx context.Context, workspaces []string, now time.Time, ended bool) ([]Relation, error) {
	return s.relations(ctx, `($3 OR r.ends_at IS NULL OR r.ends_at > $2) AND (
		r.from_id IN (SELECT id FROM resources WHERE owner_workspace = ANY($1::uuid[])) OR
		r.to_id IN (SELECT id FROM resources WHERE owner_workspace = ANY($1::uuid[])))
		ORDER BY r.created_at, r.id LIMIT $4`, uids(workspaces), now, ended, MaxRelations)
}

// RelationsOf returns the relations of one device or asset, as RelationsIn.
func (s *Store) RelationsOf(ctx context.Context, id string, now time.Time, ended bool) ([]Relation, error) {
	return s.relations(ctx, `(r.from_id = $1::uuid OR r.to_id = $1::uuid) AND ($3 OR r.ends_at IS NULL OR r.ends_at > $2)
		ORDER BY r.created_at, r.id LIMIT $4`, uid(id), now, ended, MaxRelations)
}

// GetRelation returns one relation.
func (s *Store) GetRelation(ctx context.Context, id string) (Relation, error) {
	list, err := s.relations(ctx, `r.id = $1::uuid`, uid(id))
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Relation{}, mapErr(err)
	}
	return list[0], nil
}

// clashes finds out whether a relation says what another one says of the same
// time, or puts something inside itself. Changes wait for each other, so that
// two cannot do so together.
func (s *Store) clashes(ctx context.Context, r Relation) error {
	if _, err := s.db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('signalsmesh.relations'))`); err != nil {
		return err
	}
	var same bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM relations r WHERE r.from_id = $1::uuid AND r.to_id = $2::uuid AND r.kind = $3 AND r.medium = $4
		AND r.id <> $5::uuid AND tstzrange(r.starts_at, r.ends_at) && tstzrange($6, $7))`,
		uid(r.From), uid(r.To), r.Kind, r.Medium, uid(r.ID), r.StartsAt, r.EndsAt).Scan(&same); err != nil {
		return mapErr(err)
	}
	if same {
		return ErrConflict
	}
	if r.Kind != twin.Contains {
		return nil
	}
	var loop bool
	if err := s.db.QueryRow(ctx, `WITH RECURSIVE up AS (
			SELECT $1::uuid AS id
			UNION SELECT r.from_id FROM relations r JOIN up ON r.to_id = up.id
			WHERE r.kind = 'contains' AND r.id <> $3::uuid AND tstzrange(r.starts_at, r.ends_at) && tstzrange($4, $5)
		) SELECT EXISTS (SELECT 1 FROM up WHERE id = $2::uuid)`, uid(r.From), uid(r.To), uid(r.ID), r.StartsAt, r.EndsAt).Scan(&loop); err != nil {
		return mapErr(err)
	}
	if loop {
		return &InvalidError{Msg: "that would put it inside itself"}
	}
	return nil
}

// AddRelation adds a relation. It fails with ErrConflict when there is one
// that says the same for the same time.
func (s *Store) AddRelation(ctx context.Context, r Relation) (Relation, error) {
	err := s.InTx(ctx, func(tx *Store) error {
		if err := tx.clashes(ctx, r); err != nil {
			return err
		}
		return mapErr(tx.db.QueryRow(ctx, `INSERT INTO relations (from_id, to_id, kind, medium, starts_at, ends_at, note, created_by)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, nullif($8, '')::uuid) RETURNING id::text, created_at`,
			uid(r.From), uid(r.To), r.Kind, r.Medium, r.StartsAt, r.EndsAt, r.Note, r.CreatedBy).Scan(&r.ID, &r.CreatedAt))
	})
	return r, err
}

// UpdateRelation changes when a relation holds, what flows, and its note.
func (s *Store) UpdateRelation(ctx context.Context, r Relation) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := tx.clashes(ctx, r); err != nil {
			return err
		}
		tag, err := tx.db.Exec(ctx, `UPDATE relations SET medium = $2, starts_at = $3, ends_at = $4, note = $5 WHERE id = $1::uuid`, uid(r.ID), r.Medium, r.StartsAt, r.EndsAt, r.Note)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return mapErr(err)
	})
}

// DeleteRelation removes a relation as if it had never been.
func (s *Store) DeleteRelation(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM relations WHERE id = $1::uuid`, uid(id))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RefuseRelation keeps a relation from being suggested again.
func (s *Store) RefuseRelation(ctx context.Context, from, to, kind, user string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO relation_refusals (from_id, to_id, kind, refused_by) VALUES ($1::uuid, $2::uuid, $3, nullif($4, '')::uuid)
		ON CONFLICT DO NOTHING`, uid(from), uid(to), kind, user)
	return mapErr(err)
}

// RefusedRelations returns the suggestions turned down between the things of
// some workspaces: from, to and kind.
func (s *Store) RefusedRelations(ctx context.Context, workspaces []string) (map[[3]string]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT f.from_id::text, f.to_id::text, f.kind FROM relation_refusals f
		JOIN resources d ON d.id = f.from_id WHERE d.owner_workspace = ANY($1::uuid[])`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	out := map[[3]string]bool{}
	var k [3]string
	_, err = pgx.ForEachRow(rows, []any{&k[0], &k[1], &k[2]}, func() error {
		out[k] = true
		return nil
	})
	return out, err
}

// FieldLinks are the devices that belong to a field.
type FieldLinks struct{ Station, Valve, Probe string }

// LinksOfFields returns the devices of each field in some workspaces.
func (s *Store) LinksOfFields(ctx context.Context, workspaces []string) (map[string]FieldLinks, error) {
	rows, err := s.db.Query(ctx, `SELECT d.id::text, coalesce(a.value->>'station', ''), coalesce(a.value#>>'{water,valve}', ''), coalesce(a.value#>>'{water,probe}', '') FROM device_attributes a JOIN resources d ON d.id = a.resource_id
		WHERE a.scope = 'server' AND a.key = '`+farm.SetupKey+`' AND d.owner_workspace = ANY($1::uuid[])`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	out := map[string]FieldLinks{}
	var id string
	var l FieldLinks
	_, err = pgx.ForEachRow(rows, []any{&id, &l.Station, &l.Valve, &l.Probe}, func() error {
		out[id] = l
		return nil
	})
	return out, err
}
