package engine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/K0I05/signalsmesh/internal/signalperf"
	"github.com/K0I05/signalsmesh/internal/store"
)

// signalBatch is how many hours of signal logs one round works out.
const signalBatch = 200

// RunSignals works out the hours of signal logs that are over, and writes
// the measures to the signals' streams at the start of the hour, as flows
// do. An hour that gets more events later is worked out again.
func (e *Engine) RunSignals(ctx context.Context) error { return e.runSignals(ctx, 0, 1) }

func (e *Engine) runSignals(ctx context.Context, part, parts int) error {
	hours, err := e.db.DueSignalHours(ctx, e.Now().UTC(), part, parts, signalBatch)
	if err != nil {
		return err
	}
	for _, h := range hours {
		if err := e.runSignalHour(ctx, h); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil {
			slog.Warn("signal performance failed", "device", h.DeviceID, "hour", h.Hour, "err", err)
		}
	}
	return nil
}

func (e *Engine) runSignalHour(ctx context.Context, h store.SignalHour) error {
	setup, err := e.db.SignalSetup(ctx, h.DeviceID)
	var invalid *store.InvalidError
	if err != nil && !errors.As(err, &invalid) { // a broken setup is as good as none; the page tells
		return err
	}
	end := h.Hour.Add(time.Hour)
	events, err := e.db.SignalEvents(ctx, h.DeviceID, h.Hour.Add(-signalperf.Lead), end.Add(signalperf.Lead))
	if err != nil {
		return err
	}
	r := signalperf.Analyze(events, h.Hour, end, setup, 0)
	values := map[string]any{}
	for _, p := range r.Phases {
		for k, v := range p.Streams() {
			values[k] = v
		}
	}
	if len(values) > 0 {
		if err := e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: h.DeviceID, TS: h.Hour, Values: values}}); err != nil {
			return err
		}
	}
	return e.db.SetSignalHour(ctx, h, r)
}
