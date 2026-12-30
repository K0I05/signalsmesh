package engine

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	buildingBatch = 50
	buildingCheck = 5 * time.Minute
	// buildingKeep is how often the streams of a building are written at least.
	buildingKeep = 15 * time.Minute
	// buildingLook is how far back a new building is worked out.
	buildingLook = 400 // days
	// buildingStep is how many days are worked out at once.
	buildingStep = 7
	// buildingLate is how late readings may come to count at once. Two days
	// back are looked at again every day.
	buildingLate = 3 * time.Hour
	// meterBack is how old the last count of a meter may be.
	meterBack = 40 * 24 * time.Hour
	// EpisodesBack is how far back it says when equipment ran while closed.
	EpisodesBack = 28 // days
)

// runBuildings works out what the equipment and meters of buildings did.
func (e *Engine) runBuildings(ctx context.Context, part, parts int) error {
	now := e.Now().UTC().Truncate(time.Microsecond) // as the database keeps it
	began := time.Now()
	if part == 0 {
		if err := e.endAsked(ctx, now); err != nil {
			return err
		}
	}
	list, err := e.db.DueBuildings(ctx, now, part, parts, buildingBatch)
	if err != nil {
		return err
	}
	for _, x := range list {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runBuilding(ctx, x, now, began.Add(roadRound)); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("building failed", "asset", x.ID, "err", err)
		}
	}
	return nil
}

// endAsked closes requests that nobody answered, and takes back changes that
// were meant to last until now, like a setpoint for one evening.
func (e *Engine) endAsked(ctx context.Context, now time.Time) error {
	ids, err := e.db.CloseAsked(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		// A tagged device takes no commands: it is tried again until it does.
		_, err := e.db.End(ctx, id, store.Override{Reason: "its time was up"}, now)
		if taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) && !store.IsBlocked(err) {
			slog.Warn("setpoint not set back", "approval", id, "err", err)
		}
	}
	return nil
}

// OwnParts leaves out of a setup what belongs to a device that is gone or in
// a workspace that the building's people may not see. It returns the names of
// the others, and how many are left out.
func (e *Engine) OwnParts(ctx context.Context, workspace string, s building.Setup) (building.Setup, map[string]string, int, error) {
	below, err := e.db.Descendants(ctx, workspace)
	if err != nil {
		return s, nil, 0, err
	}
	ids := s.Devices()
	devs, err := e.db.Resources(ctx, ids)
	if err != nil {
		return s, nil, 0, err
	}
	names := map[string]string{}
	for id, d := range devs {
		if slices.Contains(below, d.OwnerWorkspace) {
			names[id] = d.Name
		}
	}
	gone := func(p building.Point) bool { _, ok := names[p.Device]; return !ok }
	s.Equipment = slices.DeleteFunc(slices.Clone(s.Equipment), func(x building.Item) bool { return gone(x.Point) })
	s.Meters = slices.DeleteFunc(slices.Clone(s.Meters), func(x building.Meter) bool { return gone(x.Point) })
	if s.Room != nil && gone(*s.Room) {
		s.Room = nil // its heating is then taken to be needed
	}
	if s.Outside != nil && gone(*s.Outside) {
		s.Outside = nil
	}
	return s, names, len(ids) - len(names), nil
}

func (e *Engine) runBuilding(ctx context.Context, x store.Building, now, until time.Time) error {
	seen := x.Due
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		x.Note, x.Due = err.Error(), now.Add(time.Hour)
		return e.db.SetBuilding(ctx, x, nil, seen)
	}
	setup, names, gone, err := e.OwnParts(ctx, x.Workspace, setup)
	if err != nil {
		return err
	}
	x.Note = ""
	if gone > 0 {
		x.Note = strconv.Itoa(gone) + " of its devices no longer exist or belong to another workspace."
	}
	zone := setup.Zone()
	midnight := func(t time.Time, days int) time.Time {
		y, m, d := t.In(zone).Date()
		return time.Date(y, m, d+days, 0, 0, 0, 0, zone)
	}
	today := now.In(zone).Format(time.DateOnly)

	fresh := x.Filled.IsZero()
	from := x.Filled.Add(-buildingLate)
	switch {
	case fresh:
		var points []building.Point
		for _, p := range setup.Equipment {
			points = append(points, p.Point)
		}
		for _, p := range setup.Meters {
			points = append(points, p.Point)
		}
		if from, err = e.db.FirstSample(ctx, points, midnight(now, -buildingLook)); err != nil {
			return err
		}
		if from.IsZero() || from.After(now) {
			from = now
		} else if next := midnight(from, 1); from.Sub(midnight(from, 0)) > time.Hour && next.Before(now) {
			from = next // half a day says little, and an earlier run may have known all of it
		}
	case x.Checked != today && now.In(zone).Hour() > 0: // the last readings of yesterday are here
		if back := midnight(now, -2); back.Before(from) {
			from = back
		}
	}
	from = from.UTC().Truncate(time.Hour)
	for from.Before(now) {
		to := midnight(from, buildingStep)
		if to.After(now) {
			to = now
		}
		days, err := e.fillBuilding(ctx, x.ID, setup, from, to, fresh)
		if err != nil {
			return err
		}
		fresh, from, x.Filled, x.Due = false, to, to, now
		if to.Before(now) {
			if err := e.db.SetBuilding(ctx, x, days, seen); err != nil {
				return err
			}
			if seen = x.Due; time.Now().After(until) {
				return nil // it is still due
			}
			continue
		}
		newDay := x.Checked != today && now.In(zone).Hour() > 0
		if newDay {
			x.Checked = today
		}
		if err := e.sayBuilding(ctx, &x, setup, names, now, days, newDay); err != nil {
			return err
		}
		_, _, next, change := setup.Now(now)
		x.Due = now.Add(buildingCheck)
		for _, t := range []time.Time{next, change} {
			if !t.IsZero() {
				x.Due = earlier(x.Due, t.UTC())
			}
		}
		return e.db.SetBuilding(ctx, x, days, seen)
	}
	x.Due = now.Add(buildingCheck)
	return e.db.SetBuilding(ctx, x, nil, seen)
}

// fillBuilding works out the hours from one time until another, and the days
// that they belong to.
func (e *Engine) fillBuilding(ctx context.Context, id string, s building.Setup, from, to time.Time, fresh bool) ([]building.DayUse, error) {
	var parts []store.PartUse
	var room []building.Sample
	var err error
	if s.Room != nil && (s.HeatTo != nil || s.CoolTo != nil) {
		if room, err = e.db.Samples(ctx, *s.Room, from, to, building.Hold); err != nil {
			return nil, err
		}
	}
	for _, x := range s.Equipment {
		run, err := e.db.Samples(ctx, x.Point, from, to, building.Hold)
		if err != nil {
			return nil, err
		}
		var power []building.Sample
		if x.Power != "" {
			if power, err = e.db.Samples(ctx, building.Point{Device: x.Device, Stream: x.Power}, from, to, building.Hold); err != nil {
				return nil, err
			}
		}
		parts = append(parts, store.PartUse{Point: x.Point, Hours: s.Runs(x, run, power, room, from, to)})
	}
	for _, m := range s.Meters {
		back := meterBack
		if m.Now {
			back = building.Hold
		}
		list, err := e.db.Samples(ctx, m.Point, from, to, back)
		if err != nil {
			return nil, err
		}
		parts = append(parts, store.PartUse{Point: m.Point, Meter: true, Hours: s.Counts(m, list, from, to)})
	}
	if err := e.db.SetBuildingHours(ctx, id, parts, from, to, fresh); err != nil {
		return nil, err
	}

	zone := s.Zone()
	y, m, d := from.In(zone).Date()
	first := time.Date(y, m, d, 0, 0, 0, 0, zone)
	all, err := e.db.BuildingUse(ctx, id, first, to)
	if err != nil {
		return nil, err
	}
	outside := map[string]float64{}
	if s.Outside != nil {
		if outside, err = e.db.DayMeans(ctx, *s.Outside, s.TZ, first, to); err != nil {
			return nil, err
		}
	}
	var days []building.DayUse
	at := map[string]int{}
	for i := 0; ; i++ {
		t := time.Date(y, m, d+i, 0, 0, 0, 0, zone)
		if !t.Before(to) {
			break
		}
		x := building.DayUse{Day: t.Format(time.DateOnly), Open: len(s.On(t).Open) > 0, Fuels: map[string]building.Energy{}, Lost: map[string]float64{}}
		if v, ok := outside[x.Day]; ok {
			x.Outside = &v
		}
		at[x.Day] = i
		days = append(days, x)
	}
	fuels := map[bool]map[building.Point]string{false: {}, true: {}}
	for _, x := range s.Equipment {
		fuels[false][x.Point] = x.Fuel
	}
	for _, x := range s.Meters {
		fuels[true][x.Point] = x.Fuel
	}
	known := make([]map[building.Point]float64, len(days))
	for _, p := range all {
		f, ok := fuels[p.Meter][p.Point]
		if !ok {
			continue
		}
		for _, u := range p.Hours {
			i, ok := at[u.Hour.In(zone).Format(time.DateOnly)]
			if !ok {
				continue // the time zone has half hours
			}
			if !p.Meter {
				if u.UsedOff > 0 {
					days[i].Lost[f] += u.UsedOff
				}
				continue
			}
			v := days[i].Fuels[f]
			v.Used, v.Off = v.Used+u.Used, v.Off+u.UsedOff
			days[i].Fuels[f] = v
			if known[i] == nil {
				known[i] = map[building.Point]float64{}
			}
			known[i][p.Point] += u.Known
		}
	}
	for i := range days {
		if len(s.Meters) > 0 && len(known[i]) == len(s.Meters) {
			days[i].Known = 25
			for _, v := range known[i] {
				days[i].Known = min(days[i].Known, v)
			}
		}
	}
	return days, nil
}

// Running is a piece of equipment that runs now although the building is
// closed.
type Running struct {
	building.Point
	Name string `json:"name"`
	building.Episode
	Longer bool `json:"longer,omitempty"` // it began before Start, which is as far as it looks
}

// RunsClosed returns the equipment of a building that runs now although it is
// closed, the longest first. It counts from when that was noticed for a
// quarter of an hour.
func (e *Engine) RunsClosed(ctx context.Context, id string, s building.Setup, names map[string]string, now time.Time) ([]Running, error) {
	out := []Running{}
	_, used, _, _ := s.Now(now)
	if used || len(s.Equipment) == 0 {
		return out, nil
	}
	var devices, streams []string
	for _, x := range s.Equipment {
		devices, streams = append(devices, x.Device), append(streams, x.Stream)
	}
	latest, err := e.db.LatestOf(ctx, devices, streams)
	if err != nil {
		return nil, err
	}
	var parts []store.PartUse
	for _, x := range s.Equipment {
		p, ok := latest[x.Device][x.Stream]
		if !ok || p.Num == nil || p.Bad() || *p.Num <= x.Over || now.Sub(p.TS) >= building.Hold {
			continue
		}
		if parts == nil {
			if parts, err = e.db.BuildingUse(ctx, id, now.AddDate(0, 0, -EpisodesBack), now); err != nil {
				return nil, err
			}
		}
		i := slices.IndexFunc(parts, func(u store.PartUse) bool { return !u.Meter && u.Point == x.Point })
		if i < 0 {
			continue
		}
		list := building.Episodes(parts[i].Hours, s.Used(now.AddDate(0, 0, -EpisodesBack), now))
		// Heating that comes and goes is one episode; one that is needed adds
		// nothing to it, so it ends by itself.
		if n := len(list); n > 0 && now.Sub(list[n-1].End) < time.Hour {
			out = append(out, Running{x.Point, names[x.Device], list[n-1], list[n-1].Start.Sub(now.AddDate(0, 0, -EpisodesBack)) < 2*time.Hour})
		}
	}
	slices.SortFunc(out, func(a, b Running) int {
		return cmp.Or(a.Start.Compare(b.Start), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

// sayBuilding writes the streams of a building, so that rules, automations
// and dashboards can use them.
func (e *Engine) sayBuilding(ctx context.Context, x *store.Building, s building.Setup, names map[string]string, now time.Time, days []building.DayUse, newDay bool) error {
	open, used, _, _ := s.Now(now)
	running, err := e.RunsClosed(ctx, x.ID, s, names, now)
	if err != nil {
		return err
	}
	num := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	values := map[string]any{"building.open": num(open), "building.in_use": num(used)}
	if len(s.Equipment) > 0 {
		values["closed.running"], values["closed.minutes"], values["closed.what"] = float64(len(running)), 0.0, "nothing"
		if len(running) > 0 {
			var what []string
			for _, r := range running {
				what = append(what, r.Name)
			}
			values["closed.minutes"] = now.Sub(running[0].Start).Truncate(time.Minute).Minutes()
			values["closed.what"] = strings.Join(what, ", ")
		}
	}
	old, err := e.db.LatestOf(ctx, []string{x.ID}, []string{"building.open", "building.in_use", "closed.running"})
	if err != nil {
		return err
	}
	changed := now.Sub(x.Said) >= buildingKeep
	for k, p := range old[x.ID] {
		if v, ok := values[k]; ok && (p.Num == nil || *p.Num != v) {
			changed = true
		}
	}
	if newDay {
		yesterday := now.In(s.Zone()).AddDate(0, 0, -1).Format(time.DateOnly)
		for _, d := range days {
			if d.Day == yesterday && d.Known >= building.Whole {
				values["energy.day"] = d.Total()
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	x.Said = now
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: values}})
}
