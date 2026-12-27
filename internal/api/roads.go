package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	// roadForecastStream is the stream name that shares go by for the road
	// forecast of a station.
	roadForecastStream = "road_forecast"
	roadPast           = 12 * time.Hour // of readings beside a forecast
	roadScoreSpan      = 30             // days
)

// roadForecast returns the forecast of the road at a station, what was
// measured lately, and how earlier forecasts did.
func (s *Server) roadForecast(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, roadForecastStream)
	if !ok {
		return
	}
	ctx := r.Context()
	type seen struct {
		Time      time.Time `json:"time"`
		Road      *float64  `json:"road,omitempty"`
		Air       *float64  `json:"air,omitempty"`
		Grip      *float64  `json:"grip,omitempty"`
		Condition string    `json:"condition,omitempty"`
	}
	out := struct {
		Enabled        bool                 `json:"enabled"`
		Setup          json.RawMessage      `json:"setup,omitempty"`
		At             *time.Time           `json:"at,omitempty"` // the hour of the last forecast or try
		Problem        string               `json:"problem,omitempty"`
		WeatherProblem string               `json:"weatherProblem,omitempty"`
		Forecasts      []store.RoadForecast `json:"forecasts"`
		Measured       []seen               `json:"measured"`
		Scores         []store.RoadScoreSum `json:"scores"` // of the last ScoreDays
		ScoreDays      int                  `json:"scoreDays"`
		Credit         string               `json:"credit"`
		CreditURL      string               `json:"creditUrl"`
	}{Forecasts: []store.RoadForecast{}, Measured: []seen{}, Scores: []store.RoadScoreSum{}, ScoreDays: roadScoreSpan, Credit: geomet.Credit, CreditURL: geomet.CreditURL}
	x, err := s.db.RoadStation(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, out)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	out.Setup, out.Problem, out.WeatherProblem = x.Setup, x.Problem, x.WeatherProblem
	setup, err := roadcast.ParseSetup(x.Setup)
	if err != nil {
		out.Problem = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	if out.Enabled = setup.Enabled; !setup.Enabled {
		out.Problem, out.WeatherProblem = "", ""
		writeJSON(w, http.StatusOK, out)
		return
	}
	now := s.now()
	if x.Hour.Unix() > 0 {
		out.At = &x.Hour
	}
	all, err := s.db.RoadForecasts(ctx, d.ID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, f := range all {
		// An old one says nothing about the road ahead.
		if now.Sub(f.MadeAt) < 6*time.Hour && !f.MadeAt.Before(dec.DataFrom) {
			out.Forecasts = append(out.Forecasts, f)
		}
	}
	from := now.Add(-roadPast)
	if from.Before(dec.DataFrom) {
		from = dec.DataFrom
	}
	readings, _, err := s.db.RoadReadings(ctx, d.ID, setup, from, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, v := range readings {
		if v.Road != nil || v.Grip != nil {
			out.Measured = append(out.Measured, seen{v.Time, v.Road, v.Air, v.Grip, v.Condition})
		}
	}
	since := now.AddDate(0, 0, -roadScoreSpan)
	if since.Before(dec.DataFrom) {
		since = dec.DataFrom.AddDate(0, 0, 1) // they are summed by day
	}
	if out.Scores, err = s.db.RoadScores(ctx, d.ID, since); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
