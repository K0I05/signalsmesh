package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/parking"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	parkingBatch = 50
	parkingCheck = 30 * time.Second
	// parkingBack is from how long ago on the hours of a new place are worked
	// out, parkingChunk how many at once.
	parkingBack  = 8 * 7 * 24 * time.Hour
	parkingChunk = 7 * 24 * time.Hour
	// parkingLate is for how long readings that come late still count now.
	parkingLate = 10 * time.Minute
	// parkingAgain is after how long the same is written again.
	parkingAgain = 10 * time.Minute
	// mostSensors is how many a place can have.
	mostSensors = 5000
)

// runParkings looks at the places to park that are due.
func (e *Engine) runParkings(ctx context.Context, part, parts int) error {
	now := e.Now().UTC().Truncate(time.Microsecond)
	began := time.Now()
	list, err := e.db.DueParkings(ctx, now, part, parts, parkingBatch)
	if err != nil {
		return err
	}
	for _, x := range list {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runParking(ctx, x, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrConflict) {
			slog.Warn("parking failed", "asset", x.ID, "err", err)
		}
	}
	return nil
}

func (e *Engine) runParking(ctx context.Context, x store.Parking, now time.Time) error {
	seen, old := x.Due, x.State
	x.Note, x.Due = "", now.Add(parkingCheck)
	stop := func(note string, wait time.Duration) error {
		x.Note, x.State, x.Spaces, x.Due = note, nil, nil, now.Add(wait)
		return e.db.SetParking(ctx, x, nil, seen)
	}
	s, err := parking.ParseSetup(x.Setup)
	if err != nil {
		return stop(err.Error(), time.Hour)
	}
	// Whoever sees a place may see the devices of its workspace and of those
	// below it, not others.
	ids, kinds := []string{}, map[string]string{}
	switch s.Counts {
	case parking.Spaces:
		list, err := e.ParkingSensors(ctx, x.Workspace, s)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return stop("No device has the labels of its sensors.", 5*time.Minute)
		}
		for _, d := range list[:min(len(list), mostSensors)] {
			ids = append(ids, d.ID)
			if k := d.Labels[parking.KindLabel]; k != "" {
				kinds[d.ID] = k
			}
		}
	case parking.Gates:
		for _, g := range s.Gates {
			ids = append(ids, g.Device)
		}
	default:
		ids = append(ids, s.Device)
	}
	if s.Counts != parking.Spaces {
		names, err := e.db.NamesWithin(ctx, x.Workspace, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, ok := names[id]; !ok {
				return stop("One of its devices no longer exists or belongs to another workspace.", 10*time.Minute)
			}
		}
	}

	// The hours that are over.
	hour := now.Truncate(time.Hour)
	from := x.Filled
	if from.IsZero() {
		if from = hour.Add(-parkingBack); s.Counts == parking.Gates {
			if from = s.Counted.At.UTC(); from.After(now) {
				return stop("The cars were counted at a time that is still to come.", 5*time.Minute)
			}
			if from.Before(now.AddDate(-1, 0, 0)) {
				return stop("The cars were counted more than a year ago. Count them again.", time.Hour)
			}
			x.Cars = float64(s.Counted.Taken)
		}
		x.Filled = from
	}
	var hours []parking.Hour
	if from.Before(hour) {
		to := from.Add(parkingChunk).Truncate(time.Hour)
		if to.After(hour) {
			to = hour
		}
		list, cars, err := e.parked(ctx, s, ids, x.Cars, from, to)
		if err != nil {
			return err
		}
		hours = parking.Hours(list, s, from, to)
		if x.Filled, x.Cars = to, cars; to.Before(hour) {
			x.Due = now // go on with the past
		}
	}

	// Now.
	switch {
	case s.Counts == parking.Spaces:
		if err := e.followSpaces(ctx, &x, s, ids, now); err != nil {
			return err
		}
		x.State = judgeSpaces(x.Spaces, ids, kinds, s, now, old)
	case s.Counts == parking.Gates && x.Filled.Before(hour):
		x.State = nil // the cars of now are only known in the end
	default:
		start := now.Add(-parkingLate)
		if s.Counts == parking.Gates {
			start = x.Filled
		}
		list, _, err := e.parked(ctx, s, ids, x.Cars, start, now.Add(time.Microsecond))
		if err != nil {
			return err
		}
		var taken, known float64
		for _, c := range list {
			if !c.Time.After(now) {
				taken += c.Taken
				known += c.Known
			}
		}
		x.State = parking.Judge(taken, known, s, now, old)
	}

	write := x.State != nil && (old == nil || now.Sub(old.Wrote) >= parkingAgain || changed(*old, *x.State))
	if write {
		x.State.Wrote = now
	}
	if err := e.db.SetParking(ctx, x, hours, seen); err != nil || !write {
		return err
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: parkingStreams(*x.State, s)}})
}

func changed(a, b parking.State) bool {
	if a.Taken != b.Taken || a.Known != b.Known || a.Level != b.Level || a.Over != b.Over || a.Silent != b.Silent || len(a.Kinds) != len(b.Kinds) {
		return true
	}
	for k, v := range b.Kinds {
		if a.Kinds[k] != v {
			return true
		}
	}
	return false
}

// ParkingSensors returns the sensors in the spaces of a place, in the
// workspace of the place and those inside it.
func (e *Engine) ParkingSensors(ctx context.Context, workspace string, s parking.Setup) ([]model.Resource, error) {
	below, err := e.db.Descendants(ctx, workspace)
	if err != nil {
		return nil, err
	}
	return e.db.Labelled(ctx, below, model.KindDevice, s.Sensors)
}

// parked returns what changed in [from, to), with what was known before. cars
// are those that were there at from, which only gates need.
func (e *Engine) parked(ctx context.Context, s parking.Setup, ids []string, cars float64, from, to time.Time) ([]parking.Change, float64, error) {
	if s.Counts != parking.Gates {
		points, before, err := e.db.RawSeries(ctx, ids, s.Stream, from, to)
		if err != nil {
			return nil, 0, err
		}
		all := make([][]parking.Reading, len(ids))
		for i, id := range ids {
			if before[id] != nil {
				points[id] = append([]store.RawPoint{*before[id]}, points[id]...)
			}
			all[i] = parkingReadings(points[id], s.Counts == parking.Spaces)
		}
		if s.Counts == parking.Spaces {
			return parking.OfSpaces(all), 0, nil
		}
		return parking.OfCount(all[0], s), 0, nil
	}
	all := make([][]parking.Reading, len(s.Gates))
	for i, g := range s.Gates {
		points, before, err := e.db.RawPoints(ctx, g.Device, g.Stream, from, to)
		if err != nil {
			return nil, 0, err
		}
		if before != nil {
			points = append([]store.RawPoint{*before}, points...)
		}
		all[i] = parkingReadings(points, false)
	}
	list, left := parking.OfGates(all, s.Gates, s, from, cars)
	return list, left, nil
}

func parkingReadings(points []store.RawPoint, yes bool) []parking.Reading {
	var out []parking.Reading
	for _, p := range points {
		if yes {
			if taken, ok := parking.Busy(p.Num, p.Txt); ok {
				v := 0.0
				if taken {
					v = 1
				}
				out = append(out, parking.Reading{Time: p.TS, Value: v})
			}
		} else if p.Num != nil && !math.IsNaN(*p.Num) && !math.IsInf(*p.Num, 0) {
			out = append(out, parking.Reading{Time: p.TS, Value: *p.Num})
		}
	}
	return out
}

// followSpaces goes on with each space by the readings since the last time.
func (e *Engine) followSpaces(ctx context.Context, x *store.Parking, s parking.Setup, ids []string, now time.Time) error {
	was := x.Spaces
	x.Spaces = make(map[string]*parking.Space, len(ids))
	var fresh, known []string
	for _, id := range ids {
		if was[id] != nil && x.State != nil {
			x.Spaces[id] = was[id]
			known = append(known, id)
		} else {
			fresh = append(fresh, id)
		}
	}
	for _, part := range []struct {
		ids  []string
		from time.Time
	}{{fresh, now.Add(-3 * 24 * time.Hour)}, {known, now.Add(-parkingCheck)}} {
		if len(part.ids) == 0 {
			continue
		}
		if x.State != nil && x.State.Time.Before(part.from) {
			part.from = x.State.Time
		}
		points, before, err := e.db.RawSeries(ctx, part.ids, s.Stream, part.from.Add(-parkingLate), now.Add(time.Microsecond))
		if err != nil {
			return err
		}
		for _, id := range part.ids {
			p := x.Spaces[id]
			if p == nil {
				p = &parking.Space{}
				if before[id] != nil {
					points[id] = append([]store.RawPoint{*before[id]}, points[id]...)
				}
			}
			if p.Follow(parkingReadings(points[id], true)); !p.Seen.IsZero() {
				x.Spaces[id] = p
			}
		}
	}
	return nil
}

func judgeSpaces(spaces map[string]*parking.Space, ids []string, kinds map[string]string, s parking.Setup, now time.Time, old *parking.State) *parking.State {
	var taken, known float64
	over, by := 0, map[string]parking.Kind{}
	for _, id := range ids {
		p := spaces[id]
		if p == nil || now.Sub(p.Seen) > parking.Quiet {
			continue
		}
		known++
		if p.Taken {
			taken++
		}
		if _, late := s.Overdue(*p, now); late {
			over++
		}
		if k := kinds[id]; k != "" {
			v := by[k]
			if v.Known++; !p.Taken {
				v.Free++
			}
			by[k] = v
		}
	}
	x := parking.Judge(taken, known, s, now, old)
	if x != nil {
		x.Silent, x.Over = len(ids)-int(known), over
		if len(by) > 0 {
			x.Kinds = by
		}
	}
	return x
}

var notInStream = regexp.MustCompile(`[^a-z0-9]+`)

func parkingStreams(x parking.State, s parking.Setup) map[string]any {
	out := map[string]any{"parking.free": float64(x.Free), "parking.taken": float64(x.Taken), "parking.used": x.Used,
		"parking.level": float64(x.Level), "parking.level_name": parking.LevelNames[x.Level]}
	if s.Counts == parking.Spaces {
		out["parking.silent"], out["parking.over"] = float64(x.Silent), float64(x.Over)
	}
	for k, v := range x.Kinds {
		if k = strings.Trim(notInStream.ReplaceAllString(strings.ToLower(k), "_"), "_"); k != "" {
			out["parking.free_"+k] = float64(v.Free)
		}
	}
	return out
}
