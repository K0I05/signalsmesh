package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/wzdx"
)

const workZoneCols = resourceCols + `, spec, updated_at`

func scanWorkZone(r pgx.Row) (model.WorkZone, error) {
	var z model.WorkZone
	var labels, spec []byte
	if err := r.Scan(&z.ID, &z.Kind, &z.OwnerWorkspace, &z.Name, &labels, &z.DeviceTypeID, &z.CreatedAt, &spec, &z.UpdatedAt); err != nil {
		return z, mapErr(err)
	}
	return z, errors.Join(json.Unmarshal(labels, &z.Labels), json.Unmarshal(spec, &z.Spec))
}

// CreateWorkZone inserts a work zone.
func (s *Store) CreateWorkZone(ctx context.Context, z model.WorkZone) (model.WorkZone, error) {
	spec, _ := json.Marshal(z.Spec)
	return scanWorkZone(s.db.QueryRow(ctx, `INSERT INTO resources (kind, owner_workspace, name, labels, spec)
		VALUES ('work_zone', $1, $2, $3, $4) RETURNING `+workZoneCols, z.OwnerWorkspace, z.Name, labelsJSON(z.Labels), spec))
}

// ChangeWorkZone has fn change a work zone while nobody else does.
func (s *Store) ChangeWorkZone(ctx context.Context, id string, fn func(*model.WorkZone) error) (model.WorkZone, error) {
	var out model.WorkZone
	err := s.InTx(ctx, func(tx *Store) error {
		z, err := scanWorkZone(tx.db.QueryRow(ctx, `SELECT `+workZoneCols+` FROM resources WHERE id = $1::uuid AND kind = 'work_zone' FOR UPDATE`, uid(id)))
		if err != nil {
			return err
		}
		if err := fn(&z); err != nil {
			return err
		}
		spec, _ := json.Marshal(z.Spec)
		out, err = scanWorkZone(tx.db.QueryRow(ctx, `UPDATE resources SET name = $2, labels = $3, spec = $4, updated_at = now()
			WHERE id = $1::uuid RETURNING `+workZoneCols, id, z.Name, labelsJSON(z.Labels), spec))
		return err
	})
	return out, err
}

// GetWorkZone returns one work zone.
func (s *Store) GetWorkZone(ctx context.Context, id string) (model.WorkZone, error) {
	return scanWorkZone(s.db.QueryRow(ctx, `SELECT `+workZoneCols+` FROM resources WHERE id = $1::uuid AND kind = 'work_zone'`, uid(id)))
}

// WorkZones lists the work zones of the workspaces and those with the IDs, by name.
func (s *Store) WorkZones(ctx context.Context, workspaces, ids []string) ([]model.WorkZone, error) {
	rows, err := s.db.Query(ctx, `SELECT `+workZoneCols+` FROM resources
		WHERE kind = 'work_zone' AND (owner_workspace = ANY($1::uuid[]) OR id = ANY($2::uuid[])) ORDER BY name, id`, uids(workspaces), uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.WorkZone, error) { return scanWorkZone(r) })
}

// ---- the feed for others ----

// WorkZoneOutput is where others read the work zones of a workspace.
type WorkZoneOutput struct {
	WorkspaceID  string     `json:"-"`
	Token        string     `json:"token"`
	Publisher    string     `json:"publisher"`
	ContactName  string     `json:"contactName"`
	ContactEmail string     `json:"contactEmail"`
	PublicDomain bool       `json:"publicDomain"`
	ReadAt       *time.Time `json:"readAt,omitempty"`
}

const outputCols = `workspace_id::text, token, publisher, contact_name, contact_email, public_domain, read_at`

func (s *Store) workZoneOutput(ctx context.Context, sql string, args ...any) (WorkZoneOutput, error) {
	var o WorkZoneOutput
	err := s.db.QueryRow(ctx, sql, args...).Scan(&o.WorkspaceID, &o.Token, &o.Publisher, &o.ContactName, &o.ContactEmail, &o.PublicDomain, &o.ReadAt)
	return o, mapErr(err)
}

// GetWorkZoneOutput returns that of a workspace, if it publishes.
func (s *Store) GetWorkZoneOutput(ctx context.Context, ws string) (WorkZoneOutput, error) {
	return s.workZoneOutput(ctx, `SELECT `+outputCols+` FROM work_zone_outputs WHERE workspace_id = $1::uuid`, uid(ws))
}

// WorkZoneOutputByToken returns the one at an address, and notes that it was read.
func (s *Store) WorkZoneOutputByToken(ctx context.Context, token string, now time.Time) (WorkZoneOutput, error) {
	o, err := s.workZoneOutput(ctx, `SELECT `+outputCols+` FROM work_zone_outputs WHERE token = $1`, token)
	if err == nil && (o.ReadAt == nil || now.Sub(*o.ReadAt) > time.Minute) {
		_, err = s.db.Exec(ctx, `UPDATE work_zone_outputs SET read_at = $2 WHERE token = $1`, token, now)
	}
	return o, err
}

// PutWorkZoneOutput publishes, or changes what the feed says about itself.
// The address stays unless renew is set.
func (s *Store) PutWorkZoneOutput(ctx context.Context, o WorkZoneOutput, renew bool) (WorkZoneOutput, error) {
	token, _ := NewToken("smw_")
	return s.workZoneOutput(ctx, `INSERT INTO work_zone_outputs (workspace_id, token, publisher, contact_name, contact_email, public_domain) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id) DO UPDATE SET publisher = EXCLUDED.publisher, contact_name = EXCLUDED.contact_name, contact_email = EXCLUDED.contact_email,
			public_domain = EXCLUDED.public_domain, token = CASE WHEN $7 THEN EXCLUDED.token ELSE work_zone_outputs.token END,
			read_at = CASE WHEN $7 THEN NULL ELSE work_zone_outputs.read_at END RETURNING `+outputCols,
		o.WorkspaceID, token, o.Publisher, o.ContactName, o.ContactEmail, o.PublicDomain, renew)
}

// DeleteWorkZoneOutput stops publishing.
func (s *Store) DeleteWorkZoneOutput(ctx context.Context, ws string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM work_zone_outputs WHERE workspace_id = $1::uuid`, uid(ws))
	return err
}

// ---- feeds of others ----

// WorkZoneFeed is a feed of others that is read.
type WorkZoneFeed struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspaceId"`
	Name        string     `json:"name"`
	URL         string     `json:"url,omitempty"`  // only for admins: it may hold a key
	Area        []float64  `json:"area,omitempty"` // south, west, north, east
	Enabled     bool       `json:"enabled"`
	CheckedAt   *time.Time `json:"checkedAt,omitempty"`
	ReadAt      *time.Time `json:"readAt,omitempty"`
	Problem     string     `json:"problem,omitempty"`
	Publisher   string     `json:"publisher,omitempty"`
	Version     string     `json:"version,omitempty"`
	Skipped     int        `json:"skipped,omitempty"`
	Zones       int        `json:"zones"`
}

const workFeedCols = `f.id::text, f.workspace_id::text, f.name, f.url, f.area, f.enabled, f.checked_at, f.read_at, f.problem, f.publisher, f.version, f.skipped,
	(SELECT count(*) FROM outside_work_zones z WHERE z.feed_id = f.id)`

func scanWorkFeed(r pgx.Row) (WorkZoneFeed, error) {
	var f WorkZoneFeed
	err := r.Scan(&f.ID, &f.WorkspaceID, &f.Name, &f.URL, &f.Area, &f.Enabled, &f.CheckedAt, &f.ReadAt, &f.Problem, &f.Publisher, &f.Version, &f.Skipped, &f.Zones)
	return f, mapErr(err)
}

// WorkZoneFeeds lists the feeds of the workspaces by name.
func (s *Store) WorkZoneFeeds(ctx context.Context, workspaces []string) ([]WorkZoneFeed, error) {
	return s.workFeeds(ctx, `SELECT `+workFeedCols+` FROM work_zone_feeds f WHERE f.workspace_id = ANY($1::uuid[]) ORDER BY f.name, f.id`, uids(workspaces))
}

// DueWorkZoneFeeds lists the feeds that were last looked at before a time.
func (s *Store) DueWorkZoneFeeds(ctx context.Context, before time.Time) ([]WorkZoneFeed, error) {
	return s.workFeeds(ctx, `SELECT `+workFeedCols+` FROM work_zone_feeds f WHERE f.enabled AND (f.checked_at IS NULL OR f.checked_at <= $1)
		ORDER BY f.checked_at NULLS FIRST, f.id`, before)
}

func (s *Store) workFeeds(ctx context.Context, sql string, args ...any) ([]WorkZoneFeed, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WorkZoneFeed, error) { return scanWorkFeed(r) })
}

// GetWorkZoneFeed returns one feed.
func (s *Store) GetWorkZoneFeed(ctx context.Context, id string) (WorkZoneFeed, error) {
	return scanWorkFeed(s.db.QueryRow(ctx, `SELECT `+workFeedCols+` FROM work_zone_feeds f WHERE f.id = $1::uuid`, uid(id)))
}

// CreateWorkZoneFeed adds a feed.
func (s *Store) CreateWorkZoneFeed(ctx context.Context, f WorkZoneFeed) (WorkZoneFeed, error) {
	return scanWorkFeed(s.db.QueryRow(ctx, `INSERT INTO work_zone_feeds AS f (workspace_id, name, url, area, enabled) VALUES ($1, $2, $3, $4, $5) RETURNING `+workFeedCols,
		f.WorkspaceID, f.Name, f.URL, f.Area, f.Enabled))
}

// UpdateWorkZoneFeed changes a feed. With another address or area, or when it
// is switched off, what was read before goes.
func (s *Store) UpdateWorkZoneFeed(ctx context.Context, f WorkZoneFeed) (WorkZoneFeed, error) {
	var out WorkZoneFeed
	err := s.InTx(ctx, func(tx *Store) error {
		old, err := scanWorkFeed(tx.db.QueryRow(ctx, `SELECT `+workFeedCols+` FROM work_zone_feeds f WHERE f.id = $1::uuid FOR UPDATE`, uid(f.ID)))
		if err != nil {
			return err
		}
		other := old.URL != f.URL || !sameArea(old.Area, f.Area)
		if other || !f.Enabled {
			if _, err := tx.db.Exec(ctx, `DELETE FROM outside_work_zones WHERE feed_id = $1::uuid`, f.ID); err != nil {
				return err
			}
		}
		out, err = scanWorkFeed(tx.db.QueryRow(ctx, `UPDATE work_zone_feeds f SET name = $2, url = $3, area = $4, enabled = $5,
				checked_at = CASE WHEN $6 THEN NULL ELSE f.checked_at END, read_at = CASE WHEN $6 THEN NULL ELSE f.read_at END,
				problem = CASE WHEN $6 THEN '' ELSE f.problem END, skipped = CASE WHEN $6 THEN 0 ELSE f.skipped END
			WHERE f.id = $1::uuid RETURNING `+workFeedCols, f.ID, f.Name, f.URL, f.Area, f.Enabled, other || f.Enabled != old.Enabled))
		return err
	})
	return out, err
}

func sameArea(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DeleteWorkZoneFeed removes a feed and what was read from it.
func (s *Store) DeleteWorkZoneFeed(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM work_zone_feeds WHERE id = $1::uuid`, uid(id))
	return err
}

// FailWorkZoneFeed notes why a feed could not be read. What was read before stays.
func (s *Store) FailWorkZoneFeed(ctx context.Context, f WorkZoneFeed, problem string, now time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE work_zone_feeds SET checked_at = $3, problem = $4 WHERE id = $1::uuid AND url = $2`, f.ID, f.URL, now, problem)
	return err
}

// FillWorkZoneFeed keeps what a feed says, in place of what it said before.
// Nothing changes when someone gave it another address or area meanwhile.
func (s *Store) FillWorkZoneFeed(ctx context.Context, f WorkZoneFeed, got wzdx.Feed, now time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `UPDATE work_zone_feeds SET checked_at = $4, read_at = $4, problem = '', publisher = $5, version = $6, skipped = $7
			WHERE id = $1::uuid AND url = $2 AND area IS NOT DISTINCT FROM $3 AND enabled`, f.ID, f.URL, f.Area, now, got.Publisher, got.Version, got.Skipped)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM outside_work_zones WHERE feed_id = $1::uuid`, f.ID); err != nil {
			return err
		}
		var refs, names, specs []string
		var sides [4][]float64
		for _, z := range got.Zones {
			spec, _ := json.Marshal(z.Spec)
			refs, names, specs = append(refs, z.Ref), append(names, z.Name), append(specs, string(spec))
			for i, v := range z.Spec.Bounds() {
				sides[i] = append(sides[i], v)
			}
		}
		_, err = tx.db.Exec(ctx, `INSERT INTO outside_work_zones (feed_id, ref, name, spec, south, west, north, east)
			SELECT $1::uuid, x.* FROM unnest($2::text[], $3::text[], $4::jsonb[], $5::float8[], $6::float8[], $7::float8[], $8::float8[]) x`,
			f.ID, refs, names, specs, sides[0], sides[1], sides[2], sides[3])
		return err
	})
}

// OutsideWorkZone is a work zone that a feed tells of.
type OutsideWorkZone struct {
	FeedID   string             `json:"feedId"`
	FeedName string             `json:"feedName"`
	Ref      string             `json:"ref"`
	Name     string             `json:"name"`
	Spec     model.WorkZoneSpec `json:"spec"`
}

// OutsideWorkZones lists what the feeds of the workspaces tell of a part of
// the map (south, west, north, east). Feeds that were not read since a time
// are left out: what they said may be over.
func (s *Store) OutsideWorkZones(ctx context.Context, workspaces []string, box [4]float64, since time.Time, limit int) ([]OutsideWorkZone, error) {
	rows, err := s.db.Query(ctx, `SELECT f.id::text, f.name, z.ref, z.name, z.spec FROM outside_work_zones z JOIN work_zone_feeds f ON f.id = z.feed_id
		WHERE f.workspace_id = ANY($1::uuid[]) AND f.read_at >= $2 AND z.south <= $5 AND z.north >= $3 AND z.west <= $6 AND z.east >= $4
		ORDER BY f.name, f.id, z.ref LIMIT $7`, uids(workspaces), since, box[0], box[1], box[2], box[3], limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[OutsideWorkZone])
}
