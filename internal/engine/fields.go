package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	fieldBatch = 50
	// A field that may freeze is looked at every minute, others less often.
	fieldWatch, fieldCheck = time.Minute, 5 * time.Minute
	// fieldNear is from how far over the limit on a field is watched, °C.
	fieldNear = 4.0
	// fieldQuiet is after how long a station says nothing about now.
	fieldQuiet = time.Hour
	// fieldKeep is how often the streams of a field are written at least while
	// its station sends.
	fieldKeep = 10 * time.Minute
	// fieldOld is how old an outlook may be when there is no new one.
	fieldOld = 3 * time.Hour
	// fieldNights is from how many nights an outlook learns.
	fieldNights = 10
	// fieldLook is how far back the days of a new field are worked out if its
	// degree days do not begin earlier.
	fieldLook = 14 * 24 * time.Hour
)

// What stations usually call what they measure. °C, % and m/s.
var (
	airStreams      = []string{"temperature", "drybulb", "dry_bulb", "air_temperature"}
	dewStreams      = []string{"dewpoint", "dew_point"}
	wetStreams      = []string{"wetbulb", "wet_bulb"}
	humidityStreams = []string{"humidity", "relative_humidity"}
	windStreams     = []string{"wind_speed", "wind_avg_speed"}
)

// runFields makes the frost outlooks of this hour and looks at what the
// stations of fields measure.
func (e *Engine) runFields(ctx context.Context, part, parts int) error {
	now := e.Now().UTC()
	began := time.Now()
	list, err := e.db.DueFields(ctx, now, part, parts, fieldBatch)
	if err != nil {
		return err
	}
	for _, x := range list {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runField(ctx, x, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("frost outlook failed", "asset", x.ID, "err", err)
		}
	}
	return nil
}

// fieldStation is where the readings of a field come from.
type fieldStation struct {
	id                      string
	air, dew, wet, rh, wind string // streams, or nothing
	place                   *overview.Place
}

func (st *fieldStation) reads() (out []string) {
	for _, s := range []string{st.air, st.dew, st.wet, st.rh, st.wind} {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// reading makes sense of values by stream. Without air there is none.
func (st *fieldStation) reading(at time.Time, v map[string]float64) (r farm.Reading, wet, rh *float64, ok bool) {
	get := func(name string, low, high float64) *float64 {
		if x, ok := v[name]; ok && name != "" && x >= low && x <= high {
			return &x
		}
		return nil
	}
	air := get(st.air, -60, 60)
	if air == nil {
		return r, nil, nil, false
	}
	r = farm.Reading{Time: at, Air: *air, Dew: get(st.dew, -90, 60), Wind: get(st.wind, 0, 100)}
	rh = get(st.rh, 0, 105)
	if r.Dew == nil && rh != nil {
		if d, ok := farm.DewPoint(r.Air, *rh); ok {
			r.Dew = &d
		}
	}
	if rh == nil && r.Dew != nil {
		h := farm.Humidity(r.Air, *r.Dew)
		rh = &h
	}
	if wet = get(st.wet, -60, 60); wet == nil && r.Dew != nil {
		if w, ok := farm.WetBulb(r.Air, *r.Dew, farm.Pressure(0)); ok {
			wet = &w
		}
	}
	return r, wet, rh, true
}

// stationOf finds the station of a field and its streams. problem says why
// there is none although one is set. Whoever sees a field may see the devices
// of its workspace and of those below it, not others.
func (e *Engine) stationOf(ctx context.Context, x store.Field, s farm.Setup) (st *fieldStation, latest map[string]store.RawPoint, problem string, err error) {
	if s.Station == "" {
		return nil, nil, "", nil
	}
	below, err := e.db.Descendants(ctx, x.Workspace)
	if err != nil {
		return nil, nil, "", err
	}
	d, err := e.db.GetResource(ctx, s.Station)
	if errors.Is(err, store.ErrNotFound) || err == nil && (d.Kind != model.KindDevice || !slices.Contains(below, d.OwnerWorkspace)) {
		return nil, nil, "Its station no longer exists or belongs to another workspace.", nil
	} else if err != nil {
		return nil, nil, "", err
	}
	air := airStreams
	if s.Stream != "" {
		air = []string{s.Stream}
	}
	names := slices.Concat(air, dewStreams, wetStreams, humidityStreams, windStreams, overview.PositionStreams)
	all, err := e.db.LatestOf(ctx, []string{d.ID}, names)
	if err != nil {
		return nil, nil, "", err
	}
	latest = all[d.ID]
	newest := func(names []string) (best string) {
		for _, n := range names {
			if p, ok := latest[n]; ok && p.Num != nil && !p.Bad() && (best == "" || p.TS.Sub(latest[best].TS) > fieldQuiet) {
				best = n
			}
		}
		return best
	}
	st = &fieldStation{id: d.ID, air: newest(air), dew: newest(dewStreams), wet: newest(wetStreams), rh: newest(humidityStreams), wind: newest(windStreams)}
	notes, err := e.db.AttributesOf(ctx, []string{d.ID}, overview.PositionNotes)
	if err != nil {
		return nil, nil, "", err
	}
	points := map[string]store.Point{}
	for k, p := range latest {
		points[k] = store.Point{TS: p.TS, Value: p.Value()}
	}
	st.place = overview.PlaceOf(points, notes[d.ID])
	if st.air == "" {
		problem = "Its station sent no air temperature yet, under " + orList(air) + "."
	}
	return st, latest, problem, nil
}

func orList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	out := names[0]
	for _, n := range names[1 : len(names)-1] {
		out += ", " + n
	}
	return out + " or " + names[len(names)-1]
}

func (e *Engine) runField(ctx context.Context, x store.Field, now time.Time) error {
	seen := x.Due
	was := fieldLevel(x)
	hour := now.Add(-roadWait).Truncate(time.Hour)
	next := hour.Add(time.Hour + roadWait)
	x.Due = next
	setup, err := farm.ParseSetup(x.Setup)
	fail := func(why string) error {
		x.Problem, x.Outlook, x.Now, x.Hour, x.Note = why, nil, nil, hour, ""
		if err := e.db.SetField(ctx, x, nil, seen); err != nil || was == farm.None {
			return err
		}
		return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: levelStreams(farm.None)}})
	}
	if err != nil {
		return fail(err.Error())
	}
	st, latest, note, err := e.stationOf(ctx, x, setup)
	if err != nil {
		return err
	}
	var place *geomet.Point
	if area, err := farm.ParseArea(x.Area); err == nil {
		lat, lon := farm.Middle(area)
		place = &geomet.Point{Lat: lat, Lon: lon}
	} else if st != nil && st.place != nil {
		place = &geomet.Point{Lat: st.place.Lat, Lon: st.place.Lon}
	}
	if place == nil {
		return fail("draw the field on the map, so that the server knows which weather to look at")
	}
	_, cell := geomet.Snap(place.Lat, place.Lon)
	fresh := cell == x.Cell // the weather for it was asked for
	x.Cell = cell
	limits := setup.Limits()
	values := map[string]any{}
	var days []farm.Day

	if x.Hour.Before(hour) {
		x.Note = note
		var weather bool
		days, weather, err = e.fieldHour(ctx, &x, setup, st, *place, now, hour, values)
		if err != nil {
			return err
		}
		if !weather && (!fresh || now.Sub(hour) < winterLate) {
			x.Due = now.Add(fieldWatch) // it may come soon
		} else {
			x.Hour = hour
		}
	}
	// What the station says now.
	old := x.Now
	x.Now = nil
	if st != nil && st.air != "" {
		x.Due = earlier(x.Due, now.Add(fieldCheck))
		p := latest[st.air]
		at := map[string]float64{}
		for _, n := range st.reads() {
			if q := latest[n]; q.Num != nil && p.TS.Sub(q.TS) < fieldQuiet {
				at[n] = *q.Num
			}
		}
		r, wet, rh, ok := st.reading(p.TS, at)
		if !p.Bad() && ok && now.Sub(p.TS) < fieldQuiet {
			x.Now = fieldNow(r, wet, rh, setup, limits, x.Outlook, *place, old)
			if old != nil {
				x.Now.Kept = old.Kept
			}
			if limits.Some != nil && (x.Now.Low <= *limits.Some+fieldNear || x.Outlook != nil && x.Outlook.Level > 0) {
				x.Due = earlier(x.Due, now.Add(fieldWatch))
			}
			if r.Time.After(x.Now.Kept) && (r.Time.Sub(x.Now.Kept) >= fieldKeep || old == nil || old.Level != x.Now.Level) {
				x.Now.Kept = r.Time
				nowStreams(values, x.Now)
			}
		} else if ok && !p.Bad() {
			x.Note = "Its station sent no temperature since " + p.TS.UTC().Format("2006-01-02 15:04") + " UTC, so this is the forecast alone."
		}
	}
	level := fieldLevel(x)
	if len(values) > 0 || level != was {
		for k, v := range levelStreams(level) {
			values[k] = v
		}
	}
	if err := e.db.SetField(ctx, x, days, seen); err != nil || len(values) == 0 {
		return err
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: values}})
}

// fieldLevel is the worse of what is expected and what is measured.
func fieldLevel(x store.Field) int {
	level := farm.None
	if x.Outlook != nil {
		level = x.Outlook.Level
	}
	if x.Now != nil {
		level = max(level, x.Now.Level)
	}
	return level
}

func levelStreams(level int) map[string]any {
	return map[string]any{"frost.level": float64(level), "frost.level_name": farm.LevelNames[level]}
}

// nowNear is from how far over the limit on what is measured is an advisory:
// less than for an outlook, as it is not a forecast.
const nowNear = 1.0

func fieldNow(r farm.Reading, wet, rh *float64, s farm.Setup, l farm.Limits, o *farm.Outlook, place geomet.Point, old *farm.Now) *farm.Now {
	round := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		x := math.Round(*v*10) / 10
		return &x
	}
	n := &farm.Now{Time: r.Time, Air: *round(&r.Air), Wet: round(wet), Dew: round(r.Dew), Humidity: round(rh), Wind: round(r.Wind)}
	// The clouds are those of the forecast; without one, it takes the worst.
	wind, cloud := 0.0, 0.0
	if o != nil && len(o.Hours) > 0 {
		i := min(max(int(r.Time.Sub(o.Made).Round(time.Hour)/time.Hour), 0), len(o.Hours)-1)
		wind, cloud = o.Hours[i].Wind, o.Hours[i].Cloud
	}
	if r.Wind != nil {
		wind = *r.Wind
	}
	low := r.Air - s.Low*farm.Settled(place.Lat, place.Lon, r.Time, wind, cloud)
	n.Low = *round(&low)
	before := farm.None
	if old != nil {
		before = old.Level
	}
	n.Level = farm.LevelAt(n.Low, l, nowNear, before)
	return n
}

func nowStreams(out map[string]any, n *farm.Now) {
	out["frost.now"], out["air.temperature"] = n.Low, n.Air
	for k, v := range map[string]*float64{"air.wet_bulb": n.Wet, "air.dew_point": n.Dew, "air.humidity": n.Humidity} {
		if v != nil {
			out[k] = *v
		}
	}
	if n.Humidity != nil {
		if d, ok := farm.Deficit(n.Air, *n.Humidity); ok {
			out["air.vpd"] = math.Round(d*100) / 100
		}
	}
}

// fieldHour makes the outlook of an hour and works out the days. It returns
// the days that changed, and whether there was weather to make one with.
func (e *Engine) fieldHour(ctx context.Context, x *store.Field, s farm.Setup, st *fieldStation, place geomet.Point, now, hour time.Time, values map[string]any) (changed []farm.Day, weather bool, err error) {
	zone := s.Zone()
	today := hour.In(zone).Format(time.DateOnly)
	night := farm.NightOf(hour.In(zone))
	limits := s.Limits()

	var readings []farm.Reading
	if st != nil && st.air != "" {
		if changed, readings, err = e.fieldDays(ctx, *x, s, st, now, limits); err != nil {
			return nil, false, err
		}
	}
	from := now.Add(-fieldLook).In(zone).Format(time.DateOnly)
	if s.Since != "" && s.Since < from {
		from = s.Since
	}
	stored, err := e.db.FieldHistory(ctx, x.ID, from)
	if err != nil {
		return nil, false, err
	}
	history := mergeDays(stored, changed)
	x.Filled = today

	// The weather forecasts there are, the best first.
	site := roadSite{RoadStation: store.RoadStation{Cell: x.Cell}, setup: roadcast.Setup{Weather: s.Weather}}
	if st != nil {
		site.ID = st.id
	} else {
		site.ID = x.ID // somebody may send a forecast for the field itself
	}
	var run time.Time
	have, missing, err := e.forecasts(ctx, site, now, hour, &run)
	if err != nil {
		return nil, false, err
	}
	if st != nil && !slices.ContainsFunc(have, func(f forecast) bool { return f.source == roadcast.Own }) {
		site.ID = x.ID
		more, _, err := e.forecasts(ctx, site, now, hour, &run)
		if err != nil {
			return nil, false, err
		}
		have = more
	}
	use, why := fieldForecast(have, missing, s.Weather)
	before := farm.None
	if x.Outlook != nil {
		before = x.Outlook.Level
	}
	last := x.Outlook
	x.Outlook, x.Problem = nil, ""
	if use == nil {
		if x.Problem = why; last != nil && x.Hour.Unix() > 0 && hour.Sub(last.Made) <= fieldOld {
			x.Outlook = last // better than none
		}
	} else {
		if why != "" {
			x.Note = joinNotes(x.Note, why)
		}
		in := farm.Input{Now: hour, Lat: place.Lat, Lon: place.Lon, Weather: use.hours, Readings: readings, Low: s.Low, Limits: limits, Before: before}
		for _, d := range slices.Backward(history) {
			if d.Day < night && d.Source == use.source && d.Raw != nil && d.Night != nil && len(in.Nights) < fieldNights && (d.Day < today || hour.In(zone).Hour() >= 12) {
				in.Nights = append(in.Nights, farm.Night{Forecast: *d.Raw, Low: *d.Night})
			}
		}
		o, err := farm.Make(in)
		if err != nil {
			x.Problem = err.Error()
		} else {
			weather = true
			o.Source, o.Place = use.source, use.place
			x.Outlook = o
			values["frost.low"], values["frost.wet_bulb"] = o.Low, o.Wet
			if limits.Some != nil {
				values["frost.limit"], values["frost.hours"] = *limits.Some, o.Under
			}
			// What counts is what was said until six in the evening.
			if h := hour.In(zone).Hour(); h >= 12 && h <= 18 {
				end, _ := time.ParseInLocation(time.DateOnly, night, zone)
				said, raw := o.Lowest(end.Add(12 * time.Hour))
				changed = mergeDays(changed, []farm.Day{{Day: night, Said: &said, Raw: &raw, Source: use.source, Some: limits.Some}})
			}
		}
	}
	history = mergeDays(stored, changed)
	if s.Since != "" {
		farm.Sum(history, s, today)
		if i := slices.IndexFunc(history, func(d farm.Day) bool { return d.Day == today }); i >= 0 && history[i].Total != nil {
			values["gdd.total"] = *history[i].Total
			if history[i].Degrees != nil {
				values["gdd.day"] = *history[i].Degrees
			}
		}
	}
	return changed, weather, nil
}

func joinNotes(a, b string) string {
	if a == "" {
		return b
	}
	return a + " " + b
}

// fieldForecast chooses a weather forecast: the one asked for, else one that
// somebody sends for this place, else the first.
func fieldForecast(have []forecast, missing map[string]string, wanted string) (use *forecast, why string) {
	find := func(source string) *forecast {
		if i := slices.IndexFunc(have, func(f forecast) bool { return f.source == source }); i >= 0 {
			return &have[i]
		}
		return nil
	}
	if wanted != "" {
		if use = find(wanted); use != nil {
			return use, ""
		}
		why = "No forecast from " + forecaster[wanted] + ": " + missing[wanted] + "."
	}
	for _, s := range []string{roadcast.Own, roadcast.Public, roadcast.NWS} {
		if use = find(s); use != nil {
			return use, why
		}
	}
	if why == "" {
		why = "No forecast from " + forecaster[roadcast.Public] + ": " + missing[roadcast.Public] + "; nor from " + forecaster[roadcast.NWS] + ": " + missing[roadcast.NWS] + "."
	}
	return nil, why
}

// fieldDays works out the days that may have changed, and returns the
// readings of the last day and a half.
func (e *Engine) fieldDays(ctx context.Context, x store.Field, s farm.Setup, st *fieldStation, now time.Time, limits farm.Limits) ([]farm.Day, []farm.Reading, error) {
	zone := s.Zone()
	from := now.Add(-fieldLook)
	if x.Filled != "" {
		// Readings that come late count for two days.
		if t, err := time.ParseInLocation(time.DateOnly, x.Filled, zone); err == nil {
			from = t.AddDate(0, 0, -2)
		}
	} else if t, err := time.ParseInLocation(time.DateOnly, s.Since, zone); err == nil && t.Before(from) {
		from = t
	}
	if oldest := now.AddDate(0, 0, -store.FieldDays); from.Before(oldest) {
		from = oldest
	}
	y, m, d := from.In(zone).Date()
	from = time.Date(y, m, d, 0, 0, 0, 0, zone)
	days, err := e.db.StationDays(ctx, st.id, st.air, s.TZ, from, now)
	if err != nil {
		return nil, nil, err
	}
	// The night that was under way at the start is not whole.
	if len(days) > 0 && days[0].Day == from.Format(time.DateOnly) {
		days[0].Night = nil
	}

	times, values, err := e.db.Binned(ctx, st.id, st.reads(), now.Add(-48*time.Hour), now)
	if err != nil {
		return nil, nil, err
	}
	var readings []farm.Reading
	type night struct {
		wet, under *float64
		first      time.Time
	}
	nights := map[string]*night{}
	for i, at := range times {
		r, wet, _, ok := st.reading(at, values[i])
		if !ok {
			continue
		}
		readings = append(readings, r)
		name := farm.NightOf(at.In(zone))
		n := nights[name]
		if n == nil {
			n = &night{first: at}
			nights[name] = n
		}
		if wet != nil && (n.wet == nil || *wet < *n.wet) {
			v := math.Round(*wet*10) / 10
			n.wet = &v
		}
		if limits.Some == nil {
			continue
		}
		if n.under == nil {
			n.under = new(float64)
		}
		if r.Air <= *limits.Some {
			until := now
			if i+1 < len(times) {
				until = times[i+1]
			}
			*n.under += min(until.Sub(at), time.Hour).Hours()
		}
	}
	for name, n := range nights {
		if n.first.Sub(now.Add(-48*time.Hour)) < time.Hour {
			continue // it began earlier, and was worked out then
		}
		if n.under != nil {
			*n.under = math.Round(*n.under*10) / 10
		}
		days = mergeDays(days, []farm.Day{{Day: name, Wet: n.wet, Under: n.under, Some: limits.Some}})
	}
	return days, readings, nil
}

// mergeDays puts what is known of days in b over a. Both are in order.
func mergeDays(a, b []farm.Day) []farm.Day {
	out := slices.Clone(a)
	over := func(x *(*float64), y *float64) {
		if y != nil {
			*x = y
		}
	}
	for _, d := range b {
		i, ok := slices.BinarySearchFunc(out, d.Day, func(x farm.Day, day string) int {
			switch {
			case x.Day < day:
				return -1
			case x.Day > day:
				return 1
			}
			return 0
		})
		if !ok {
			out = slices.Insert(out, i, d)
			continue
		}
		o := &out[i]
		if d.Low != nil {
			o.Hours = d.Hours
		}
		over(&o.Low, d.Low)
		over(&o.High, d.High)
		over(&o.Night, d.Night)
		over(&o.Wet, d.Wet)
		over(&o.Under, d.Under)
		over(&o.Some, d.Some)
		over(&o.Said, d.Said)
		over(&o.Raw, d.Raw)
		if d.Source != "" {
			o.Source = d.Source
		}
	}
	return out
}
