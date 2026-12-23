package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/images"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
)

// Image describes a picture from a camera; its bytes are fetched separately.
type Image struct {
	ID          string    `json:"id"`
	DeviceID    string    `json:"deviceId"`
	TS          time.Time `json:"ts"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	Kept        bool      `json:"kept"`
	Note        string    `json:"note"`
}

const imageCols = `i.id::text, i.resource_id::text, i.ts, i.content_type, i.size, i.width, i.height, i.kept, i.note`

func (i *Image) fields() []any {
	return []any{&i.ID, &i.DeviceID, &i.TS, &i.ContentType, &i.Size, &i.Width, &i.Height, &i.Kept, &i.Note}
}

func scanImage(r pgx.Row) (Image, error) {
	var i Image
	err := r.Scan(i.fields()...)
	return i, mapErr(err)
}

// AddImage stores a picture of device d taken at ts, and its size on the
// device's image stream. The same picture sent again is stored once.
func (s *Store) AddImage(ctx context.Context, d model.Resource, ts time.Time, p images.Picture) (Image, error) {
	ts = ts.UTC().Truncate(time.Microsecond) // as Postgres keeps it
	sum := sha256.Sum256(p.Data)
	hash := hex.EncodeToString(sum[:])
	find := func(s *Store) (Image, error) {
		return scanImage(s.db.QueryRow(ctx, `SELECT `+imageCols+` FROM images i
			WHERE i.resource_id = $1::uuid AND i.ts = $2 AND i.sha256 = $3`, d.ID, ts, hash))
	}
	if have, err := find(s); err != ErrNotFound {
		return have, err
	}
	top, err := s.TopWorkspace(ctx, d.OwnerWorkspace)
	if err != nil {
		return Image{}, err
	}
	q, err := s.GetQuota(ctx, top)
	if err != nil {
		return Image{}, err
	}
	if q.MaxImageMB != nil {
		used, err := s.ImageBytesInTree(ctx, top)
		if err != nil {
			return Image{}, err
		}
		if used+int64(len(p.Data)) > *q.MaxImageMB*1_000_000 {
			return Image{}, &QuotaError{Msg: fmt.Sprintf("picture storage is full (%d MB)", *q.MaxImageMB)}
		}
	}
	var out Image
	err = s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `INSERT INTO cameras (resource_id) VALUES ($1::uuid) ON CONFLICT DO NOTHING`, d.ID); err != nil {
			return mapErr(err)
		}
		var err error
		out, err = scanImage(tx.db.QueryRow(ctx, `
			INSERT INTO images AS i (resource_id, ts, content_type, size, width, height, sha256)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING RETURNING `+imageCols,
			d.ID, ts, p.ContentType, len(p.Data), p.Width, p.Height, hash))
		if err == ErrNotFound { // the same picture came in twice at once
			out, err = find(tx)
			return err
		} else if err != nil {
			return err
		}
		if _, err := tx.db.Exec(ctx, `INSERT INTO image_data (image_id, data, thumb) VALUES ($1::uuid, $2, $3)`, out.ID, p.Data, p.Thumb); err != nil {
			return err
		}
		// Pictures are accepted from every device, also when its type is
		// strict about the streams it declares.
		untyped := d
		untyped.DeviceTypeID = nil
		kb := math.Round(float64(len(p.Data))/100) / 10
		return tx.IngestMany(ctx, untyped, []ingest.Sample{{TS: ts, Values: map[string]any{images.Stream: kb}}})
	})
	if err != nil {
		return Image{}, err
	}
	s.touch(ChangeData, d.ID) // again, now that others can see it
	return out, nil
}

// ImageBytesInTree is what the pictures under a top-level workspace take up.
func (s *Store) ImageBytesInTree(ctx context.Context, topID string) (int64, error) {
	var n int64
	err := s.db.QueryRow(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM workspaces WHERE id = $1::uuid
			UNION ALL
			SELECT w.id FROM workspaces w JOIN tree ON w.parent_id = tree.id
		) SELECT coalesce(sum(i.size), 0)::bigint FROM cameras c
			JOIN resources r ON r.id = c.resource_id AND r.owner_workspace IN (SELECT id FROM tree)
			JOIN images i ON i.resource_id = c.resource_id`, topID).Scan(&n)
	return n, mapErr(err)
}

// ImageFilter picks pictures of one device, newest first unless OldestFirst.
type ImageFilter struct {
	DeviceID string
	From, To time.Time // To is not included; zero means no limit
	// AfterTS and AfterID, from the last picture of a page, start the next one.
	AfterTS     time.Time
	AfterID     string
	KeptOnly    bool
	OldestFirst bool
	Limit       int
}

// Images lists pictures.
func (s *Store) Images(ctx context.Context, f ImageFilter) ([]Image, error) {
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	past, dir := "<", "DESC"
	if f.OldestFirst {
		past, dir = ">", "ASC"
	}
	rows, err := s.db.Query(ctx, `SELECT `+imageCols+` FROM images i
		WHERE i.resource_id = $1::uuid AND i.ts >= coalesce($2, '-infinity'::timestamptz) AND i.ts < coalesce($3, 'infinity'::timestamptz)
			AND ($4::timestamptz IS NULL OR (i.ts, i.id) `+past+` ($4, nullif($5, '')::uuid)) AND (i.kept OR NOT $6)
		ORDER BY i.ts `+dir+`, i.id `+dir+` LIMIT $7`, f.DeviceID, at(f.From), at(f.To), at(f.AfterTS), f.AfterID, f.KeptOnly, f.Limit)
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Image, error) { return scanImage(r) })
	return out, mapErr(err)
}

// GetImage returns one picture of a device.
func (s *Store) GetImage(ctx context.Context, deviceID, id string) (Image, error) {
	return scanImage(s.db.QueryRow(ctx, `SELECT `+imageCols+` FROM images i
		WHERE i.id = $2::uuid AND i.resource_id = $1::uuid`, deviceID, id))
}

// ImageBytes returns a picture, or its preview.
func (s *Store) ImageBytes(ctx context.Context, id string, thumb bool) ([]byte, error) {
	col := "data"
	if thumb {
		col = "thumb"
	}
	var b []byte
	err := s.db.QueryRow(ctx, `SELECT `+col+` FROM image_data WHERE image_id = $1::uuid`, id).Scan(&b)
	return b, mapErr(err)
}

// UpdateImage changes whether a picture is kept, and its note.
func (s *Store) UpdateImage(ctx context.Context, deviceID, id string, kept *bool, note *string) (Image, error) {
	return scanImage(s.db.QueryRow(ctx, `UPDATE images i SET kept = coalesce($3, kept), note = coalesce($4, note)
		WHERE i.id = $2::uuid AND i.resource_id = $1::uuid RETURNING `+imageCols, deviceID, id, kept, note))
}

// DeleteImages removes pictures of a device and returns how many there were.
func (s *Store) DeleteImages(ctx context.Context, deviceID string, ids []string) (int64, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM images WHERE resource_id = $1::uuid AND id = ANY($2::uuid[])`, deviceID, ids)
	return tag.RowsAffected(), mapErr(err)
}

// Camera is a device that sends pictures, with its newest one.
type Camera struct {
	Device model.Resource
	Latest *Image
}

// Cameras lists the cameras in workspaces plus those with the given IDs.
func (s *Store) Cameras(ctx context.Context, workspaces, ids []string) ([]Camera, error) {
	if workspaces == nil {
		workspaces = []string{}
	}
	if ids == nil {
		ids = []string{}
	}
	rows, err := s.db.Query(ctx, `
		SELECT r.id::text, r.kind, r.owner_workspace::text, r.name, r.labels, r.device_type_id::text, r.created_at,
			l.id::text, l.ts, l.content_type, l.size, l.width, l.height, l.kept, l.note
		FROM cameras c JOIN resources r ON r.id = c.resource_id
		LEFT JOIN LATERAL (SELECT * FROM images i WHERE i.resource_id = c.resource_id ORDER BY i.ts DESC, i.id DESC LIMIT 1) l ON true
		WHERE r.owner_workspace = ANY($1::uuid[]) OR r.id = ANY($2::uuid[])
		ORDER BY r.name, r.id`, workspaces, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Camera, error) {
		var c Camera
		var id, kind, note *string
		var ts *time.Time
		var size *int64
		var width, height *int
		var kept *bool
		var err error
		c.Device, err = scanResource(rowPlus{r, []any{&id, &ts, &kind, &size, &width, &height, &kept, &note}})
		if err == nil && id != nil {
			c.Latest = &Image{ID: *id, DeviceID: c.Device.ID, TS: *ts, ContentType: *kind, Size: *size, Width: *width, Height: *height, Kept: *kept, Note: *note}
		}
		return c, err
	})
	return out, mapErr(err)
}

// rowPlus scans the columns after those the caller knows about into more.
type rowPlus struct {
	pgx.Row
	more []any
}

func (r rowPlus) Scan(dest ...any) error { return r.Row.Scan(append(dest, r.more...)...) }

// CameraUse is how a camera's pictures are kept and what they take up.
type CameraUse struct {
	KeepDays *int  `json:"keepDays"` // nil follows the server's default, 0 is for good
	Count    int64 `json:"count"`
	Bytes    int64 `json:"bytes"`
}

// CameraUse returns the settings and size of a device's picture store.
func (s *Store) CameraUse(ctx context.Context, deviceID string) (CameraUse, error) {
	var u CameraUse
	err := s.db.QueryRow(ctx, `SELECT (SELECT keep_days FROM cameras WHERE resource_id = $1::uuid), count(*), coalesce(sum(size), 0)::bigint
		FROM images WHERE resource_id = $1::uuid`, deviceID).Scan(&u.KeepDays, &u.Count, &u.Bytes)
	return u, mapErr(err)
}

// SetKeepDays sets how long a device's pictures are kept.
func (s *Store) SetKeepDays(ctx context.Context, deviceID string, days *int) error {
	_, err := s.db.Exec(ctx, `INSERT INTO cameras (resource_id, keep_days) VALUES ($1::uuid, $2)
		ON CONFLICT (resource_id) DO UPDATE SET keep_days = EXCLUDED.keep_days`, deviceID, days)
	return mapErr(err)
}

// PruneImages deletes pictures older than their camera keeps them, except
// those marked as kept. defaultDays is for cameras without their own setting.
func (s *Store) PruneImages(ctx context.Context, now time.Time, defaultDays int) (int64, error) {
	var total int64
	for {
		tag, err := s.db.Exec(ctx, `DELETE FROM images WHERE id IN (
			SELECT i.id FROM cameras c JOIN images i ON i.resource_id = c.resource_id
				AND i.ts < $1::timestamptz - make_interval(days => coalesce(c.keep_days, $2::int))
			WHERE coalesce(c.keep_days, $2::int) > 0 AND NOT i.kept LIMIT 1000)`, now, defaultDays)
		total += tag.RowsAffected()
		if err != nil || tag.RowsAffected() < 1000 {
			return total, err
		}
	}
}
