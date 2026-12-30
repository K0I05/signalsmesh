package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/waste"
)

const (
	wasteBatch = 20
	wasteCheck = 5 * time.Minute
	// wasteBack is from how long ago on the readings of a new bin are looked
	// at, wasteFresh how many new bins at once.
	wasteBack  = 90 * 24 * time.Hour
	wasteFresh = 50
	// wasteLate is for how long readings that come late still count.
	wasteLate = 6 * time.Hour
	// wasteAgain is after how long the same is written again.
	wasteAgain = 30 * time.Minute
)

// runWaste looks at the areas with bins that are due.
func (e *Engine) runWaste(ctx context.Context, part, parts int) error {
	now := e.Now().UTC().Truncate(time.Microsecond)
	began := time.Now()
	list, err := e.db.DueWaste(ctx, now, part, parts, wasteBatch)
	if err != nil {
		return err
	}
	for _, x := range list {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runWasteArea(ctx, x, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrConflict) {
			slog.Warn("waste failed", "asset", x.ID, "err", err)
		}
	}
	return nil
}

func (e *Engine) runWasteArea(ctx context.Context, x store.WasteArea, now time.Time) error {
	seen, old := x.Due, x.State
	x.Note, x.Due = "", now.Add(wasteCheck)
	stop := func(note string, wait time.Duration) error {
		x.Note, x.State, x.Bins, x.Due = note, nil, nil, now.Add(wait)
		return e.db.SetWaste(ctx, x, nil, nil, now, seen)
	}
	s, err := waste.ParseSetup(x.Setup)
	if err != nil {
		return stop(err.Error(), time.Hour)
	}
	list, err := e.db.WasteBins(ctx, x.Workspace, s)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return stop("No device has the labels of its bins.", 5*time.Minute)
	}
	was := x.Bins
	x.Bins = make(map[string]*waste.Bin, len(list))
	ids := make([]string, len(list))
	var fresh, known []string
	more := false
	for i, d := range list {
		ids[i] = d.ID
		if b := was[d.ID]; b != nil {
			x.Bins[d.ID] = b
			known = append(known, d.ID)
		} else if len(fresh) < wasteFresh {
			x.Bins[d.ID] = &waste.Bin{}
			fresh = append(fresh, d.ID)
		} else {
			more, x.Due = true, now // go on with the others
		}
	}
	// Known ones go on from the last look, which can be long ago if the server
	// was away.
	from := now.Add(-wasteBack)
	last := from
	if old != nil {
		last = old.Time.Add(-wasteLate)
	}
	var emptied []store.WasteEmptied
	for _, part := range []struct {
		ids  []string
		from time.Time
	}{{fresh, from}, {known, last}} {
		if len(part.ids) == 0 {
			continue
		}
		points, _, err := e.db.RawSeries(ctx, part.ids, s.Stream, part.from, now.Add(time.Microsecond))
		if err != nil {
			return err
		}
		for _, id := range part.ids {
			for _, v := range x.Bins[id].Follow(wasteReadings(points[id], s)) {
				emptied = append(emptied, store.WasteEmptied{Device: id, Emptied: v})
			}
		}
	}
	x.State = waste.Judge(x.Bins, ids, s, now)
	if x.State == nil && !more {
		x.Due = now.Add(time.Hour) // all are silent
	}
	write := !more && x.State != nil && (old == nil || now.Sub(old.Wrote) >= wasteAgain || *wasteCounts(old) != *wasteCounts(x.State))
	if x.State != nil && old != nil {
		x.State.Wrote = old.Wrote
	}
	if write {
		x.State.Wrote = now
	}
	if err := e.db.SetWaste(ctx, x, emptied, fresh, from, seen); err != nil || !write {
		return err
	}
	v := x.State
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: map[string]any{
		"waste.due": float64(v.Due), "waste.soon": float64(v.Soon), "waste.full": float64(v.Full), "waste.silent": float64(v.Silent),
		"waste.bins": float64(v.Bins), "waste.average": v.Average}}})
}

func wasteCounts(x *waste.State) *waste.State {
	return &waste.State{Bins: x.Bins, Due: x.Due, Soon: x.Soon, Full: x.Full, Silent: x.Silent}
}

func wasteReadings(points []store.RawPoint, s waste.Setup) []waste.Reading {
	var out []waste.Reading
	for _, p := range points {
		if p.Num != nil && !math.IsNaN(*p.Num) && !math.IsInf(*p.Num, 0) {
			out = append(out, waste.Reading{Time: p.TS, Fill: s.Fill(*p.Num)})
		}
	}
	return out
}
