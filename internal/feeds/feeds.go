// Package feeds reads weather, road, air and water stations that others run and
// publish: those of airports, of the weather services of Canada and the United
// States, of road departments, buoys, tide and river gauges. Each source has its
// own way to say the same things; here they all end up as the same streams and
// units as those of our own stations.
//
// The sources are public and ask for no key. What is asked for is an area of
// the map or the name of a station, and nothing about who asks.
package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	agent = "station-feed-client/1.0"
	// Most is how many stations one search returns.
	Most = 500
	// MostBox is how many degrees a search area may be wide or high.
	MostBox = 12.0
	// ahead is how far a reading's time may lie in the future. Some stations
	// send dates that are years off.
	ahead  = 10 * time.Minute
	atOnce = 4 // requests to one source
)

// Kinds of stations, as the label kind of the devices they become.
const (
	Weather = "weather-station"
	Road    = "road-weather"
	Tide    = "tide-gauge"
	Sea     = "met-ocean"
	Air     = "air-quality"
	Water   = "water-quality"
	River   = "river-gauge" // only level and flow
)

// Station is one that can become a device.
type Station struct {
	ID    string  `json:"id"` // within its source
	Name  string  `json:"name"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Kind  string  `json:"kind"`
	Owner string  `json:"owner,omitempty"` // who runs it, if not the source itself
}

// Sample is what a station measured at one time. A station whose sensors
// report on their own has one for each part.
type Sample struct {
	Part   string
	At     time.Time
	Values map[string]any
}

// Reading is the newest of a station, or why there is none.
type Reading struct {
	Samples []Sample
	Err     error
}

// Box is an area of the map.
type Box struct{ South, West, North, East float64 }

// Has reports whether a place lies in it.
func (b Box) Has(lat, lon float64) bool {
	return lat >= b.South && lat <= b.North && lon >= b.West && lon <= b.East
}

// Check says what is wrong with a search area, if anything.
func (b Box) Check() error {
	for _, v := range []float64{b.South, b.West, b.North, b.East} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("the area needs four numbers: south, west, north, east")
		}
	}
	if b.South < -90 || b.North > 90 || b.West < -180 || b.East > 180 || b.South >= b.North || b.West >= b.East {
		return errors.New("the area needs south, west, north and east in degrees, in this order")
	}
	if b.North-b.South > MostBox || b.East-b.West > MostBox {
		return fmt.Errorf("the area is too large: zoom in to %.0f degrees or less", MostBox)
	}
	return nil
}

// Source is one that stations can come from.
type Source struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	About     string `json:"about"`
	Every     int    `json:"every"` // seconds between two looks at a station
	Credit    string `json:"credit"`
	CreditURL string `json:"creditUrl"`

	// Requests is how many requests one look at n stations makes.
	Requests func(n int) int `json:"-"`
	// Canada is set for the Canadian weather service, whose requests count
	// with those for forecasts and radar.
	Canada bool `json:"-"`

	// find returns the stations in an area.
	find func(ctx context.Context, c *Client, b Box) ([]Station, error)
	// read looks at some stations. An error is that of the whole source.
	read func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error)
	// Batch is how many stations read takes at once.
	Batch int `json:"-"`
}

// Sources are all there are, in the order to show them.
var Sources = []*Source{&airports, &canada, &us, &usRoads, &buoys, &tidesCanada, &tides, &air, &rivers}

// Get returns a source by its ID, or nil.
func Get(id string) *Source {
	i := slices.IndexFunc(Sources, func(s *Source) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return Sources[i]
}

// ErrNone is that a station has no current reading.
var ErrNone = errors.New("the source has no current reading of this station")

// Client asks the sources.
type Client struct {
	HTTP *http.Client
	Now  func() time.Time // nil for the clock

	mu     sync.Mutex
	lists  map[string]list
	quiet  map[string]time.Time // station and sensor that had nothing, until when not to ask
	tables map[string][]level   // tide tables of the next two days
	asked  []time.Time          // when single tide gauges were asked for
}

type list struct {
	at       time.Time
	stations []Station
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Find returns the stations of a source in an area, by name, and whether
// there are more than it returns.
func (c *Client) Find(ctx context.Context, s *Source, b Box) ([]Station, bool, error) {
	if err := b.Check(); err != nil {
		return nil, false, err
	}
	all, err := s.find(ctx, c, b)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	out := make([]Station, 0, len(all))
	for _, x := range all {
		x.Name = strings.Join(strings.Fields(x.Name), " ")
		if x.Name == "" {
			x.Name = x.ID
		}
		if x.ID != "" && !seen[x.ID] && b.Has(x.Lat, x.Lon) {
			seen[x.ID] = true
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Station) int { return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID) })
	if len(out) > Most {
		return out[:Most], true, nil
	}
	return out, false, nil
}

// Read looks at some stations of a source, at most its Batch. Every one of
// them is in the result unless the source as a whole fails.
func (c *Client) Read(ctx context.Context, s *Source, ids []string) (map[string]Reading, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	got, err := s.read(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	latest := c.now().Add(ahead)
	out := make(map[string]Reading, len(ids))
	for _, id := range ids {
		r := got[id]
		r.Samples = slices.DeleteFunc(r.Samples, func(x Sample) bool { return len(x.Values) == 0 || x.At.IsZero() || x.At.After(latest) })
		if len(r.Samples) == 0 && r.Err == nil {
			r.Err = ErrNone
		}
		out[id] = r
	}
	return out, nil
}

// kept returns a list that seldom changes, and reads it once a day.
func (c *Client) kept(ctx context.Context, key string, read func(context.Context) ([]Station, error)) ([]Station, error) {
	now := c.now()
	c.mu.Lock()
	l, ok := c.lists[key]
	c.mu.Unlock()
	if ok && now.Sub(l.at) < 24*time.Hour {
		return l.stations, nil
	}
	got, err := read(ctx)
	if err != nil {
		if ok {
			return l.stations, nil // an old list is better than none
		}
		return nil, err
	}
	c.mu.Lock()
	if c.lists == nil {
		c.lists = map[string]list{}
	}
	c.lists[key] = list{now, got}
	c.mu.Unlock()
	return got, nil
}

// each reads stations one by one, some at once. When all fail the same way
// for a reason that is not about the station, the source has failed.
func each(ctx context.Context, ids []string, read func(context.Context, string) ([]Sample, error)) (map[string]Reading, error) {
	out := make(map[string]Reading, len(ids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	down := 0
	var last error
	for _, id := range ids {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			samples, err := read(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			out[id] = Reading{samples, err}
			var f *failure
			if errors.As(err, &f) && f.source {
				down, last = down+1, err
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if down > 0 && down == len(ids) {
		return nil, last
	}
	return out, nil
}

// failure is a request that did not work.
type failure struct {
	msg    string
	source bool // the source is at fault, and not what was asked for
}

func (f *failure) Error() string { return f.msg }

// get asks for one address, and once more when the source stumbles. Nothing
// found is an empty body.
func (c *Client) get(ctx context.Context, address string, most int64) ([]byte, error) {
	body, again, err := c.once(ctx, address, most)
	if again {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		body, _, err = c.once(ctx, address, most)
	}
	return body, err
}

func (c *Client) once(ctx context.Context, address string, most int64) (body []byte, again bool, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, false, err
	}
	r.Header.Set("User-Agent", agent)
	resp, err := c.HTTP.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the long address
		}
		return nil, true, &failure{fmt.Sprintf("%s cannot be reached: %v", r.URL.Host, err), true}
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound:
		return nil, false, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, false, &failure{r.URL.Host + " asks to wait, because it got too many requests", true}
	case resp.StatusCode != http.StatusOK:
		return nil, resp.StatusCode >= 500, &failure{fmt.Sprintf("%s answers with status %d", r.URL.Host, resp.StatusCode), resp.StatusCode >= 500 || resp.StatusCode == http.StatusForbidden}
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, true, &failure{r.URL.Host + " broke off", true}
	}
	if int64(len(body)) > most {
		return nil, false, &failure{r.URL.Host + " sends more than expected", true}
	}
	return body, false, nil
}

// getJSON reads one answer into v. found is false when there was none.
func (c *Client) getJSON(ctx context.Context, address string, most int64, v any) (found bool, err error) {
	body, err := c.get(ctx, address, most)
	if err != nil || len(body) == 0 {
		return false, err
	}
	if err := json.Unmarshal(body, v); err != nil {
		u, _ := url.Parse(address)
		return false, &failure{u.Host + " sends something that is not understood", true}
	}
	return true, nil
}

// ---- units ----

const (
	knot = 1852.0 / 3600 // m/s
	kmh  = 1 / 3.6
	mile = 1609.344 // m
	foot = 0.3048
	inch = 25.4 // mm
)

// Units of the streams that stations have.
var Units = map[string]string{
	"temperature": "°C", "dewpoint": "°C", "humidity": "%", "pressure": "hPa", "pressure_sea_level": "hPa", "visibility": "m", "cloud_ceiling": "m",
	"wind_speed": "m/s", "wind_gust": "m/s", "wind_direction": "°", "precipitation_rate": "mm/h", "precipitation_1h": "mm", "precipitation_24h": "mm",
	"snow_depth": "cm", "solar_radiation": "W/m²", "water_level": "m", "water_level_predicted": "m", "water_temperature": "°C", "wave_height": "m", "wave_period": "s", "wave_direction": "°",
	"flow": "m³/s", "oxygen": "mg/L", "specific_conductance": "µS/cm", "turbidity": "FNU", "subsurface1.temperature": "°C",
	"pavement1.surface_temperature": "°C", "pavement2.surface_temperature": "°C", "pavement3.surface_temperature": "°C", "pavement4.surface_temperature": "°C",
	"pavement1.freeze_point": "°C", "pavement2.freeze_point": "°C", "pavement1.water_depth": "mm", "pavement2.water_depth": "mm",
}

// put adds a value, with at most three digits after the point.
func put(values map[string]any, stream string, v *float64, factor float64) {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return
	}
	values[stream] = round(*v * factor)
}

func putF(values map[string]any, stream string, v *float64) { // from °F
	if v != nil {
		c := (*v - 32) / 1.8
		values[stream] = math.Round(c*10) / 10
	}
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

// direction adds where the wind comes from. North is 0 here, and 360 in some
// reports.
func direction(values map[string]any, v *float64) {
	if v != nil && *v >= 0 && *v <= 360 {
		values["wind_direction"] = math.Mod(*v, 360)
	}
}
