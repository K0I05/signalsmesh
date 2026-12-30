package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	roadBatch = 40 // stations read at once
	// roadRound is how long one round may go on, so that other jobs get their
	// turn. The next round goes on with the rest.
	roadRound = 5 * time.Second
	// roadWait is how long after the hour its forecast is made, so that the
	// readings of the hour are in.
	roadWait = 2 * time.Minute
	// roadLook is how much of the past a forecast reads.
	roadLook = 50 * time.Hour
	// roadSoon is how far ahead ice counts as near.
	roadSoon = 6 * time.Hour
	// Ice is near from the first chance on until it is less than the second,
	// so that a chance around one of them does not come and go.
	soonFrom, soonUntil = 0.5, 0.35

	weatherEvery = time.Minute      // how often the public weather is looked after
	weatherCheck = 10 * time.Minute // how often the service is asked for something newer
	weatherRound = 30 * time.Second // like roadRound; one area takes about 20 s
	// The service wants to hear from whoever makes 86,400 requests in a day.
	// Of what the whole install made that day, forecasts go up to the first,
	// the radar for warnings to the second, and radar maps, which are only
	// looked at, stop at RadarMapRequests.
	forecastRequests = 80000
	radarRequests    = 70000
)

// RadarMapRequests is up to how many requests to the weather service in a day
// radar maps go on.
const RadarMapRequests = 50000

var errUsedUp = errors.New("today's share of requests to the weather service is used up")

// RoadLeads are the hours ahead at which forecasts are compared with what
// happened.
var RoadLeads = []int{1, 3, 6, 12, 18, 24}

// RunRoads looks after the public weather and makes the forecasts, winter
// maintenance plans and frost outlooks that are due, and works out buildings, high water, parking
// and waste bins.
func (e *Engine) RunRoads(ctx context.Context) error {
	if err := e.runWeather(ctx); err != nil {
		return err
	}
	if err := e.runRoads(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runLines(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runWinter(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runFields(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runBuildings(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runFloods(ctx, 0, 1); err != nil {
		return err
	}
	if err := e.runParkings(ctx, 0, 1); err != nil {
		return err
	}
	return e.runWaste(ctx, 0, 1)
}

// roadNotes are the attributes that a forecast looks at.
var roadNotes = append(slices.Clone(overview.PositionNotes), "station")

// roadSite is a station with what its place and its sensors are like.
type roadSite struct {
	store.RoadStation
	setup   roadcast.Setup
	invalid error
	place   *overview.Place
}

func (e *Engine) roadSites(ctx context.Context, list []store.RoadStation) ([]roadSite, error) {
	ids := make([]string, len(list))
	for i, x := range list {
		ids[i] = x.ID
	}
	latest, err := e.db.LatestOf(ctx, ids, overview.PositionStreams)
	if err != nil {
		return nil, err
	}
	notes, err := e.db.AttributesOf(ctx, ids, roadNotes)
	if err != nil {
		return nil, err
	}
	out := make([]roadSite, len(list))
	for i, x := range list {
		streams := map[string]store.Point{}
		for k, p := range latest[x.ID] {
			streams[k] = store.Point{TS: p.TS, Value: p.Value()}
		}
		out[i] = roadSite{RoadStation: x, place: overview.PlaceOf(streams, notes[x.ID])}
		out[i].setup, out[i].invalid = roadcast.ParseSetup(x.Setup)
		out[i].setup = withSensors(out[i].setup, notes[x.ID][store.ScopeClient+"/station"].Value)
	}
	return out, nil
}

// withSensors fills in what the station says about the sensor in the road
// where people set nothing.
func withSensors(s roadcast.Setup, station json.RawMessage) roadcast.Setup {
	var about struct {
		Road []struct {
			Surface string `json:"surface"`
		} `json:"road"`
		Subsurface []struct {
			Depth *float64 `json:"depth"` // cm
		} `json:"subsurface"`
	}
	if json.Unmarshal(station, &about) != nil {
		return s
	}
	i := max(s.Sensor, 1) - 1
	if i < len(about.Road) && s.Surface == "" {
		s.Surface = "asphalt"
		if strings.Contains(about.Road[i].Surface, "concrete") {
			s.Surface = "concrete"
		}
		s.Bridge = s.Bridge || strings.Contains(about.Road[i].Surface, "bridge")
	}
	if i < len(about.Subsurface) && about.Subsurface[i].Depth != nil {
		s.BelowDepth = *about.Subsurface[i].Depth / 100
	}
	return s
}

// runWeather gets all weather forecasts that are due.
func (e *Engine) runWeather(ctx context.Context) error {
	return errors.Join(e.runRoadWeather(ctx), e.runForecasts(ctx), e.runGlobalWeather(ctx))
}

// runRoadWeather gets the public weather for the stations and roads that need
// it.
func (e *Engine) runRoadWeather(ctx context.Context) error {
	list, err := e.db.RoadStations(ctx)
	if err != nil {
		return err
	}
	now := e.Now().UTC()
	sites, err := e.roadSites(ctx, list)
	if err != nil {
		return err
	}
	points, err := e.linePoints(ctx)
	if err != nil {
		return err
	}
	fields, err := e.db.FieldCells(ctx)
	if err != nil {
		return err
	}
	for _, c := range fields {
		if p, ok := cellPoint(c); ok {
			points[c] = p
		}
	}
	for _, x := range sites {
		if x.invalid != nil || x.place == nil || x.setup.Weather == roadcast.Station {
			continue
		}
		p, cell := geomet.Snap(x.place.Lat, x.place.Lon)
		if cell != x.Cell {
			// One that moves around must not ask for the weather everywhere.
			if x.Cell != "" && now.Sub(x.CellAt) < time.Hour {
				continue
			}
			if err := e.db.SetRoadCell(ctx, x.ID, cell, now); errors.Is(err, store.ErrNotFound) {
				continue // deleted meanwhile
			} else if err != nil {
				return err
			}
		}
		points[cell] = p
	}
	if e.Weather == nil || len(points) == 0 {
		return nil
	}
	state, err := e.db.RoadWeatherState(ctx)
	if err != nil {
		return err
	}
	rested := now.Sub(state.CheckedAt) >= weatherCheck || now.Before(state.CheckedAt)
	if state.Problem != "" && !rested {
		return nil // it was asked a moment ago
	}
	fail := func(err error) error {
		slog.Warn("no public weather for road forecasts", "err", err)
		state.Problem, state.CheckedAt = err.Error(), now
		return e.db.SetRoadWeatherState(ctx, state)
	}
	if rested {
		if ok, err := e.db.TakeWeatherRequests(ctx, now, 1, forecastRequests); err != nil {
			return err
		} else if !ok {
			return fail(errUsedUp)
		}
		run, err := e.Weather.Latest(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			return fail(err)
		}
		state.Run, state.CheckedAt, state.Problem = run, now, ""
		if err := e.db.SetRoadWeatherState(ctx, state); err != nil {
			return err
		}
	}
	cells := make([]string, 0, len(points))
	for c := range points {
		cells = append(cells, c)
	}
	missing, err := e.db.RoadWeatherMissing(ctx, cells, state.Run)
	if err != nil || len(missing) == 0 {
		return err
	}
	wanted := make([]geomet.Point, len(missing))
	for i, c := range missing {
		wanted[i] = points[c]
	}
	began := time.Now()
	for _, group := range geomet.Groups(wanted) {
		if time.Since(began) > weatherRound {
			return nil // the next round goes on
		}
		if ok, err := e.db.TakeWeatherRequests(ctx, now, geomet.Requests(state.Run, now), forecastRequests); err != nil {
			return err
		} else if !ok {
			return fail(errUsedUp)
		}
		all, err := e.Weather.Fetch(ctx, group, state.Run, now)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, geomet.ErrOutside):
			all = make([][]roadcast.Weather, len(group))
		case err != nil:
			return fail(err)
		}
		for i, p := range group {
			_, cell := geomet.Snap(p.Lat, p.Lon)
			if err := e.db.SetRoadWeather(ctx, cell, state.Run, all[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// runRoads makes the forecasts of this hour.
func (e *Engine) runRoads(ctx context.Context, part, parts int) error {
	now := e.Now().UTC()
	hour := now.Add(-roadWait).Truncate(time.Hour)
	began := time.Now()
	for done := map[string]bool{}; ; {
		list, err := e.db.DueRoadStations(ctx, hour, part, parts, roadBatch)
		if err != nil {
			return err
		}
		list = slices.DeleteFunc(list, func(x store.RoadStation) bool { return done[x.ID] })
		if len(list) == 0 {
			return nil
		}
		sites, err := e.roadSites(ctx, list)
		if err != nil {
			return err
		}
		for _, x := range sites {
			if time.Since(began) > roadRound {
				return nil
			}
			done[x.ID] = true
			if err := e.runRoad(ctx, x, hour, now); taken(err) || ctx.Err() != nil {
				return err
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				slog.Warn("road forecast failed", "device", x.ID, "err", err)
			}
		}
		if len(list) < roadBatch {
			return nil
		}
	}
}

func (e *Engine) runRoad(ctx context.Context, x roadSite, hour, now time.Time) error {
	out := store.RoadOutcome{Hour: hour, Soon: x.Soon}
	if x.invalid != nil {
		out.Problem = x.invalid.Error()
		return e.db.SetRoadOutcome(ctx, x.ID, out)
	}
	if x.place == nil {
		out.Problem = "the station has no position"
		return e.db.SetRoadOutcome(ctx, x.ID, out)
	}
	readings, last, err := e.db.RoadReadings(ctx, x.ID, x.setup, hour.Add(-roadLook), hour)
	if err != nil {
		return err
	}
	in := roadcast.Input{Road: x.setup.Road(x.place.Lat, x.place.Lon), Now: hour, Readings: readings, Before: x.Memory}
	var weather []forecast
	missing := map[string]string{}
	if x.setup.Weather != roadcast.Station {
		if weather, missing, err = e.forecasts(ctx, x, now, hour, &out.Run); err != nil {
			return err
		}
	}
	again := !x.Hour.Before(hour) // newer weather for an hour that was done
	if !again {
		if out.Scores, err = e.scoreRoad(ctx, x.ID, hour, readings); err != nil {
			return err
		}
	}
	// All are worked out, so that they can be compared later.
	made := map[string]*roadcast.Forecast{}
	add := func(w forecast) error {
		in.Weather = w.hours
		f, err := roadcast.Make(in)
		if err != nil {
			return err
		}
		body := store.RoadForecastBody{Hours: f.Hours, Measured: f.Measured, Place: w.place}
		if !w.run.IsZero() {
			body.Run = &w.run
		}
		out.Forecasts = append(out.Forecasts, store.RoadForecast{Source: w.source, MadeAt: hour, RoadForecastBody: body})
		out.Memory = &f.Memory
		made[w.source] = f
		return nil
	}
	var have []string
	for _, w := range weather {
		if err := add(w); err == nil {
			have = append(have, w.source)
		} else if errors.Is(err, roadcast.ErrNoWeather) {
			missing[w.source] = err.Error()
		}
	}
	noneAlone := add(forecast{source: roadcast.Station})
	source, problem, err := e.chooseForecast(ctx, x, now, have, missing)
	if err != nil {
		return err
	}
	best := made[source]
	out.WeatherProblem = problem
	if best != nil {
		out.Source = source
	}
	values := map[string]any{}
	if best == nil {
		out.Problem, out.Soon = noneAlone.Error(), false
		if new, _, err := e.db.RoadReadings(ctx, x.ID, x.setup, hour, now); err != nil {
			return err
		} else if len(readings) == 0 && len(new) > 0 {
			out.Problem = "the station just began to send, so the first one comes after the next full hour"
		}
		if x.Soon {
			values["forecast.ice_soon"] = 0.0 // or its alarm would stay for good
		}
		if x.Memory != nil { // there was a forecast before
			values["forecast.salt_soon"] = 0.0
		}
	} else {
		values, out.Soon = roadStreams(best, x.Soon)
		values["forecast.weather"] = source
	}
	if err := e.db.SetRoadOutcome(ctx, x.ID, out); err != nil {
		return err
	}
	// At the time of the last reading, so that a station that went quiet does
	// not seem to go on.
	if len(values) == 0 || last.IsZero() {
		return nil
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: x.ID, TS: last, Values: values}})
}

// publicWeather puts the public weather for a station into in. It returns
// why there is none.
func (e *Engine) publicWeather(ctx context.Context, x roadSite, now time.Time, in *roadcast.Input, run *time.Time) (string, error) {
	if e.Weather == nil {
		return "this server does not use the public weather forecast", nil
	}
	if x.Cell == "" {
		return "the public weather forecast is on its way", nil
	}
	w, at, outside, err := e.db.RoadWeather(ctx, x.Cell)
	if err != nil {
		return "", err
	}
	if outside {
		return geomet.ErrOutside.Error(), nil
	}
	*run = at // tried, even if it is of no use
	if len(w) > 0 && !w[len(w)-1].Time.Before(in.Now.Add(roadcast.Ahead)) && !w[0].Time.After(in.Now.Add(time.Hour)) {
		in.Weather = w
		return "", nil
	}
	state, err := e.db.RoadWeatherState(ctx)
	if err != nil {
		return "", err
	}
	if state.Problem != "" {
		return state.Problem, nil
	}
	return "the public weather forecast is on its way", nil
}

// roadStreams are the values that alarms and charts get from a forecast.
func roadStreams(f *roadcast.Forecast, soon bool) (map[string]any, bool) {
	low, grip, salt := math.Inf(1), math.Inf(1), 0.0
	var in6, in12 float64
	for i, h := range f.Hours[1:] {
		low, grip = min(low, h.Road), min(grip, h.Grip)
		if after := time.Duration(i+1) * time.Hour; after <= roadSoon {
			in6 = max(in6, h.Ice)
			if h.Unsalted != "" {
				salt = 1
			}
		}
		if i < 12 {
			in12 = max(in12, h.Ice)
		}
	}
	from := soonFrom
	if soon {
		from = soonUntil
	}
	soon = in6 >= from && !roadcast.Slippery(f.Hours[0].Condition)
	n := 0.0
	if soon {
		n = 1
	}
	if roadcast.Slippery(f.Hours[0].Condition) {
		salt = 0
	}
	return map[string]any{"forecast.ice_soon": n, "forecast.salt_soon": salt, "forecast.ice_chance_6h": math.Round(in6 * 100), "forecast.ice_chance_12h": math.Round(in12 * 100),
		"forecast.road_min_24h": low, "forecast.grip_min_24h": grip}, soon
}

// scoreRoad compares what was forecast for this hour with what was measured.
func (e *Engine) scoreRoad(ctx context.Context, id string, hour time.Time, readings []roadcast.Reading) ([]store.RoadScore, error) {
	var road, grip, air *float64
	condition := ""
	for _, r := range slices.Backward(readings) {
		if hour.Sub(r.Time) > 20*time.Minute {
			break
		}
		if road == nil {
			road = r.Road
		}
		if grip == nil {
			grip = r.Grip
		}
		if air == nil {
			air = r.Air
		}
		if condition == "" {
			condition = r.Condition
		}
	}
	if road == nil {
		return nil, nil
	}
	made := make([]time.Time, len(RoadLeads))
	for i, l := range RoadLeads {
		made[i] = hour.Add(-time.Duration(l) * time.Hour)
	}
	old, err := e.db.RoadForecasts(ctx, id, made)
	if err != nil {
		return nil, err
	}
	var out []store.RoadScore
	for _, f := range old {
		lead := int(hour.Sub(f.MadeAt) / time.Hour)
		if lead >= len(f.Hours) {
			continue
		}
		h := f.Hours[lead]
		s := store.RoadScore{Source: f.Source, Lead: lead, Day: hour.Truncate(24 * time.Hour), Off: h.Road - *road, StayOff: f.Hours[0].Road - *road,
			Within: *road >= h.RoadRange[0]-0.05 && *road <= h.RoadRange[1]+0.05, Cold: *road <= 0, ColdForecast: h.Road <= 0, IceForecast: h.Ice >= soonFrom}
		if condition != "" {
			icy := roadcast.Slippery(condition)
			s.Ice = &icy
		}
		if grip != nil {
			off := h.Grip - *grip
			s.GripOff = &off
		}
		if air != nil {
			off := h.Air - *air
			s.AirOff = &off
		}
		out = append(out, s)
	}
	return out, nil
}
