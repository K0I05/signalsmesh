package engine

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

// The water in the soil of fields; see package farm for how it is counted.

const (
	// globalSource is the name of Environment Canada's global forecast among
	// the forecasts of a place.
	globalSource = "global"
	globalStale  = 18 * time.Hour // from here on a newer run is worth asking for again
	waterAhead   = 9              // days
	// waterLook is how far back the water of a field can be counted.
	waterLook = 300
)

// What rain gauges are usually called, and how they count.
var rainStreams = []struct{ name, kind string }{
	{"rain_total", farm.RainTotal}, {"precipitation_total", farm.RainTotal}, {"rainfall_total", farm.RainTotal},
	{"precipitation_1h", farm.RainHour}, {"rain_1h", farm.RainHour},
	{"rain", farm.RainAmount}, {"rainfall", farm.RainAmount}, {"precipitation", farm.RainAmount},
	{"precipitation_rate", farm.RainRate}, {"rain_rate", farm.RainRate},
}

var sunStreams = []string{"solar_radiation", "solar", "irradiance"}

// runGlobalWeather gets the forecast of the days ahead for the fields whose
// water is counted, once a day.
func (e *Engine) runGlobalWeather(ctx context.Context) error {
	if e.Weather == nil {
		return nil
	}
	cells, err := e.db.WaterCells(ctx)
	if err != nil || len(cells) == 0 {
		return err
	}
	now := e.Now().UTC()
	have, err := e.db.ForecastPoints(ctx, globalSource, cells)
	if err != nil {
		return err
	}
	var points []geomet.Point
	for _, c := range cells {
		if p, ok := cellPoint(c); ok && !have[c].Due.After(now) {
			points = append(points, p)
		}
	}
	if len(points) == 0 {
		return nil
	}
	keep := func(list []geomet.Point, set func(i int, x *store.ForecastPoint)) error {
		for i, p := range list {
			_, cell := geomet.Snap(p.Lat, p.Lon)
			x := have[cell]
			x.Source, x.Cell = globalSource, cell
			set(i, &x)
			if err := e.db.SetForecastPoint(ctx, x, false); err != nil {
				return err
			}
		}
		return nil
	}
	fail := func(list []geomet.Point, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("no forecast for the days ahead", "err", err)
		return keep(list, func(_ int, x *store.ForecastPoint) {
			x.Problem, x.Due = err.Error(), now.Add(min(5*time.Minute<<min(x.Fails, 8), feedWait))
			x.Fails++
		})
	}
	take := func(n int) error {
		ok, err := e.db.TakeWeatherRequests(ctx, now, n, forecastRequests)
		if err == nil && !ok {
			return errUsedUp
		}
		return err
	}
	if err := take(1); err != nil {
		return fail(points, err)
	}
	run, err := e.Weather.LatestGlobal(ctx)
	if err != nil {
		return fail(points, err)
	}
	began := time.Now()
	for _, group := range geomet.Groups(points) {
		if time.Since(began) > weatherRound {
			return nil // the next round goes on
		}
		if err := take(geomet.GlobalRequests()); err != nil {
			return fail(group, err)
		}
		all, err := e.Weather.FetchGlobal(ctx, group, run)
		if err != nil {
			if err := fail(group, err); err != nil {
				return err
			}
			continue
		}
		// The run of midnight UTC is there from about five in the morning on.
		due := now.Truncate(24 * time.Hour).Add(30*time.Hour + 30*time.Minute)
		if now.Sub(run) > globalStale {
			due = now.Add(time.Hour)
		}
		if err := keep(group, func(i int, x *store.ForecastPoint) {
			x.Problem, x.Fails, x.Issued, x.Weather, x.Due = "", 0, &run, all[i], due
		}); err != nil {
			return err
		}
	}
	return nil
}

// waterSources are the forecasts to take the days ahead from, the best first.
func waterSources(wanted string) []string {
	out := []string{roadcast.Own, roadcast.NWS, globalSource}
	switch wanted {
	case roadcast.Public:
		out = []string{globalSource, roadcast.Own, roadcast.NWS}
	case roadcast.NWS:
		out = []string{roadcast.NWS, roadcast.Own, globalSource}
	}
	return out
}

// daysFrom is the day in the field's time zone from which on its days may
// have changed.
func daysFrom(x store.Field, s farm.Setup, now time.Time) time.Time {
	zone := s.Zone()
	from := now.Add(-fieldLook)
	if x.Filled != "" {
		// Readings that come late count for two days.
		if t, err := time.ParseInLocation(time.DateOnly, x.Filled, zone); err == nil {
			from = t.AddDate(0, 0, -2)
		}
	} else {
		if t, err := time.ParseInLocation(time.DateOnly, s.Since, zone); err == nil && t.Before(from) {
			from = t
		}
		if s.Water != nil && s.Water.Enabled {
			if t, err := time.ParseInLocation(time.DateOnly, s.Water.First(), zone); err == nil && t.Before(from) {
				from = t
				if oldest := now.AddDate(0, 0, -waterLook); from.Before(oldest) {
					from = oldest
				}
			}
		}
	}
	if oldest := now.AddDate(0, 0, -store.FieldDays); from.Before(oldest) {
		from = oldest
	}
	y, m, d := from.In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, zone)
}

// RainOf finds the rain gauge of a station: its stream and how that counts.
func (e *Engine) rainOf(ctx context.Context, station string, w farm.Water) (stream, kind string, err error) {
	if w.Rain != "" {
		kind = w.RainKind
		for _, r := range rainStreams {
			if kind == "" && r.name == w.Rain {
				kind = r.kind
			}
		}
		if kind == "" {
			kind = farm.RainAmount
		}
		return w.Rain, kind, nil
	}
	names := make([]string, len(rainStreams))
	for i, r := range rainStreams {
		names[i] = r.name
	}
	latest, err := e.db.LatestOf(ctx, []string{station}, names)
	if err != nil {
		return "", "", err
	}
	for _, r := range rainStreams {
		if p, ok := latest[station][r.name]; ok && p.Num != nil {
			if w.RainKind != "" {
				r.kind = w.RainKind
			}
			return r.name, r.kind, nil
		}
	}
	return "", "", nil
}

// fieldSeen returns what else than the temperature the station and the probe
// measured on the days that may have changed.
func (e *Engine) fieldSeen(ctx context.Context, x store.Field, s farm.Setup, st *fieldStation, now time.Time) ([]farm.Day, error) {
	w := *s.Water
	from := daysFrom(x, s, now)
	by := map[string]*farm.Air{}
	day := func(name string) *farm.Air {
		if by[name] == nil {
			by[name] = &farm.Air{}
		}
		return by[name]
	}
	round := func(v float64) *float64 {
		v = math.Round(v*100) / 100
		return &v
	}
	if st != nil {
		sun := w.Sun
		if sun == "" {
			latest, err := e.db.LatestOf(ctx, []string{st.id}, sunStreams)
			if err != nil {
				return nil, err
			}
			for _, n := range sunStreams {
				if p, ok := latest[st.id][n]; ok && p.Num != nil {
					sun = n
					break
				}
			}
		}
		// The dew point follows from the air and its humidity, hour by hour.
		streams := append(st.reads(), sun)
		type sums struct{ dew, wind, sun, nd, nw, ns float64 }
		all := map[string]*sums{}
		// A month at a time, as a first look can go back far.
		for a := from; a.Before(now); a = a.AddDate(0, 0, 30) {
			b := a.AddDate(0, 0, 30)
			if b.After(now) {
				b = now
			}
			times, values, err := e.db.Binned(ctx, st.id, streams, a, b)
			if err != nil {
				return nil, err
			}
			for i, at := range times {
				name := at.In(s.Zone()).Format(time.DateOnly)
				c := all[name]
				if c == nil {
					c = &sums{}
					all[name] = c
				}
				if v, ok := values[i][sun]; ok && sun != "" && v >= -20 && v < 2000 {
					c.sun, c.ns = c.sun+max(0, v), c.ns+1
				}
				r, _, _, ok := st.reading(at, values[i])
				if !ok {
					continue
				}
				if r.Dew != nil {
					c.dew, c.nd = c.dew+*r.Dew, c.nd+1
				}
				if r.Wind != nil {
					c.wind, c.nw = c.wind+*r.Wind, c.nw+1
				}
			}
		}
		today := now.In(s.Zone()).Format(time.DateOnly)
		for name, c := range all {
			if name == today {
				continue // half a day says nothing about the whole
			}
			a := day(name)
			if c.nd > 0 {
				a.Dew = round(c.dew / c.nd)
			}
			if c.nw > 0 {
				a.Wind = round(farm.AtTwo(c.wind/c.nw, w.WindAt))
			}
			if c.ns > 0 {
				a.Sun = round(c.sun / c.ns * 0.0864) // W/m2 all day long to MJ/m2
			}
		}
		stream, kind, err := e.rainOf(ctx, st.id, w)
		if err != nil {
			return nil, err
		}
		if stream != "" {
			// A counter needs to be known from before the first day.
			rain, err := e.db.RainDays(ctx, st.id, stream, kind, s.TZ, from.AddDate(0, 0, -1), now)
			if err != nil {
				return nil, err
			}
			first := from.Format(time.DateOnly)
			begun := x.Filled != ""
			for t := from; !t.After(now); t = t.AddDate(0, 0, 1) {
				name := t.Format(time.DateOnly)
				if v, ok := rain[name]; ok && name >= first {
					day(name).Rain, begun = round(v), true
				} else if begun && kind == farm.RainAmount && all[name] != nil {
					day(name).Rain = round(0) // many gauges only send when it rains
				}
			}
		}
	}
	if w.Probe != "" {
		if ok, err := e.near(ctx, x, w.Probe); err != nil {
			return nil, err
		} else if ok {
			_, last, err := e.db.NumberDays(ctx, w.Probe, []string{w.ProbeStream}, s.TZ, from, now)
			if err != nil {
				return nil, err
			}
			for name, v := range last {
				if p := v[w.ProbeStream]; p >= 0 && p <= 100 {
					day(name).Soil = round(p)
				}
			}
		}
	}
	var out []farm.Day
	for name, a := range by {
		out = append(out, farm.Day{Day: name, Seen: a})
	}
	slices.SortFunc(out, func(a, b farm.Day) int {
		if a.Day < b.Day {
			return -1
		}
		return 1
	})
	return out, nil
}

// near tells whether a device belongs to the workspace of a field or to one
// below it. Whoever sees the field may see those, not others.
func (e *Engine) near(ctx context.Context, x store.Field, id string) (bool, error) {
	below, err := e.db.Descendants(ctx, x.Workspace)
	if err != nil {
		return false, err
	}
	return e.db.DeviceIn(ctx, id, below)
}

// fieldAhead returns the weather of the days to come, and of today.
func (e *Engine) fieldAhead(ctx context.Context, x store.Field, s farm.Setup, st *fieldStation, place geomet.Point, now time.Time) ([]farm.Day, error) {
	own := []string{x.ID}
	if st != nil {
		own = []string{st.id, x.ID}
	}
	zone := s.Zone()
	by := map[string]map[string]farm.Air{}
	rest := map[string]*farm.Air{}
	for _, id := range own {
		got, err := e.db.ForecastsFor(ctx, x.Cell, id)
		if err != nil {
			return nil, err
		}
		for _, source := range []string{roadcast.Own, roadcast.NWS, globalSource} {
			if p, ok := got[source]; ok && by[source] == nil && p.Issued != nil && now.Sub(*p.Issued) < 3*24*time.Hour {
				by[source], rest[source] = farm.AirOf(p.Weather, zone, place.Lat, source, now)
			}
		}
	}
	var out []farm.Day
	y, m, d := now.In(zone).Date()
	today := now.In(zone).Format(time.DateOnly)
	stored, err := e.db.FieldHistory(ctx, x.ID, today)
	if err != nil {
		return nil, err
	}
	known := len(stored) > 0 && stored[0].Day == today && stored[0].Ahead != nil // from before the day began
	for i := range waterAhead {
		name := time.Date(y, m, d+i, 12, 0, 0, 0, zone).Format(time.DateOnly)
		for _, source := range waterSources(s.Weather) {
			if a, ok := by[source][name]; ok {
				out = append(out, farm.Day{Day: name, Ahead: &a})
				break
			}
			if name == today && known && stored[0].Ahead.Source == source {
				break // a source that comes after it does not take over because it began earlier
			}
			if a := rest[source]; a != nil && name == today && !known {
				out = append(out, farm.Day{Day: name, Ahead: a})
				break
			}
		}
	}
	return out, nil
}

// FieldWater counts the water in the soil of a field, with the days as they
// are kept, and says what follows from it.
func FieldWater(ctx context.Context, db *store.Store, id string, s farm.Setup, lat float64, now time.Time) (days []farm.WaterDay, missing int, a *farm.Advice, err error) {
	w := *s.Water
	stored, err := db.FieldHistory(ctx, id, w.First())
	if err != nil {
		return nil, 0, nil, err
	}
	given, err := db.Watered(ctx, id, s.TZ, w.First())
	if err != nil {
		return nil, 0, nil, err
	}
	for name, mm := range given {
		stored = mergeDays(stored, []farm.Day{{Day: name}})
		i := slices.IndexFunc(stored, func(d farm.Day) bool { return d.Day == name })
		if d := &stored[i]; d.Water != nil {
			mm += *d.Water
		}
		stored[i].Water = &mm
	}
	today := now.In(s.Zone()).Format(time.DateOnly)
	days, missing = w.Count(stored, s.Crop, lat, today, true)
	dry, _ := w.Count(stored, s.Crop, lat, today, false)
	return days, missing, w.Advise(days, dry, today), nil
}

// fieldWater does an hour's work on the water of a field. It writes the days
// that changed itself, as the count goes over all that there are.
func (e *Engine) fieldWater(ctx context.Context, x *store.Field, s farm.Setup, st *fieldStation, place geomet.Point, now time.Time, days []farm.Day, values map[string]any) error {
	if s.Water == nil || !s.Water.Enabled {
		if x.Water != nil {
			values["water.need"], values["water.need_name"] = 0.0, farm.NeedNames[farm.Enough]
		}
		x.Water = nil
		return nil
	}
	seen, err := e.fieldSeen(ctx, *x, s, st, now)
	if err != nil {
		return err
	}
	ahead, err := e.fieldAhead(ctx, *x, s, st, place, now)
	if err != nil {
		return err
	}
	if err := e.db.SetFieldDays(ctx, x.ID, mergeDays(mergeDays(days, seen), ahead)); err != nil {
		return err
	}
	list, _, a, err := FieldWater(ctx, e.db, x.ID, s, place.Lat, now)
	if err != nil {
		return err
	}
	if x.Water = a; a == nil {
		return nil
	}
	today := now.In(s.Zone()).Format(time.DateOnly)
	d := list[slices.IndexFunc(list, func(d farm.WaterDay) bool { return d.Day == today })]
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	values["water.need"], values["water.need_name"] = float64(max(a.Need, 0)), farm.NeedNames[a.Need]
	values["water.short"], values["water.limit"], values["water.give"] = a.Short, a.Limit, a.Give
	values["water.eto"], values["water.used"], values["water.rain"] = round(d.ETo), round(d.Used), round(d.Rain)
	return nil
}
