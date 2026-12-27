package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// Firmware describes a firmware image; the bytes are fetched separately.
type Firmware struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Notes       string    `json:"notes"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"createdAt"`
}

const firmwareCols = `id::text, workspace_id::text, name, version, notes, size, sha256, created_at`

func scanFirmware(r pgx.Row) (Firmware, error) {
	var f Firmware
	err := r.Scan(&f.ID, &f.WorkspaceID, &f.Name, &f.Version, &f.Notes, &f.Size, &f.SHA256, &f.CreatedAt)
	return f, mapErr(err)
}

// CreateFirmware stores an image and its checksum.
func (s *Store) CreateFirmware(ctx context.Context, f Firmware, data []byte) (Firmware, error) {
	sum := sha256.Sum256(data)
	return scanFirmware(s.db.QueryRow(ctx, `
		INSERT INTO firmware (workspace_id, name, version, notes, size, sha256, data) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+firmwareCols, f.WorkspaceID, f.Name, f.Version, f.Notes, len(data), hex.EncodeToString(sum[:]), data))
}

// GetFirmware returns an image's description.
func (s *Store) GetFirmware(ctx context.Context, id string) (Firmware, error) {
	return scanFirmware(s.db.QueryRow(ctx, `SELECT `+firmwareCols+` FROM firmware WHERE id::text = $1`, id))
}

// FirmwareData returns an image's bytes.
func (s *Store) FirmwareData(ctx context.Context, id string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(ctx, `SELECT data FROM firmware WHERE id::text = $1`, id).Scan(&b)
	return b, mapErr(err)
}

// FirmwareList lists the images of workspaces, newest first.
func (s *Store) FirmwareList(ctx context.Context, workspaces []string) ([]Firmware, error) {
	rows, err := s.db.Query(ctx, `SELECT `+firmwareCols+` FROM firmware WHERE workspace_id::text = ANY($1)
		ORDER BY created_at DESC`, workspaces)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Firmware, error) { return scanFirmware(r) })
}

// DeleteFirmware removes an image that no rollout uses.
func (s *Store) DeleteFirmware(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM firmware WHERE id::text = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err) // 23503 (in use by a rollout) maps to ErrNotFound; callers check use first
}

// FirmwareInUse reports whether any rollout uses the image.
func (s *Store) FirmwareInUse(ctx context.Context, id string) (bool, error) {
	var used bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM rollouts WHERE firmware_id::text = $1)`, id).Scan(&used)
	return used, err
}

// DeviceMayFetch reports whether a device is a target of a rollout of this
// firmware, so firmware is only served to devices it was sent to.
func (s *Store) DeviceMayFetch(ctx context.Context, deviceID, firmwareID string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM rollout_targets t JOIN rollouts r ON r.id = t.rollout_id
		WHERE t.resource_id::text = $1 AND r.firmware_id::text = $2)`, deviceID, firmwareID).Scan(&ok)
	return ok, err
}

// Rollout sends a firmware to devices in waves.
type Rollout struct {
	ID            string            `json:"id"`
	WorkspaceID   string            `json:"workspaceId"`
	FirmwareID    string            `json:"firmwareId"`
	Name          string            `json:"name"`
	Labels        map[string]string `json:"labels"`
	WaveSize      int               `json:"waveSize"`
	WaveEverySec  int               `json:"waveEverySeconds"`
	MaxFailurePct int               `json:"maxFailurePct"`
	Status        string            `json:"status"`
	CurrentWave   int               `json:"currentWave"`
	AcceptedWave  int               `json:"-"`
	WaveStartedAt *time.Time        `json:"waveStartedAt"`
	PauseReason   string            `json:"pauseReason"`
	CreatedAt     time.Time         `json:"createdAt"`
	Counts        map[string]int    `json:"counts"` // target status -> count
	Waves         int               `json:"waves"`
}

const rolloutCols = `r.id::text, r.workspace_id::text, r.firmware_id::text, r.name, r.labels, r.wave_size,
	r.wave_every_s, r.max_failure_pct, r.status, r.current_wave, r.accepted_wave, r.wave_started_at, r.pause_reason, r.created_at,
	coalesce((SELECT jsonb_object_agg(status, n) FROM (SELECT status, count(*) n FROM rollout_targets WHERE rollout_id = r.id GROUP BY status) c), '{}'),
	coalesce((SELECT max(wave) + 1 FROM rollout_targets WHERE rollout_id = r.id), 0)`

func scanRollout(r pgx.Row) (Rollout, error) {
	var x Rollout
	var labels, counts []byte
	err := r.Scan(&x.ID, &x.WorkspaceID, &x.FirmwareID, &x.Name, &labels, &x.WaveSize, &x.WaveEverySec, &x.MaxFailurePct,
		&x.Status, &x.CurrentWave, &x.AcceptedWave, &x.WaveStartedAt, &x.PauseReason, &x.CreatedAt, &counts, &x.Waves)
	if err != nil {
		return x, mapErr(err)
	}
	_ = json.Unmarshal(labels, &x.Labels)
	_ = json.Unmarshal(counts, &x.Counts)
	return x, nil
}

// CreateRollout stores a rollout and its targets split into waves of waveSize.
func (s *Store) CreateRollout(ctx context.Context, x Rollout, every time.Duration, deviceIDs []string, createdBy string) (Rollout, error) {
	var id string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO rollouts (workspace_id, firmware_id, name, labels, wave_size, wave_every_s, max_failure_pct, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, '')::uuid) RETURNING id::text`,
			x.WorkspaceID, x.FirmwareID, x.Name, labelsJSON(x.Labels), x.WaveSize, int(every.Seconds()), x.MaxFailurePct, createdBy).Scan(&id); err != nil {
			return err
		}
		batch := &pgx.Batch{}
		for i, d := range deviceIDs {
			batch.Queue(`INSERT INTO rollout_targets (rollout_id, resource_id, wave) VALUES ($1, $2, $3)`, id, d, i/x.WaveSize)
		}
		return tx.SendBatch(ctx, batch).Close()
	})
	if err != nil {
		return Rollout{}, mapErr(err)
	}
	return s.GetRollout(ctx, id)
}

// GetRollout returns a rollout with its progress.
func (s *Store) GetRollout(ctx context.Context, id string) (Rollout, error) {
	return scanRollout(s.db.QueryRow(ctx, `SELECT `+rolloutCols+` FROM rollouts r WHERE r.id::text = $1`, id))
}

// Rollouts lists a workspace's rollouts, newest first.
func (s *Store) Rollouts(ctx context.Context, ws string) ([]Rollout, error) {
	rows, err := s.db.Query(ctx, `SELECT `+rolloutCols+` FROM rollouts r WHERE r.workspace_id = $1 ORDER BY r.created_at DESC`, ws)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rollout, error) { return scanRollout(r) })
}

// RunningRollouts lists rollouts the engine should move forward.
func (s *Store) RunningRollouts(ctx context.Context) ([]Rollout, error) {
	rows, err := s.db.Query(ctx, `SELECT `+rolloutCols+` FROM rollouts r WHERE r.status = 'running' ORDER BY r.created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rollout, error) { return scanRollout(r) })
}

// SetRolloutStatus pauses, resumes, cancels or finishes a rollout.
func (s *Store) SetRolloutStatus(ctx context.Context, id, status, reason string) error {
	tag, err := s.db.Exec(ctx, `UPDATE rollouts SET status = $2, pause_reason = $3, updated_at = now() WHERE id::text = $1`, id, status, reason)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err == nil && status == "cancelled" {
		_, err = s.db.Exec(ctx, `UPDATE device_commands SET status = 'cancelled', done_at = now()
			WHERE rollout_id::text = $1 AND status IN ('queued', 'sent')`, id)
	}
	return err
}

// RolloutTarget is one device in a rollout.
type RolloutTarget struct {
	DeviceID  string `json:"deviceId"`
	Name      string `json:"name"`
	Wave      int    `json:"wave"`
	Status    string `json:"status"`
	CommandID string `json:"commandId,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RolloutTargets lists a rollout's devices, optionally one wave (-1 for all).
func (s *Store) RolloutTargets(ctx context.Context, id string, wave int) ([]RolloutTarget, error) {
	rows, err := s.db.Query(ctx, `
		SELECT t.resource_id::text, res.name, t.wave, t.status, coalesce(t.command_id::text, ''), t.error
		FROM rollout_targets t JOIN resources res ON res.id = t.resource_id
		WHERE t.rollout_id::text = $1 AND ($2 < 0 OR t.wave = $2) ORDER BY t.wave, res.name`, id, wave)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RolloutTarget, error) {
		var t RolloutTarget
		return t, r.Scan(&t.DeviceID, &t.Name, &t.Wave, &t.Status, &t.CommandID, &t.Error)
	})
}

// StartWave records that a wave began and links each target to its command.
func (s *Store) StartWave(ctx context.Context, id string, wave int, commands map[string]string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE rollouts SET current_wave = $2, wave_started_at = now(), updated_at = now() WHERE id::text = $1`, id, wave); err != nil {
			return err
		}
		for dev, cmd := range commands {
			if _, err := tx.Exec(ctx, `UPDATE rollout_targets SET command_id = $3::uuid, updated_at = now(),
				-- It may have been cancelled already, by a tag.
				status = CASE WHEN EXISTS (SELECT 1 FROM device_commands WHERE id = $3::uuid AND status = 'cancelled') THEN 'failed' ELSE 'sent' END
				WHERE rollout_id::text = $1 AND resource_id::text = $2`, id, dev, cmd); err != nil {
				return err
			}
		}
		return nil
	})
}

// SkipTarget marks a device that a rollout could not go to.
func (s *Store) SkipTarget(ctx context.Context, id, deviceID, why string) error {
	_, err := s.db.Exec(ctx, `UPDATE rollout_targets SET status = 'failed', error = $3, updated_at = now()
		WHERE rollout_id = $1::uuid AND resource_id = $2::uuid`, uid(id), uid(deviceID), why)
	return err
}

// ResumeRollout accepts the current wave's failures, so the rollout goes on
// to the next wave instead of pausing again.
func (s *Store) ResumeRollout(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `UPDATE rollouts SET accepted_wave = current_wave WHERE id::text = $1`, id)
	return err
}
