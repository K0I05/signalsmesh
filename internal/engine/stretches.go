package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/terrain"
)

const (
	// lineWait is how long after the hour roads are forecast, so that the
	// stations are done.
	lineWait = 6 * time.Minute
	// lineLate is until when it waits for stations that are not.
	lineLate = 15 * time.Minute
	// lineRetry is when it looks again for what is on its way.
	lineRetry = time.Minute
	// landRound is how long one round may ask for heights.
	landRound = 20 * time.Second
	// lineWorkers is how many processors a road may use.
	lineWorkers = 2
	// lineShadows is how many stations by a road are forecast from the
	// others, to see how well that goes.
	lineShadows = 40
)

// lineStation is a station that a road is forecast from.
type lineStation struct {
	roadSite
	at    stretch.Point
	hours []roadcast.Hour
}

// runLines makes the forecasts of this hour for roads.
func (e *Engine) runLines(ctx context.Context, part, parts int) error {
	now := e.Now().UTC()
	began := time.Now()
	ids, err := e.db.DueRoadLines(ctx, now, part, parts)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runLine(ctx, id, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("road forecast by stretches failed", "asset", id, "err", err)
		}
	}
	return nil
}

func (e *Engine) runLine(ctx context.Context, id string, now time.Time) error {
	x, err := e.db.RoadLine(ctx, id)
	if err != nil {
		return err
	}
	hour := now.Add(-lineWait).Truncate(time.Hour)
	seen := x.Due
	x.Due = hour.Add(time.Hour + lineWait)
	// stop keeps why there is no forecast, and ends a warning that rests on
	// an old one.
	stop := func(why string) error {
		x.Problem, x.Note, x.Stretches, x.Memory = why, "", nil, nil
		was := x.Soon
		x.Soon = false
		if err := e.db.SetRoadLine(ctx, x, seen); err != nil || !was {
			return err
		}
		return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: map[string]any{"forecast.ice_soon": 0.0, "forecast.salt_soon": 0.0}}})
	}
	// later keeps the last forecast and looks again soon.
	later := func(why string) error {
		x.Due = now.Add(lineRetry)
		if x.Problem = ""; hour.Sub(x.Hour) > time.Hour {
			x.Problem = why
		}
		return e.db.SetRoadLine(ctx, x, seen)
	}

	setup, err := stretch.ParseSetup(x.Setup)
	if err != nil {
		return stop(err.Error())
	}
	if !setup.Enabled {
		return stop("")
	}
	notes, err := e.db.AttributesOf(ctx, []string{id}, overview.PositionNotes)
	if err != nil {
		return err
	}
	var line []stretch.Point
	for _, p := range overview.LineOf(notes[id]) {
		line = append(line, stretch.Point(p))
	}
	pieces, err := setup.Cut(line)
	if err != nil {
		return stop(err.Error())
	}

	// The weather there.
	cells := make([]string, len(pieces))
	x.Cells = nil
	for i, p := range pieces {
		_, cells[i] = geomet.Snap(p.Middle.Lat, p.Middle.Lon)
		if !slices.Contains(x.Cells, cells[i]) {
			x.Cells = append(x.Cells, cells[i])
		}
	}
	weather := map[string][]roadcast.Weather{}
	why, broken := "this server does not use the public weather forecast", false
	if e.Weather != nil {
		state, err := e.db.RoadWeatherState(ctx)
		if err != nil {
			return err
		}
		why, broken = state.Problem, state.Problem != ""
		for _, c := range x.Cells {
			w, run, outside, err := e.db.RoadWeather(ctx, c)
			if err != nil {
				return err
			}
			switch {
			case outside:
				why = geomet.ErrOutside.Error()
			case run.IsZero() && state.Problem == "":
				return later("the public weather forecast is on its way")
			case coversDay(w, hour):
				weather[c] = w
			}
		}
	}

	stations, wait, err := e.lineStations(ctx, x.Workspace, pieces, hour)
	if err != nil {
		return err
	}
	if wait && now.Sub(hour) < lineLate {
		return later("the stations are not done yet")
	}

	if broken && len(weather) < len(x.Cells) {
		x.Due = now.Add(weatherCheck) // it is asked for again by then
	}
	land, done := e.land(ctx, x.Terrain, pieces, stations)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	x.Terrain, x.Note = land, ""
	if !done && e.Terrain != nil {
		x.Note = "The heights of the land are not all known yet."
	}

	type result struct {
		f   *roadcast.StretchForecast
		err error
	}
	results := make([]result, len(pieces))
	roads := make([]roadcast.Road, len(pieces))
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(lineWorkers, runtime.NumCPU()) {
		wg.Go(func() {
			for i := range next {
				p := pieces[i]
				in := roadcast.Stretch{Now: hour, Weather: weather[cells[i]]}
				near := aroundOf(p.Middle, stations, land, "")
				in.Stations = near.list
				if in.Weather == nil {
					in.Weather = near.weather()
				}
				sky := 1.0
				if l, ok := land[stretch.Key(p.Middle)]; ok {
					sky = l.Sky
				}
				roads[i] = setup.Road(p, sky, near.crew())
				in.Road = roads[i]
				if m, ok := x.Memory[stretch.Key(p.Middle)]; ok {
					in.Before = &m
				}
				results[i].f, results[i].err = roadcast.MakeStretch(in)
			}
		})
	}
	for i := range pieces {
		if ctx.Err() == nil {
			next <- i
		}
	}
	close(next)
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	all := make([]stretch.Stretch, 0, len(pieces))
	memory := map[string]roadcast.StretchMemory{}
	for i, r := range results {
		if r.err != nil {
			if errors.Is(r.err, roadcast.ErrNoWeather) {
				msg := "no weather forecast and no station near by"
				if why != "" {
					msg += ": " + why
				}
				return stop(msg)
			}
			return stop(r.err.Error())
		}
		p := pieces[i]
		s := stretch.Stretch{From: math.Round(p.From), To: math.Round(p.To), Bridge: p.Bridge, Concrete: p.Concrete, Sky: roads[i].SkyView, Km: math.Round(10*r.f.Km) / 10, On: r.f.Memory.On, Hours: stretch.List(r.f.Hours)}
		if r.f.Km < 0 {
			s.Km = -1
		}
		for _, q := range p.Line {
			s.Line = append(s.Line, [2]float64{math.Round(q.Lat*1e5) / 1e5, math.Round(q.Lon*1e5) / 1e5})
		}
		if l, ok := land[stretch.Key(p.Middle)]; ok {
			s.Height = &l.Height
		}
		all = append(all, s)
		memory[stretch.Key(p.Middle)] = r.f.Memory
	}
	again, first := x.Hour.Equal(hour), noPlanWith(x, now) != ""
	x.Hour, x.Problem, x.Stretches, x.Memory = hour, "", all, memory
	if len(weather) < len(x.Cells) {
		note := "Without the public weather forecast, so it goes by the weather at the stations"
		if why != "" {
			note += " (" + why + ")"
		}
		x.Note = strings.TrimSpace(note + ". " + x.Note)
	}
	if !done && e.Terrain != nil {
		x.Due = earlier(x.Due, now.Add(5*lineRetry))
	}
	from := soonFrom
	if x.Soon {
		from = soonUntil
	}
	o := stretch.Look(all, from)
	x.Soon = o.IceKm > 0
	if err := e.db.SetRoadLine(ctx, x, seen); err != nil {
		return err
	}
	if err := e.db.RoadForecastIs(ctx, id, hour, first, now); err != nil {
		return err
	}
	tenth := func(v float64) float64 { return math.Round(10*v) / 10 }
	if err := e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: now, Values: map[string]any{
		"forecast.ice_soon": number(x.Soon), "forecast.ice_km_6h": tenth(o.IceKm), "forecast.ice_where": o.Where,
		"forecast.salt_soon": number(o.SaltKm > 0), "forecast.ice_chance_6h": math.Round(100 * o.Ice6h), "forecast.road_min_24h": o.Low,
	}}}); err != nil {
		return err
	}
	if again {
		return nil
	}
	return e.shadow(ctx, pieces, stations, land, hour)
}

// coversDay tells whether a weather forecast reaches over the next 24 hours.
func coversDay(w []roadcast.Weather, hour time.Time) bool {
	return len(w) > 0 && !w[0].Time.After(hour.Add(time.Hour)) && !w[len(w)-1].Time.Before(hour.Add(roadcast.Ahead))
}

// lineStations returns the stations that say something about a road: those of
// its workspace and the ones below, whose readings everybody who sees the
// road there may see. wait tells that some near by have no forecast of this
// hour yet.
func (e *Engine) lineStations(ctx context.Context, workspace string, pieces []stretch.Piece, hour time.Time) (out []lineStation, wait bool, err error) {
	workspaces, err := e.db.Descendants(ctx, workspace)
	if err != nil {
		return nil, false, err
	}
	list, err := e.db.RoadStationsIn(ctx, workspaces)
	if err != nil || len(list) == 0 {
		return nil, false, err
	}
	sites, err := e.roadSites(ctx, list)
	if err != nil {
		return nil, false, err
	}
	var ids []string
	for _, s := range sites {
		if s.place == nil || s.invalid != nil {
			continue
		}
		at := stretch.Point(*s.place)
		if !slices.ContainsFunc(pieces, func(p stretch.Piece) bool { return stretch.Km(p.Middle, at) <= roadcast.NearestFar }) {
			continue
		}
		out = append(out, lineStation{roadSite: s, at: at})
		ids = append(ids, s.ID)
	}
	made, err := e.db.RoadForecastsAt(ctx, ids, hour)
	if err != nil {
		return nil, false, err
	}
	have := out[:0]
	open := false
	for _, s := range out {
		f, ok := made[s.ID]
		if !ok {
			wait = wait || s.Hour.Before(hour)
			continue
		}
		s.hours = f.Hours
		have = append(have, s)
		open = open || !s.setup.Bridge
	}
	if open { // a sensor on a bridge does not speak for the road
		have = slices.DeleteFunc(have, func(s lineStation) bool { return s.setup.Bridge })
	}
	return have, wait, nil
}

// around is what the stations say about a place.
type around struct {
	list    []roadcast.Around
	nearest *lineStation
}

// aroundOf looks from a place, without the station except.
func aroundOf(p stretch.Point, stations []lineStation, land map[string]terrain.Land, except string) around {
	var out around
	best := math.Inf(1)
	here, known := land[stretch.Key(p)]
	for i, s := range stations {
		km := stretch.Km(p, s.at)
		if s.ID == except || km > roadcast.NearestFar {
			continue
		}
		a := roadcast.Around{Km: km, Hours: s.hours}
		if there, ok := land[stretch.Key(s.at)]; ok && known {
			a.Below = here.Height - there.Height
		}
		out.list = append(out.list, a)
		if km < best {
			best, out.nearest = km, &stations[i]
		}
	}
	return out
}

// weather is that of the nearest station's forecast.
func (a around) weather() []roadcast.Weather {
	if a.nearest == nil {
		return nil
	}
	out := make([]roadcast.Weather, len(a.nearest.hours))
	for i, h := range a.nearest.hours {
		out[i] = roadcast.Weather{Time: h.Time, Air: h.Air, Dew: h.Dew, Wind: h.Wind, Cloud: h.Cloud, Precip: h.Precip}
		if h.Precip > 0 {
			snow := h.Snow
			out[i].Snow = &snow
		}
	}
	return out
}

// crew is how well the road is looked after at the nearest station.
func (a around) crew() float64 {
	if a.nearest == nil {
		return roadcast.Care{}.Crew()
	}
	switch s := a.nearest; {
	case s.setup.Salt == "yes":
		return 1
	case s.setup.Salt == "no":
		return 0
	case s.Memory != nil:
		return s.Memory.Care.Crew()
	}
	return roadcast.Care{}.Crew()
}

// land finds out how the land lies where the road and its stations are. It
// keeps what is known, and tells whether that is all.
func (e *Engine) land(ctx context.Context, known map[string]terrain.Land, pieces []stretch.Piece, stations []lineStation) (map[string]terrain.Land, bool) {
	out := map[string]terrain.Land{}
	var missing []stretch.Point
	add := func(p stretch.Point) {
		if l, ok := known[stretch.Key(p)]; ok {
			out[stretch.Key(p)] = l
		} else {
			missing = append(missing, p)
		}
	}
	for _, s := range stations {
		add(s.at)
	}
	for _, p := range pieces {
		add(p.Middle)
	}
	if len(missing) == 0 || e.Terrain == nil {
		return out, len(missing) == 0
	}
	ctx, cancel := context.WithTimeout(ctx, landRound)
	defer cancel()
	for _, p := range missing {
		l, err := e.Terrain.At(ctx, p.Lat, p.Lon)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("no heights for a road forecast", "err", err)
			}
			return out, false
		}
		out[stretch.Key(p)] = l
	}
	return out, true
}

// shadow forecasts the stations by a road from the others around, as if they
// were not there. How that did shows how good the forecast between stations
// is.
func (e *Engine) shadow(ctx context.Context, pieces []stretch.Piece, stations []lineStation, land map[string]terrain.Land, hour time.Time) error {
	n := 0
	for _, s := range stations {
		if n == lineShadows {
			break
		}
		if !slices.ContainsFunc(pieces, func(p stretch.Piece) bool { return stretch.Km(p.Middle, s.at) <= stretch.SureKm }) {
			continue
		}
		near := aroundOf(s.at, stations, land, s.ID)
		if len(near.list) == 0 {
			continue
		}
		n++
		road := s.setup.Road(s.at.Lat, s.at.Lon)
		road.Crew = near.crew()
		in := roadcast.Stretch{Road: road, Now: hour, Stations: near.list, Weather: near.weather()}
		if s.Cell != "" && e.Weather != nil {
			if w, _, _, err := e.db.RoadWeather(ctx, s.Cell); err != nil {
				return err
			} else if coversDay(w, hour) {
				in.Weather = w
			}
		}
		f, err := roadcast.MakeStretch(in)
		if err != nil {
			continue
		}
		if err := e.db.AddRoadForecast(ctx, s.ID, store.RoadForecast{Source: roadcast.Between, MadeAt: hour, RoadForecastBody: store.RoadForecastBody{Hours: f.Hours}}); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// linePoints returns the cells of the public weather that roads need.
func (e *Engine) linePoints(ctx context.Context) (map[string]geomet.Point, error) {
	cells, err := e.db.RoadLineCells(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]geomet.Point{}
	for _, c := range cells {
		if p, ok := cellPoint(c); ok {
			out[c] = p
		}
	}
	return out, nil
}

// cellPoint returns the point that a cell of the public weather is around.
func cellPoint(cell string) (geomet.Point, bool) {
	a, b, _ := strings.Cut(cell, ",")
	lat, err1 := strconv.ParseFloat(a, 64)
	lon, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil {
		return geomet.Point{}, false
	}
	p, _ := geomet.Snap(lat, lon) // the name is rounded; this is the point that it stands for
	return p, true
}
