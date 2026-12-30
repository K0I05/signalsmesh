package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// Outlook is the weather that somebody forecasts for a place.
type Outlook struct {
	Issued time.Time
	Place  string // whose it is, if not of the place itself
	Hours  []roadcast.Weather
}

// Forecaster is a source of weather forecasts.
type Forecaster struct {
	ID        string // as roadcast.Setup.Weather has it
	Credit    string
	CreditURL string
	Every     time.Duration // between two looks for a newer one
	ask       func(ctx context.Context, c *Client, lat, lon float64) (Outlook, error)
}

// Forecasters are all there are besides Environment Canada, which package
// geomet reads.
var Forecasters = []*Forecaster{
	{ID: roadcast.NWS, Credit: "National Weather Service", CreditURL: "https://www.weather.gov/disclaimer", Every: time.Hour,
		ask: func(ctx context.Context, c *Client, lat, lon float64) (Outlook, error) {
			return c.gridForecast(ctx, lat, lon)
		}},
	{ID: roadcast.Airport, Credit: "Aviation Weather Center, National Weather Service", CreditURL: "https://aviationweather.gov/data/api/", Every: time.Hour,
		ask: func(ctx context.Context, c *Client, lat, lon float64) (Outlook, error) {
			return c.airportForecast(ctx, lat, lon)
		}},
}

// ErrNoForecast is that a source does not cover a place.
var ErrNoForecast = errors.New("it has no forecast for this place")

// Forecast asks a source for the weather at a place.
func (c *Client) Forecast(ctx context.Context, f *Forecaster, lat, lon float64) (Outlook, error) {
	return f.ask(ctx, c, lat, lon)
}

// outlookHours is how far ahead forecasts are kept: as far as they go, which
// is about a week, for the water that fields will need.
const outlookHours = 8 * 24

// ---- National Weather Service ----

// span is a value of their grid and when it holds.
type span[T any] struct {
	from, to time.Time
	value    T
}

type series[T any] struct {
	Values []struct {
		Valid string `json:"validTime"`
		Value T      `json:"value"`
	} `json:"values"`
}

func (s series[T]) spans() []span[T] {
	var out []span[T]
	for _, v := range s.Values {
		start, long, _ := strings.Cut(v.Valid, "/")
		from, err := time.Parse(time.RFC3339, start)
		if d := duration(long); err == nil && d > 0 {
			out = append(out, span[T]{from.UTC(), from.UTC().Add(d), v.Value})
		}
	}
	return out
}

func at[T any](list []span[T], t time.Time) (span[T], bool) {
	for _, s := range list {
		if !t.Before(s.from) && t.Before(s.to) {
			return s, true
		}
	}
	return span[T]{}, false
}

// duration reads P1DT6H and the like.
func duration(s string) time.Duration {
	days, hours, _ := strings.Cut(strings.TrimPrefix(s, "P"), "T")
	d, _ := strconv.Atoi(strings.TrimSuffix(days, "D"))
	h, _ := time.ParseDuration(strings.ToLower(hours))
	return time.Duration(d)*24*time.Hour + h
}

type sky struct {
	Weather *string `json:"weather"`
}

// gridForecast is the forecast of the local office, which people look over.
func (c *Client) gridForecast(ctx context.Context, lat, lon float64) (Outlook, error) {
	// Which part of the grid a place is in seldom changes.
	where, err := c.kept(ctx, fmt.Sprintf("grid %.4f,%.4f", lat, lon), func(ctx context.Context) ([]Station, error) {
		var in struct {
			Properties struct {
				Grid string `json:"forecastGridData"`
			} `json:"properties"`
		}
		_, err := c.getJSON(ctx, fmt.Sprintf("https://api.weather.gov/points/%.4f,%.4f", lat, lon), 1<<20, &in)
		return []Station{{ID: in.Properties.Grid}}, err
	})
	if err != nil {
		return Outlook{}, err
	}
	if !strings.HasPrefix(where[0].ID, "https://api.weather.gov/gridpoints/") {
		return Outlook{}, ErrNoForecast
	}
	var in struct {
		Properties struct {
			Updated time.Time        `json:"updateTime"`
			Temp    series[*float64] `json:"temperature"`
			Dew     series[*float64] `json:"dewpoint"`
			Wind    series[*float64] `json:"windSpeed"` // km/h
			Cloud   series[*float64] `json:"skyCover"`
			Water   series[*float64] `json:"quantitativePrecipitation"` // mm in the span
			Snow    series[*float64] `json:"snowfallAmount"`            // mm deep
			Weather series[[]sky]    `json:"weather"`
		} `json:"properties"`
	}
	if found, err := c.getJSON(ctx, where[0].ID, 16<<20, &in); err != nil {
		return Outlook{}, err
	} else if !found {
		return Outlook{}, ErrNoForecast
	}
	p := in.Properties
	temp, dew, wind, cloud, water, snow, weather := p.Temp.spans(), p.Dew.spans(), p.Wind.spans(), p.Cloud.spans(), p.Water.spans(), p.Snow.spans(), p.Weather.spans()
	falls := func(t time.Time) bool {
		s, _ := at(weather, t)
		for _, w := range s.value {
			if w.Weather != nil && *w.Weather != "" && !strings.Contains(*w.Weather, "fog") {
				return true
			}
		}
		return false
	}
	out := Outlook{Issued: p.Updated.UTC()}
	first := c.now().UTC().Truncate(time.Hour).Add(-time.Hour)
	for i := range outlookHours + 2 {
		t := first.Add(time.Duration(i) * time.Hour)
		a, ok1 := at(temp, t)
		d, ok2 := at(dew, t)
		if !ok1 || !ok2 || a.value == nil || d.value == nil {
			if len(out.Hours) == 0 {
				continue // it may begin a bit later
			}
			break
		}
		w := roadcast.Weather{Time: t, Air: *a.value, Dew: min(*d.value, *a.value), Wind: 2, Cloud: 0.5}
		if s, ok := at(wind, t); ok && s.value != nil {
			w.Wind = max(*s.value*kmh, 0)
		}
		if s, ok := at(cloud, t); ok && s.value != nil {
			w.Cloud = min(max(*s.value/100, 0), 1)
		}
		// Amounts are for some hours together. They fall in those hours that
		// the forecast has rain or snow in.
		if s, ok := at(water, t); ok && s.value != nil && *s.value > 0 {
			hours, wet := 0, 0
			for u := s.from; u.Before(s.to); u = u.Add(time.Hour) {
				hours++
				if falls(u) {
					wet++
				}
			}
			switch {
			case wet == 0:
				w.Precip = *s.value / float64(hours)
			case falls(t):
				w.Precip = *s.value / float64(wet)
			}
			if w.Precip < 0.005 {
				w.Precip = 0
			}
			if w.Precip > 0 {
				share := 0.0
				if deep, ok := at(snow, t); ok && deep.value != nil {
					share = min(*deep.value/10 / *s.value, 1) // fresh snow is about ten times as deep as its water
				}
				w.Snow = &share
			}
		}
		out.Hours = append(out.Hours, w)
	}
	if len(out.Hours) < 2 {
		return Outlook{}, errors.New("its forecast is empty now")
	}
	return out, nil
}

// ---- airports ----

// taf is the forecast for an airport, in periods. A period without a change
// or with FM says all; the others say what is different.
type taf struct {
	Name   string    `json:"name"`
	Lat    float64   `json:"lat"`
	Lon    float64   `json:"lon"`
	Issued time.Time `json:"issueTime"`
	Parts  []struct {
		From    int64           `json:"timeFrom"`
		To      int64           `json:"timeTo"`
		By      *int64          `json:"timeBec"`
		Change  *string         `json:"fcstChange"`
		Speed   *float64        `json:"wspd"` // knots
		Visible json.RawMessage `json:"visib"`
		Up      *float64        `json:"vertVis"`
		Weather *string         `json:"wxString"`
		Clouds  []struct {
			Cover string `json:"cover"`
		} `json:"clouds"`
	} `json:"fcsts"`
}

// airportNear is how far away an airport may be, in km.
const airportNear = 50.0

// airportForecast is that of the nearest airport that has one. It says
// nothing about temperatures, so its hours have only wind, clouds and
// precipitation; see roadcast.Overlay.
func (c *Client) airportForecast(ctx context.Context, lat, lon float64) (Outlook, error) {
	dLat := airportNear / 111
	dLon := dLat / max(math.Cos(lat*math.Pi/180), 0.1)
	var in []taf
	if _, err := c.getJSON(ctx, fmt.Sprintf("https://aviationweather.gov/api/data/taf?format=json&bbox=%.3f,%.3f,%.3f,%.3f", lat-dLat, lon-dLon, lat+dLat, lon+dLon), 8<<20, &in); err != nil {
		return Outlook{}, err
	}
	var best *taf
	near := airportNear
	for i, x := range in {
		if d := math.Hypot((x.Lat-lat)*111, (x.Lon-lon)*111*math.Cos(lat*math.Pi/180)); d <= near && len(x.Parts) > 0 {
			best, near = &in[i], d
		}
	}
	if best == nil {
		return Outlook{}, ErrNoForecast
	}
	out := Outlook{Issued: best.Issued.UTC(), Place: best.Name, Hours: best.hours()}
	if len(out.Hours) == 0 {
		return Outlook{}, errors.New("its forecast is empty now")
	}
	return out, nil
}

func (f *taf) hours() []roadcast.Weather {
	begin, end := f.Parts[0].From, f.Parts[0].To
	for _, p := range f.Parts {
		begin, end = min(begin, p.From), max(end, p.To)
	}
	var out []roadcast.Weather
	for t := begin; t <= end && len(out) < 48; t += 3600 {
		w := roadcast.Weather{Time: time.Unix(t, 0).UTC(), Wind: 2, Cloud: 0.5}
		sometimes := 0.0
		for _, p := range f.Parts {
			change := ""
			if p.Change != nil {
				change = *p.Change
			}
			if t < p.From {
				continue
			}
			rain, share, said := falling(p.Weather)
			switch change {
			case "", "FM":
				if t >= p.To && p.To != end {
					continue
				}
				w = roadcast.Weather{Time: w.Time, Wind: 2}
			case "BECMG":
				if p.By != nil && t < *p.By {
					continue
				}
			default: // for a while, or perhaps
				if t < p.To && rain > 0 {
					sometimes = rain * 0.4
					if w.Precip == 0 {
						w.Snow = &share
					}
				}
				continue
			}
			if p.Speed != nil {
				w.Wind = *p.Speed * knot
			}
			if said {
				w.Precip, w.Snow = rain, nil
				if rain > 0 {
					w.Snow = &share
				}
			}
			if p.Up != nil {
				w.Cloud = 1
			}
			for i, l := range p.Clouds {
				if i == 0 {
					w.Cloud = 0
				}
				w.Cloud = max(w.Cloud, map[string]float64{"FEW": 0.2, "SCT": 0.45, "BKN": 0.75, "OVC": 1, "OVX": 1}[l.Cover])
			}
		}
		w.Precip = max(w.Precip, sometimes)
		out = append(out, w)
	}
	return out
}

// falling turns words such as -SN into mm of water in an hour, as is usual
// for them, and the share of snow. said is false when there are no words.
func falling(words *string) (rate, snow float64, said bool) {
	if words == nil {
		return 0, 0, false
	}
	for _, w := range strings.Fields(*words) {
		if strings.HasPrefix(w, "VC") { // near the airport
			continue
		}
		strong := 1
		if rest, ok := strings.CutPrefix(w, "-"); ok {
			w, strong = rest, 0
		} else if rest, ok := strings.CutPrefix(w, "+"); ok {
			w, strong = rest, 2
		}
		var r, s float64
		switch {
		case strings.Contains(w, "SN"), strings.Contains(w, "SG"), strings.Contains(w, "PL"):
			r, s = [3]float64{0.4, 1.2, 2.5}[strong], 1
			if strings.Contains(w, "RA") {
				s = 0.5
			}
		case strings.Contains(w, "RA"), strings.Contains(w, "UP"):
			r = [3]float64{0.7, 2.5, 7}[strong]
		case strings.Contains(w, "DZ"):
			r = [3]float64{0.1, 0.3, 0.6}[strong]
		}
		if r > rate {
			rate, snow = r, s
		}
	}
	return rate, snow, true
}
