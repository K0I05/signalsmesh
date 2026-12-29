package store

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// CalibrationResults are how a calibration can end: the instrument was good
// as it was, it had to be adjusted, or it is not fit for use.
var CalibrationResults = []string{"passed", "adjusted", "failed"}

// How the calibration of an instrument stands.
const (
	CalFailed  = "failed"  // the last one says that it is not fit for use
	CalOverdue = "overdue" // the day has passed
	CalSoon    = "soon"    // within CalibrationSoon
	CalOK      = "ok"
	CalNone    = "none" // no next one is planned
)

// CalibrationSoon is how long before the day an instrument counts as due soon.
const CalibrationSoon = 30 * 24 * time.Hour

// Calibration is one of the instrument behind a stream. Days are written like
// 2026-05-01.
type Calibration struct {
	ID          string    `json:"id"`
	DeviceID    string    `json:"deviceId"`
	DeviceName  string    `json:"deviceName"`
	WorkspaceID string    `json:"workspaceId"`
	Stream      string    `json:"stream"`
	DoneOn      string    `json:"doneOn"`
	DueOn       string    `json:"dueOn,omitempty"`
	Result      string    `json:"result"`
	FoundError  *float64  `json:"foundError,omitempty"`
	LeftError   *float64  `json:"leftError,omitempty"`
	DoneBy      string    `json:"doneBy,omitempty"`
	Certificate string    `json:"certificate,omitempty"`
	Note        string    `json:"note,omitempty"`
	RecordedBy  string    `json:"recordedBy"`
	RecordedAt  time.Time `json:"recordedAt"`
	State       string    `json:"state,omitempty"` // of the newest one of a stream
}

// Validate checks what a person wrote, on a day.
func (c *Calibration) Validate(today time.Time) error {
	bad := func(msg string) error { return &InvalidError{Msg: msg} }
	done, err := time.Parse(time.DateOnly, c.DoneOn)
	if err != nil {
		return bad("doneOn is a day like 2026-05-01")
	}
	if done.After(today.UTC().AddDate(0, 0, 1)) { // a day more, for places ahead of UTC
		return bad("doneOn is in the future")
	}
	if c.DueOn != "" {
		if due, err := time.Parse(time.DateOnly, c.DueOn); err != nil {
			return bad("dueOn is a day like 2027-05-01")
		} else if !due.After(done) {
			return bad("the next calibration must be after this one")
		}
	}
	if !slices.Contains(CalibrationResults, c.Result) {
		return bad("result is passed, adjusted or failed")
	}
	for _, f := range []*float64{c.FoundError, c.LeftError} {
		if f != nil && (math.IsNaN(*f) || math.IsInf(*f, 0)) {
			return bad("the errors must be numbers")
		}
	}
	if len([]rune(c.DoneBy)) > 200 || len([]rune(c.Certificate)) > 200 || len([]rune(c.Note)) > 500 {
		return bad("who did it and the certificate are at most 200 characters, and the note at most 500")
	}
	return nil
}

// stand says how the instrument stands on a day.
func (c *Calibration) stand(now time.Time) string {
	if c.Result == CalFailed {
		return CalFailed
	}
	if c.DueOn == "" {
		return CalNone
	}
	today := now.UTC().Format(time.DateOnly)
	switch {
	case c.DueOn < today:
		return CalOverdue
	case c.DueOn <= now.UTC().Add(CalibrationSoon).Format(time.DateOnly):
		return CalSoon
	}
	return CalOK
}

// AddCalibration writes one down, and says so in the operator log.
func (s *Store) AddCalibration(ctx context.Context, c *Calibration) error {
	return s.InTx(ctx, func(tx *Store) error {
		err := tx.db.QueryRow(ctx, `INSERT INTO calibrations (resource_id, stream, done_on, due_on, result, found_error, left_error, done_by, certificate, note, recorded_by, recorded_at)
			VALUES ($1::uuid, $2, $3::text::date, NULLIF($4::text, '')::date, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id::text`,
			c.DeviceID, c.Stream, c.DoneOn, c.DueOn, c.Result, c.FoundError, c.LeftError, c.DoneBy, c.Certificate, c.Note, c.RecordedBy, c.RecordedAt).Scan(&c.ID)
		if err != nil {
			return mapErr(err)
		}
		return tx.logFor(ctx, c.DeviceID, c.RecordedAt, LogCalibration, "calibration of "+c.Stream+" on "+c.DoneOn+": "+c.Result, c.RecordedBy)
	})
}

// DeleteCalibration takes one back that was written down by mistake.
func (s *Store) DeleteCalibration(ctx context.Context, deviceID, id, by string, at time.Time) error {
	return s.InTx(ctx, func(tx *Store) error {
		var stream, day string
		err := tx.db.QueryRow(ctx, `DELETE FROM calibrations WHERE id = $1::uuid AND resource_id = $2::uuid RETURNING stream, done_on::text`, id, deviceID).Scan(&stream, &day)
		if err != nil {
			return mapErr(err)
		}
		return tx.logFor(ctx, deviceID, at, LogCalibration, "the record of the calibration of "+stream+" on "+day+" was removed", by)
	})
}

const calibrationCols = `c.id::text, c.resource_id::text, r.name, r.owner_workspace::text, c.stream, c.done_on::text, COALESCE(c.due_on::text, ''), c.result,
	c.found_error, c.left_error, c.done_by, c.certificate, c.note, c.recorded_by, c.recorded_at`

func scanCalibration(r pgx.CollectableRow) (Calibration, error) {
	var c Calibration
	err := r.Scan(&c.ID, &c.DeviceID, &c.DeviceName, &c.WorkspaceID, &c.Stream, &c.DoneOn, &c.DueOn, &c.Result,
		&c.FoundError, &c.LeftError, &c.DoneBy, &c.Certificate, &c.Note, &c.RecordedBy, &c.RecordedAt)
	return c, err
}

// DeviceCalibrations returns all of a device, by stream, the newest first.
// The first of each stream says how it stands.
func (s *Store) DeviceCalibrations(ctx context.Context, deviceID string, now time.Time) ([]Calibration, error) {
	rows, err := s.db.Query(ctx, `SELECT `+calibrationCols+` FROM calibrations c JOIN resources r ON r.id = c.resource_id
		WHERE c.resource_id = $1::uuid ORDER BY c.stream, c.done_on DESC, c.recorded_at DESC`, deviceID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanCalibration)
	for i := range out {
		if i == 0 || out[i].Stream != out[i-1].Stream {
			out[i].State = out[i].stand(now)
		}
	}
	return out, err
}

// Calibrations returns the newest one of each instrument in the workspaces,
// what failed first and then by the day of the next one.
func (s *Store) Calibrations(ctx context.Context, workspaces []string, now time.Time) ([]Calibration, error) {
	rows, err := s.db.Query(ctx, `SELECT * FROM (SELECT DISTINCT ON (c.resource_id, c.stream) `+calibrationCols+` FROM calibrations c JOIN resources r ON r.id = c.resource_id
		WHERE r.owner_workspace = ANY($1::uuid[]) ORDER BY c.resource_id, c.stream, c.done_on DESC, c.recorded_at DESC) x`, uids(workspaces))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanCalibration)
	for i := range out {
		out[i].State = out[i].stand(now)
	}
	slices.SortFunc(out, func(a, b Calibration) int { return cmpCalibration(&a, &b) })
	return out, err
}

func cmpCalibration(a, b *Calibration) int {
	key := func(c *Calibration) string {
		switch {
		case c.State == CalFailed:
			return ""
		case c.DueOn == "":
			return "~"
		}
		return c.DueOn
	}
	return cmp.Or(cmp.Compare(key(a), key(b)), cmp.Compare(a.DeviceName, b.DeviceName), cmp.Compare(a.Stream, b.Stream))
}

// CalibrationsDue counts the instruments of each workspace whose calibration
// failed or is overdue.
func (s *Store) CalibrationsDue(ctx context.Context, workspaces []string, now time.Time) (map[string]int, error) {
	rows, err := s.db.Query(ctx, `SELECT ws, count(*) FROM (SELECT DISTINCT ON (c.resource_id, c.stream) r.owner_workspace::text AS ws, c.result, c.due_on
			FROM calibrations c JOIN resources r ON r.id = c.resource_id WHERE r.owner_workspace = ANY($1::uuid[])
			ORDER BY c.resource_id, c.stream, c.done_on DESC, c.recorded_at DESC) x
		WHERE result = 'failed' OR due_on < $2::text::date GROUP BY ws`, uids(workspaces), now.UTC().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	var ws string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&ws, &n}, func() error { out[ws] = n; return nil })
	return out, err
}
