package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/flood"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	floodBatch = 100
	// A place where the water is high or rises is looked at more often.
	floodSoon, floodCheck = 20 * time.Second, time.Minute
	// floodBack is from how long ago on the events of a new place are worked
	// out.
	floodBack = 90 * 24 * time.Hour
	// floodRain is from how old a reading of a gauge on it counts for nothing.
	floodRain = 2 * time.Hour
)

// runFloods looks at the water of the places that are due.
func (e *Engine) runFloods(ctx context.Context, part, parts int) error {
	now := e.Now().UTC().Truncate(time.Microsecond)
	began := time.Now()
	list, err := e.db.DueFloods(ctx, now, part, parts, floodBatch)
	if err != nil {
		return err
	}
	for _, x := range list {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runFlood(ctx, x, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrConflict) {
			slog.Warn("high water failed", "asset", x.ID, "err", err)
		}
	}
	return nil
}

func (e *Engine) runFlood(ctx context.Context, x store.Flood, now time.Time) error {
	seen, old := x.Due, x.State
	setup, err := flood.ParseSetup(x.Setup)
	if err != nil {
		x.Note, x.Due = err.Error(), now.Add(time.Hour)
		return e.db.SetFlood(ctx, x, nil, time.Time{}, seen)
	}
	// Whoever sees a place may see the devices of its workspace and of those
	// below it, not others.
	ids := []string{setup.Device}
	if setup.Rain != nil {
		ids = append(ids, setup.Rain.Device)
	}
	names, err := e.db.NamesWithin(ctx, x.Workspace, ids)
	if err != nil {
		return err
	}
	x.Note, x.Due = "", now.Add(floodCheck)
	if _, ok := names[setup.Device]; !ok {
		x.Note, x.State, x.Due = "Its water level sensor no longer exists or belongs to another workspace.", nil, now.Add(10*time.Minute)
		return e.db.SetFlood(ctx, x, nil, time.Time{}, seen)
	}

	points, _, err := e.db.RawPoints(ctx, setup.Device, setup.Stream, now.Add(-flood.Look), now.Add(time.Second))
	if err != nil {
		return err
	}
	x.State = flood.Judge(readings(points, setup.Height), setup, old)
	if x.Rain, err = e.floodRain(ctx, setup, names, now); err != nil {
		return err
	}

	events, again, err := e.floodEvents(ctx, &x, setup, now)
	if err != nil {
		return err
	}
	if s := x.State; s != nil && (s.Level > flood.Normal || s.Rise > 0.1) {
		x.Due = now.Add(floodSoon)
	}
	if err := e.db.SetFlood(ctx, x, events, again, seen); err != nil {
		return err
	}
	if x.State == nil || old != nil && !x.State.Time.After(old.Time) {
		return nil // nothing new
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: x.State.Time, Values: floodStreams(x)}})
}

// readings makes numbers of samples, as value says.
func readings(points []store.RawPoint, value func(float64) float64) []flood.Reading {
	var out []flood.Reading
	for _, p := range points {
		if p.Num != nil && !math.IsNaN(*p.Num) && !math.IsInf(*p.Num, 0) {
			out = append(out, flood.Reading{Time: p.TS, Value: value(*p.Num)})
		}
	}
	return out
}

func floodStreams(x store.Flood) map[string]any {
	s := x.State
	out := map[string]any{"flood.level": float64(s.Level), "flood.level_name": flood.LevelNames[s.Level], "flood.height": s.Height,
		"flood.below_road": s.Below, "flood.depth": max(0, -s.Below), "flood.rise": s.Rise}
	if x.Rain != nil {
		out["flood.rain_1h"], out["flood.rain_24h"] = x.Rain.H1, x.Rain.H24
	}
	return out
}

func (e *Engine) floodRain(ctx context.Context, s flood.Setup, names map[string]string, now time.Time) (*store.FloodRain, error) {
	if s.Rain == nil || names[s.Rain.Device] == "" {
		return nil, nil
	}
	points, before, err := e.db.RawPoints(ctx, s.Rain.Device, s.Rain.Stream, now.Add(-24*time.Hour), now.Add(time.Second))
	if err != nil {
		return nil, err
	}
	if before != nil {
		points = append([]store.RawPoint{*before}, points...)
	}
	list := readings(points, func(v float64) float64 { return v })
	if len(list) == 0 || now.Sub(list[len(list)-1].Time) > floodRain {
		return nil, nil
	}
	fell := func(hours int) float64 {
		return flood.Fell(list, s.Rain.Counts, now.Add(-time.Duration(hours)*time.Hour), now)
	}
	return &store.FloodRain{Time: list[len(list)-1].Time, H1: fell(1), H6: fell(6), H24: fell(24)}, nil
}

// floodEvents goes on with the events of a place, or works out those of the
// last months if it is new or its settings changed. again is from when on those before
// are replaced.
func (e *Engine) floodEvents(ctx context.Context, x *store.Flood, s flood.Setup, now time.Time) (out []flood.Event, again time.Time, err error) {
	if x.State != nil && x.State.Level >= flood.AtRisk && x.Warned == nil {
		x.Warned = &now
	}
	fresh := x.Filled.IsZero()
	from, to := x.Filled, now.Truncate(flood.Bin)
	if fresh {
		from = to.Add(-floodBack)
	}
	if !from.Before(to) {
		return nil, again, nil
	}
	bins, err := e.db.Extremes(ctx, s.Device, s.Stream, s.Reads == flood.Distance, flood.Bin, from, to)
	if err != nil {
		return nil, again, err
	}
	for i := range bins {
		bins[i].Value = s.Height(bins[i].Value)
	}
	x.Filled = to
	if fresh {
		if len(bins) == 0 {
			return nil, again, nil
		}
		// Those before the first reading that is still kept stay as they are.
		again = bins[0].Time
		was, err := e.db.FloodEvents(ctx, x.ID, again)
		if err != nil {
			return nil, again, err
		}
		out = flood.Events(bins, s, nil)
		for i := range out {
			for _, w := range was {
				if w.Warned != nil && !w.Last.Before(out[i].Began) && !w.Began.After(out[i].Last) {
					out[i].Warned = w.Warned
				}
			}
		}
	} else {
		open, err := e.db.OpenFloodEvent(ctx, x.ID)
		if err != nil {
			return nil, again, err
		}
		if out = flood.Events(bins, s, open); open != nil && len(bins) == 0 {
			out = nil // nothing new
		}
	}
	on := len(out) > 0 && !out[len(out)-1].Ended
	if on && x.Warned != nil && out[len(out)-1].Warned == nil {
		out[len(out)-1].Warned = x.Warned
	}
	if len(bins) > 0 && !on && (x.State == nil || x.State.Level < flood.AtRisk) {
		x.Warned = nil
	}
	return out, again, nil
}
