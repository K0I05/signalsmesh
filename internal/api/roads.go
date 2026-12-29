package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/feeds"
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
	type credit struct {
		Text string `json:"text"`
		URL  string `json:"url"`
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
		Used           string               `json:"used,omitempty"` // the source that alarms go by
		Credits        map[string]credit    `json:"credits"`        // by source
	}{Credits: map[string]credit{}, Forecasts: []store.RoadForecast{}, Measured: []seen{}, Scores: []store.RoadScoreSum{}, ScoreDays: roadScoreSpan}
	x, err := s.db.RoadStation(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, out)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	out.Setup, out.Problem, out.WeatherProblem, out.Used = x.Setup, x.Problem, x.WeatherProblem, x.Source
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
	for _, f := range out.Forecasts {
		switch f.Source {
		case roadcast.Public, roadcast.Airport: // an airport's is on top of another
			out.Credits[roadcast.Public] = credit{geomet.Credit, geomet.CreditURL}
		}
		for _, o := range feeds.Forecasters {
			if o.ID == f.Source {
				out.Credits[o.ID] = credit{o.Credit, o.CreditURL}
			}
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

const (
	ownForecastHours = 400
	ownForecastDays  = 15
)

// setWeatherForecast takes a weather forecast that somebody else made for a
// station, such as one that is paid for. The road forecast then compares and
// uses it like those that the server gets itself.
func (s *Server) setWeatherForecast(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	var in struct {
		Issued *time.Time `json:"issued"`
		Name   string     `json:"name"` // who made it
		Hours  []struct {
			Time     time.Time `json:"time"`
			Air      *float64  `json:"air"`
			Dew      *float64  `json:"dew"`
			Humidity *float64  `json:"humidity"` // instead of dew, %
			Wind     *float64  `json:"wind"`
			Cloud    *float64  `json:"cloud"` // %
			Precip   *float64  `json:"precip"`
			Snow     *float64  `json:"snow"` // share of precip, %
		} `json:"hours"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.now().UTC()
	bad := func(msg string) { writeError(w, http.StatusBadRequest, msg) }
	if in.Issued == nil {
		in.Issued = &now
	}
	if in.Issued.After(now.Add(10 * time.Minute)) {
		bad("issued is in the future")
		return
	}
	if len(in.Name) > 100 {
		bad("name has at most 100 characters")
		return
	}
	if len(in.Hours) < 2 || len(in.Hours) > ownForecastHours {
		bad(fmt.Sprintf("hours has 2 to %d entries", ownForecastHours))
		return
	}
	within := func(v *float64, low, high float64) bool { return v == nil || *v >= low && *v <= high }
	hours := make([]roadcast.Weather, len(in.Hours))
	for i, h := range in.Hours {
		where := fmt.Sprintf("hours[%d]: ", i)
		switch {
		case i > 0 && (!h.Time.After(in.Hours[i-1].Time) || h.Time.Sub(in.Hours[i-1].Time) > 6*time.Hour):
			bad(where + "times go up, by 6 hours at most")
			return
		case h.Time.Before(now.AddDate(0, 0, -2)) || h.Time.After(now.AddDate(0, 0, ownForecastDays)):
			bad(where + "time is too far away")
			return
		case h.Air == nil || h.Dew == nil && h.Humidity == nil || h.Wind == nil:
			bad(where + "air, wind and either dew or humidity are needed")
			return
		case !within(h.Air, -70, 60) || !within(h.Dew, -90, 40) || !within(h.Humidity, 1, 100) || !within(h.Wind, 0, 90) || !within(h.Cloud, 0, 100) || !within(h.Precip, 0, 300) || !within(h.Snow, 0, 100):
			bad(where + "a value cannot be: air and dew are in °C, wind in m/s, precip in mm/h, humidity, cloud and snow in %")
			return
		}
		x := roadcast.Weather{Time: h.Time.UTC(), Air: *h.Air, Wind: *h.Wind, Cloud: 0.5}
		if h.Dew != nil {
			x.Dew = min(*h.Dew, x.Air)
		} else {
			x.Dew = roadcast.DewPoint(x.Air, *h.Humidity)
		}
		if h.Cloud != nil {
			x.Cloud = *h.Cloud / 100
		}
		if h.Precip != nil {
			x.Precip = *h.Precip
		}
		if h.Snow != nil && x.Precip > 0 {
			share := *h.Snow / 100
			x.Snow = &share
		}
		hours[i] = x
	}
	if err := s.db.SetForecastPoint(r.Context(), store.ForecastPoint{Source: roadcast.Own, Cell: d.ID, Due: now, Issued: in.Issued, Place: in.Name, Weather: hours}, false); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
