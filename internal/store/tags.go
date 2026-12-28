package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Kinds of tags on equipment.
const (
	TagStop    = "stop"    // nothing may be sent to it
	TagCaution = "caution" // read the note first
)

// BlockedError says why a command may not be sent to a device now: a tag on
// it, or an interlock of its device type.
type BlockedError struct{ Msg string }

func (e *BlockedError) Error() string { return e.Msg }

// IsBlocked reports whether err means that a device takes no such command now.
func IsBlocked(err error) bool {
	var b *BlockedError
	return errors.As(err, &b)
}

// Tag is a note that a person hung on a device.
type Tag struct {
	ID         string    `json:"id"`
	DeviceID   string    `json:"deviceId"`
	DeviceName string    `json:"deviceName"`
	Kind       string    `json:"kind"`
	Note       string    `json:"note"`
	SetByID    *string   `json:"-"`
	SetBy      string    `json:"setBy"`
	SetAt      time.Time `json:"setAt"`
}

const tagSelect = `SELECT t.id::text, t.resource_id::text, r.name, t.kind, t.note, t.set_by::text, t.set_by_name, t.set_at
	FROM device_tags t JOIN resources r ON r.id = t.resource_id `

func scanTag(r pgx.Row) (Tag, error) {
	var t Tag
	err := r.Scan(&t.ID, &t.DeviceID, &t.DeviceName, &t.Kind, &t.Note, &t.SetByID, &t.SetBy, &t.SetAt)
	return t, mapErr(err)
}

func (s *Store) tags(ctx context.Context, sql string, args ...any) ([]Tag, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Tag, error) { return scanTag(r) })
}

// TagsOn lists the tags on a device, those that stop it first.
func (s *Store) TagsOn(ctx context.Context, deviceID string) ([]Tag, error) {
	return s.tags(ctx, tagSelect+`WHERE t.resource_id = $1::uuid ORDER BY t.kind DESC, t.set_at`, uid(deviceID))
}

// TagsIn lists the tags on the devices of the workspaces.
func (s *Store) TagsIn(ctx context.Context, workspaces []string) ([]Tag, error) {
	return s.tags(ctx, tagSelect+`WHERE r.owner_workspace = ANY($1::uuid[]) ORDER BY t.kind DESC, r.name, t.set_at LIMIT 1000`, uids(workspaces))
}

// GetTag returns one tag.
func (s *Store) GetTag(ctx context.Context, id string) (Tag, error) {
	return scanTag(s.db.QueryRow(ctx, tagSelect+`WHERE t.id = $1::uuid`, uid(id)))
}

var tagWords = map[string]string{TagStop: "Do not operate", TagCaution: "Caution"}

// AddTag hangs a tag on a device. One that stops it also cancels what the
// device has not answered yet. It reports how many commands that were.
func (s *Store) AddTag(ctx context.Context, t Tag) (Tag, int64, error) {
	var stopped int64
	err := s.InTx(ctx, func(tx *Store) error {
		// See guard: what is being sent right now is there to be cancelled
		// once the lock is ours, and what comes later sees the tag.
		if err := tx.lockTargets(ctx, []string{t.DeviceID}, "FOR NO KEY UPDATE"); err != nil {
			return err
		}
		var id string
		if err := tx.db.QueryRow(ctx, `INSERT INTO device_tags (resource_id, kind, note, set_by, set_by_name, set_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6) RETURNING id::text`, uid(t.DeviceID), t.Kind, t.Note, t.SetByID, t.SetBy, t.SetAt).Scan(&id); err != nil {
			return mapErr(err)
		}
		if t.Kind == TagStop {
			// A firmware update counts too: a restart is no less of a surprise.
			if err := tx.db.QueryRow(ctx, `WITH gone AS (
					UPDATE device_commands SET status = 'cancelled', done_at = now(), error = 'the device was tagged: do not operate'
					WHERE resource_id = $1::uuid AND status IN ('queued', 'sent') RETURNING id
				), skipped AS (
					UPDATE rollout_targets SET status = 'failed', error = 'the device was tagged: do not operate', updated_at = now()
					WHERE resource_id = $1::uuid AND command_id IN (SELECT id FROM gone)
				) SELECT count(*) FROM gone`, uid(t.DeviceID)).Scan(&stopped); err != nil {
				return err
			}
		}
		text := tagWords[t.Kind] + " tag added: " + t.Note
		if stopped > 0 {
			text += fmt.Sprintf(" (%d unanswered commands cancelled)", stopped)
		}
		if err := tx.logFor(ctx, t.DeviceID, t.SetAt, LogTag, text, t.SetBy); err != nil {
			return err
		}
		var err error
		t, err = tx.GetTag(ctx, id)
		return err
	})
	if err == nil {
		s.touch(ChangeTag, t.DeviceID)
		s.touch(ChangeCommand, t.DeviceID)
	}
	return t, stopped, err
}

// RemoveTag takes a tag off. Nothing starts by itself because of that.
func (s *Store) RemoveTag(ctx context.Context, t Tag, note, by string, now time.Time) error {
	err := s.InTx(ctx, func(tx *Store) error {
		tag, err := tx.db.Exec(ctx, `DELETE FROM device_tags WHERE id = $1::uuid`, t.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		text := fmt.Sprintf("%s tag of %s removed: %s", tagWords[t.Kind], t.SetBy, t.Note)
		if note != "" {
			text += ". " + note
		}
		return tx.logFor(ctx, t.DeviceID, now, LogTag, text, by)
	})
	if err == nil {
		s.touch(ChangeTag, t.DeviceID)
	}
	return err
}

// guard fails with a BlockedError when a command may not be sent to a device,
// and returns the longest it may wait to be collected. In a transaction it
// keeps new tags off until that is over.
func (s *Store) guard(ctx context.Context, deviceID, name string, params json.RawMessage, ttl time.Duration) (time.Duration, error) {
	if err := s.lockTargets(ctx, []string{deviceID}, "FOR SHARE"); err != nil {
		return 0, err
	}
	var device string
	var stop *string
	var commands json.RawMessage
	err := s.db.QueryRow(ctx, `SELECT r.name, dt.spec->'commands',
			(SELECT t.set_by_name || ': ' || t.note FROM device_tags t WHERE t.resource_id = r.id AND t.kind = 'stop' ORDER BY t.set_at LIMIT 1)
		FROM resources r LEFT JOIN device_types dt ON dt.id = r.device_type_id WHERE r.id = $1::uuid`, uid(deviceID)).Scan(&device, &commands, &stop)
	if err != nil {
		return 0, mapErr(err)
	}
	if stop != nil {
		return 0, &BlockedError{Msg: fmt.Sprintf("%s is tagged do not operate (%s)", device, *stop)}
	}
	var specs []model.CommandSpec
	if len(commands) > 0 {
		if err := json.Unmarshal(commands, &specs); err != nil {
			return 0, err
		}
	}
	for _, c := range specs {
		if c.Name != name || len(c.Interlocks) == 0 {
			continue
		}
		have, now, err := s.readings(ctx, deviceID, c.Interlocks)
		if err != nil {
			return 0, err
		}
		var p any
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return 0, err
			}
		}
		for _, l := range c.Interlocks {
			if why := l.Refuses(p, have, now); why != "" {
				return 0, &BlockedError{Msg: fmt.Sprintf("%s does not take %s now: %s", device, name, why)}
			}
			// What was true now need not be later.
			ttl = min(ttl, l.Age())
		}
	}
	return ttl, nil
}

// readings reads what interlocks look at, and the time to judge its age by.
func (s *Store) readings(ctx context.Context, deviceID string, ls []model.Interlock) (map[string]model.Reading, time.Time, error) {
	var streams, attrs []string
	for _, l := range ls {
		for _, r := range l.Readings() {
			if key, ok := strings.CutPrefix(r, model.AttrPrefix); ok {
				attrs = append(attrs, key)
			} else {
				streams = append(streams, r)
			}
		}
	}
	out := map[string]model.Reading{}
	var now time.Time
	if err := s.db.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, now, err
	}
	latest, err := s.LatestOf(ctx, []string{deviceID}, streams)
	if err != nil {
		return nil, now, err
	}
	for name, p := range latest[deviceID] {
		if !p.Bad() {
			out[name] = model.Reading{Value: p.Value(), TS: p.TS}
		}
	}
	set, err := s.AttributesOf(ctx, []string{deviceID}, attrs)
	if err != nil {
		return nil, now, err
	}
	// As on tiles: client wins over shared, and shared over server.
	for _, scope := range []string{ScopeServer, ScopeShared, ScopeClient} {
		for _, key := range attrs {
			if a, ok := set[deviceID][scope+"/"+key]; ok {
				var v any
				if json.Unmarshal(a.Value, &v) == nil {
					out[model.AttrPrefix+key] = model.Reading{Value: v, TS: a.UpdatedAt}
				}
			}
		}
	}
	return out, now, nil
}

// Blocked says why a command may not be sent to a device now, or "". Only
// CreateCommand decides; this is for telling people and for leaving a device
// out beforehand.
func (s *Store) Blocked(ctx context.Context, deviceID, name string, params json.RawMessage) (string, error) {
	why := ""
	err := s.InTx(ctx, func(tx *Store) error {
		_, err := tx.guard(ctx, deviceID, name, params, time.Hour)
		return err
	})
	if IsBlocked(err) {
		why, err = err.Error(), nil
	}
	return why, err
}

// InterlockState is how one interlock of a device stands.
type InterlockState struct {
	Command string `json:"command"`
	Allow   string `json:"allow"`
	When    string `json:"when,omitempty"`
	OK      bool   `json:"ok"`
	Why     string `json:"why,omitempty"`
	// Depends is set when it can't be told without the command's params.
	Depends bool `json:"depends,omitempty"`
}

// Interlocks reports how the interlocks of a device's type stand now.
func (s *Store) Interlocks(ctx context.Context, d model.Resource) ([]InterlockState, error) {
	out := []InterlockState{}
	if d.DeviceTypeID == nil {
		return out, nil
	}
	t, err := s.GetDeviceType(ctx, *d.DeviceTypeID)
	if err != nil {
		return nil, err
	}
	for _, c := range t.Spec.Commands {
		if len(c.Interlocks) == 0 {
			continue
		}
		have, now, err := s.readings(ctx, d.ID, c.Interlocks)
		if err != nil {
			return nil, err
		}
		for _, l := range c.Interlocks {
			st := InterlockState{Command: c.Name, Allow: l.Allow, When: l.When, Depends: l.NeedsParams()}
			if !st.Depends {
				st.Why = l.Refuses(nil, have, now)
				st.OK = st.Why == ""
			}
			out = append(out, st)
		}
	}
	return out, nil
}

// stopped fails with a BlockedError when a device is tagged do not operate.
func stopped(ctx context.Context, tx dbtx, deviceID string) error {
	var name, by, note string
	err := tx.QueryRow(ctx, `SELECT r.name, t.set_by_name, t.note FROM device_tags t JOIN resources r ON r.id = t.resource_id
		WHERE t.resource_id = $1::uuid AND t.kind = 'stop' ORDER BY t.set_at LIMIT 1`, uid(deviceID)).Scan(&name, &by, &note)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return &BlockedError{Msg: fmt.Sprintf("%s is tagged do not operate (%s: %s)", name, by, note)}
}
