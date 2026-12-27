package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// OTACommand is the command a device gets when a rollout reaches it. Its
// params say where to download the image and how to check it.
const OTACommand = "ota_update"

// OTACommandTTL is how long a device has to install and answer.
const OTACommandTTL = 24 * time.Hour

// RunRollouts moves running rollouts forward: it starts the next wave once
// the current one has finished and its interval has passed, pauses a
// rollout whose wave failed too often, and finishes it after the last wave.
func (e *Engine) RunRollouts(ctx context.Context) error {
	if _, err := e.db.ExpireCommands(ctx); err != nil {
		return err
	}
	rs, err := e.db.RunningRollouts(ctx)
	if err != nil {
		return err
	}
	now := e.Now()
	for _, r := range rs {
		if err := e.stepRollout(ctx, r, now); err != nil {
			slog.Warn("rollout step failed", "rollout", r.ID, "err", err)
		}
	}
	return nil
}

func (e *Engine) stepRollout(ctx context.Context, r store.Rollout, now time.Time) error {
	if r.Waves == 0 {
		return e.db.SetRolloutStatus(ctx, r.ID, "done", "no devices matched")
	}
	if r.WaveStartedAt == nil {
		return e.startWave(ctx, r, 0)
	}
	targets, err := e.db.RolloutTargets(ctx, r.ID, r.CurrentWave)
	if err != nil {
		return err
	}
	failed, open := 0, 0
	for _, t := range targets {
		switch t.Status {
		case "failed":
			failed++
		case "sent", "pending":
			open++
		}
	}
	if r.AcceptedWave != r.CurrentWave && len(targets) > 0 && failed*100 > r.MaxFailurePct*len(targets) {
		return e.db.SetRolloutStatus(ctx, r.ID, "paused",
			fmt.Sprintf("wave %d: %d of %d devices failed (limit %d%%)", r.CurrentWave+1, failed, len(targets), r.MaxFailurePct))
	}
	if open > 0 {
		return nil
	}
	if r.CurrentWave+1 >= r.Waves {
		return e.db.SetRolloutStatus(ctx, r.ID, "done", "")
	}
	if now.Sub(*r.WaveStartedAt) < time.Duration(r.WaveEverySec)*time.Second {
		return nil
	}
	return e.startWave(ctx, r, r.CurrentWave+1)
}

func (e *Engine) startWave(ctx context.Context, r store.Rollout, wave int) error {
	fw, err := e.db.GetFirmware(ctx, r.FirmwareID)
	if err != nil {
		return err
	}
	targets, err := e.db.RolloutTargets(ctx, r.ID, wave)
	if err != nil {
		return err
	}
	params, _ := json.Marshal(map[string]any{
		"firmwareId": fw.ID, "name": fw.Name, "version": fw.Version, "size": fw.Size, "sha256": fw.SHA256,
		"url": "/api/v1/device/firmware/" + fw.ID,
	})
	// The commands and that they were sent are saved together, so that a
	// server that stops here does not send the wave twice.
	return e.db.InTx(ctx, func(tx *store.Store) error {
		cmds := map[string]string{}
		for _, t := range targets {
			if t.Status != "pending" {
				continue
			}
			rid := r.ID
			c, err := tx.CreateCommand(ctx, store.Command{ResourceID: t.DeviceID, Name: OTACommand, Params: params, RolloutID: &rid}, OTACommandTTL)
			if store.IsBlocked(err) {
				if err := tx.SkipTarget(ctx, r.ID, t.DeviceID, err.Error()); err != nil {
					return err
				}
				continue
			} else if err != nil {
				return err
			}
			cmds[t.DeviceID] = c.ID
		}
		return tx.StartWave(ctx, r.ID, wave, cmds)
	})
}
