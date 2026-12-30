package engine

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	forecastRound  = 20 * time.Second // like roadRound
	forecastAtOnce = 4                // questions to one source
	// forecastGone is when to ask again about a place that a source has no
	// forecast for.
	forecastGone = 24 * time.Hour
	// forecastSpan is over how many days forecasts are compared to find the
	// best one.
	forecastSpan = 30
	// nearHours is how much of a forecast is of use for the next day.
	nearHours = 48
)

// bestLeads are the hours ahead that count in choosing the best forecast.
var bestLeads = []int{6, 12}

// forecaster names a source in messages.
var forecaster = map[string]string{
	roadcast.Public: "Environment Canada", roadcast.NWS: "the National Weather Service", roadcast.Airport: "an airport near by", roadcast.Own: "your own source",
}

// runForecasts gets the forecasts of the other sources for the stations, so
// that they can be compared.
func (e *Engine) runForecasts(ctx context.Context) error {
	if e.Feeds == nil {
		return nil
	}
	list, err := e.db.RoadStations(ctx)
	if err != nil {
		return err
	}
	fields, err := e.db.FieldCells(ctx)
	if err != nil || len(list)+len(fields) == 0 {
		return err
	}
	now := e.Now().UTC()
	sites, err := e.roadSites(ctx, list)
	if err != nil {
		return err
	}
	points := map[string]geomet.Point{}
	var cells []string
	for _, x := range sites {
		if x.invalid != nil || x.place == nil || x.setup.Weather == roadcast.Station {
			continue
		}
		p, cell := geomet.Snap(x.place.Lat, x.place.Lon)
		if x.Cell != "" && x.Cell != cell {
			continue // it moves; see runRoadWeather
		}
		if _, ok := points[cell]; !ok {
			points[cell] = p
			cells = append(cells, cell)
		}
	}
	for _, cell := range fields {
		if _, ok := points[cell]; ok {
			continue
		}
		if p, ok := cellPoint(cell); ok {
			points[cell] = p
			cells = append(cells, cell)
		}
	}
	began := time.Now()
	for _, f := range feeds.Forecasters {
		have, err := e.db.ForecastPoints(ctx, f.ID, cells)
		if err != nil {
			return err
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		var failed error
		slots := make(chan struct{}, forecastAtOnce)
		for _, cell := range cells {
			x, ok := have[cell]
			if ok && x.Due.After(now) {
				continue
			}
			slots <- struct{}{}
			if time.Since(began) > forecastRound || ctx.Err() != nil {
				<-slots
				break // the next round goes on
			}
			x.Source, x.Cell = f.ID, cell
			wg.Go(func() {
				defer func() { <-slots }()
				if err := e.askForecast(ctx, f, x, points[cell], now); err != nil {
					mu.Lock()
					failed = errors.Join(failed, err)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if failed != nil || ctx.Err() != nil {
			return errors.Join(failed, ctx.Err())
		}
	}
	return nil
}

func (e *Engine) askForecast(ctx context.Context, f *feeds.Forecaster, x store.ForecastPoint, p geomet.Point, now time.Time) error {
	got, err := e.Feeds.Forecast(ctx, f, p.Lat, p.Lon)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	gone := errors.Is(err, feeds.ErrNoForecast)
	switch {
	case gone:
		x.Problem, x.Fails, x.Issued, x.Place, x.Due = err.Error(), 0, nil, "", now.Add(forecastGone)
	case err != nil:
		slog.Warn("no forecast", "source", f.ID, "err", err)
		x.Problem, x.Due = err.Error(), now.Add(min(5*time.Minute<<min(x.Fails, 8), feedWait))
		x.Fails++
	default:
		x.Problem, x.Fails, x.Issued, x.Place, x.Weather, x.Due = "", 0, &got.Issued, got.Place, got.Hours, now.Add(f.Every)
	}
	return e.db.SetForecastPoint(ctx, x, gone)
}

// forecast is the weather that one source expects at a station.
type forecast struct {
	source string
	run    time.Time
	place  string
	hours  []roadcast.Weather
}

// forecasts returns those that reach far enough, in the order of
// roadcast.Sources, and why others are missing.
func (e *Engine) forecasts(ctx context.Context, x roadSite, now, hour time.Time, run *time.Time) ([]forecast, map[string]string, error) {
	missing := map[string]string{}
	by := map[string]forecast{}
	in := roadcast.Input{Now: hour}
	problem, err := e.publicWeather(ctx, x, now, &in, run)
	if err != nil {
		return nil, nil, err
	}
	if problem != "" {
		missing[roadcast.Public] = problem
	} else {
		by[roadcast.Public] = forecast{source: roadcast.Public, run: *run, hours: in.Weather}
	}
	others, err := e.db.ForecastsFor(ctx, x.Cell, x.ID)
	if err != nil {
		return nil, nil, err
	}
	reaches := func(w []roadcast.Weather, ahead time.Duration) bool {
		return len(w) > 0 && !w[0].Time.After(hour.Add(time.Hour)) && !w[len(w)-1].Time.Before(hour.Add(ahead))
	}
	for _, s := range []string{roadcast.NWS, roadcast.Own, roadcast.Airport} {
		o, ok := others[s]
		if s == roadcast.NWS { // it is kept for a week, for the water of fields
			o.Weather = o.Weather[:min(len(o.Weather), nearHours)]
		}
		f := forecast{source: s, place: o.Place, hours: o.Weather}
		if o.Issued != nil {
			f.run = *o.Issued
		}
		ahead := roadcast.Ahead
		if s == roadcast.Airport {
			ahead = 3 * time.Hour // the one below goes on after its end
		}
		if !reaches(o.Weather, ahead) {
			switch {
			case o.Problem != "":
				missing[s] = o.Problem
			case s == roadcast.Own:
				missing[s] = "nobody sent one for the next 24 hours"
			case e.Feeds == nil:
				missing[s] = "this server does not use it"
			case ok:
				missing[s] = "its forecast has run out"
			default:
				missing[s] = "it is on its way"
			}
			continue
		}
		if s == roadcast.Airport {
			base, ok := by[roadcast.Public]
			if !ok {
				if base, ok = by[roadcast.NWS]; !ok {
					missing[s] = "it says nothing about temperatures, and there is no other forecast to take them from"
					continue
				}
			}
			f.hours = roadcast.Overlay(base.hours, f.hours)
		}
		by[s] = f
	}
	var out []forecast
	for _, s := range roadcast.Sources {
		if f, ok := by[s]; ok {
			out = append(out, f)
		}
	}
	return out, missing, nil
}

// chooseForecast says which of the forecasts there are is to be used, and what
// to tell if it is not the one that was asked for.
func (e *Engine) chooseForecast(ctx context.Context, x roadSite, now time.Time, have []string, missing map[string]string) (use, problem string, err error) {
	if x.setup.Weather == roadcast.Station {
		return roadcast.Station, "", nil
	}
	wanted := x.setup.Weather
	for _, s := range have {
		if s == wanted {
			return s, "", nil
		}
	}
	if len(have) == 0 {
		if wanted == "" {
			wanted = roadcast.Public
			if missing[wanted] == geomet.ErrOutside.Error() && missing[roadcast.NWS] != feeds.ErrNoForecast.Error() {
				wanted = roadcast.NWS
			}
		}
		if missing[wanted] == "" { // there is one, but the station's own readings are missing
			return roadcast.Station, "", nil
		}
		return roadcast.Station, forecaster[wanted] + ": " + missing[wanted], nil
	}
	var days []roadcast.Day
	if len(have) > 1 {
		if days, err = e.db.RoadScoreDays(ctx, x.ID, now.AddDate(0, 0, -forecastSpan), bestLeads); err != nil {
			return "", "", err
		}
	}
	use = roadcast.Best(x.Source, have, days)
	if wanted != "" {
		problem = forecaster[wanted] + ": " + missing[wanted]
	}
	return use, problem, nil
}
