// Package geomet reads the public weather forecast of Environment and
// Climate Change Canada, from its GeoMet service: the HRDPS model, which
// covers Canada and the north of the United States with a grid of 2.5 km, for
// 48 hours, four times a day.
//
// The data is free under the Data Server End-use Licence, which asks to name
// the source; see Credit. What is asked for is a small box of the map and
// nothing about who asks.
package geomet

import (
	"context"
	"encoding/xml"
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

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

const (
	// DefaultURL is the service.
	DefaultURL = "https://geo.weather.gc.ca/geomet"
	// Credit is what the licence asks to show.
	Credit = "Contains information licenced under the Data Server End-use Licence of Environment and Climate Change Canada"
	// CreditURL is where that licence is.
	CreditURL = "https://eccc-msc.github.io/open-data/licence/readme_en"

	agent    = "road-weather-client/1.0"
	atOnce   = 4    // requests
	stepLon  = 0.03 // degrees between points, about that of the model
	stepLat  = 0.0225
	lastHour = 48
)

// ErrOutside is the reason that there is no forecast for a place.
var ErrOutside = errors.New("the public forecast does not cover this place")

// layers of the model and what they hold. Those that add up do so from the
// start of the run.
var layers = []string{
	"TT",   // air temperature, °C
	"TD",   // dew point, °C
	"WSPD", // wind 10 m up, m/s
	"NT",   // clouds, %
	"N4",   // sunlight, J/m2, adds up
	"AD",   // heat from the sky, J/m2, adds up
	"PR",   // rain and snow, mm of water, adds up
	"SN",   // snow, mm of water, adds up
}

// Client asks the service.
type Client struct {
	HTTP *http.Client
	URL  string // DefaultURL if empty
}

// Point is a place in degrees.
type Point struct{ Lat, Lon float64 }

// Snap returns the point of a fixed grid next to a place, so that stations
// close to each other share a forecast. It has a name to store it by.
func Snap(lat, lon float64) (Point, string) {
	p := Point{Lat: math.Round(lat/stepLat) * stepLat, Lon: math.Round(lon/stepLon) * stepLon}
	return p, fmt.Sprintf("%.4f,%.4f", p.Lat, p.Lon)
}

// Groups divides points into those that one box covers, of at most 2 degrees.
func Groups(points []Point) [][]Point {
	by := map[[2]int][]Point{}
	for _, p := range points {
		k := [2]int{int(math.Floor(p.Lat / 2)), int(math.Floor(p.Lon / 2))}
		by[k] = append(by[k], p)
	}
	keys := make([][2]int, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b [2]int) int { return slices.Compare(a[:], b[:]) })
	out := make([][]Point, len(keys))
	for i, k := range keys {
		out[i] = by[k]
	}
	return out
}

// Latest returns when the newest run began.
func (c *Client) Latest(ctx context.Context) (time.Time, error) {
	b, _, err := c.get(ctx, url.Values{"SERVICE": {"WMS"}, "VERSION": {"1.3.0"}, "REQUEST": {"GetCapabilities"}, "LAYER": {layer("TT")}}, 4<<20)
	if err != nil {
		return time.Time{}, err
	}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	for {
		t, err := d.Token()
		if err != nil {
			return time.Time{}, errors.New("the forecast service does not say which forecast is the newest")
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "Dimension" {
			continue
		}
		name, newest := "", ""
		for _, a := range e.Attr {
			switch a.Name.Local {
			case "name":
				name = a.Value
			case "default":
				newest = a.Value
			}
		}
		if at, err := time.Parse(time.RFC3339, newest); name == "reference_time" && err == nil {
			return at.UTC(), nil
		}
	}
}

func layer(name string) string { return "HRDPS.CONTINENTAL_" + name }

// hoursFor lists the hours of a run to ask for, given how far it is: every
// hour for the first half of a day and every second one after, up to a day
// and a half ahead, so that it lasts until the next run and a bit longer.
func hoursFor(run, now time.Time) []int {
	first := max(1, int(math.Floor(now.Sub(run).Hours()))-1)
	var out []int
	for h := first; h <= min(first+37, lastHour); h++ {
		if h <= first+13 || (h-first-13)%2 == 0 {
			out = append(out, h)
		}
	}
	return out
}

// Requests is how many requests Fetch makes.
func Requests(run, now time.Time) int { return len(hoursFor(run, now)) * len(layers) }

// Fetch returns the weather at some points, close to each other, as a run
// has it from now on.
func (c *Client) Fetch(ctx context.Context, points []Point, run, now time.Time) ([][]roadcast.Weather, error) {
	hours := hoursFor(run, now)
	if len(points) == 0 || len(hours) < 2 {
		return nil, errors.New("this forecast is too old")
	}
	box := around(points)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	values := make([][][]float64, len(hours)) // by hour, layer and point
	free := make(chan struct{}, atOnce)
	var wg sync.WaitGroup
	for i, h := range hours {
		values[i] = make([][]float64, len(layers))
		for j, name := range layers {
			free <- struct{}{}
			if ctx.Err() != nil {
				<-free
				break
			}
			wg.Go(func() {
				defer func() { <-free }()
				g, err := c.grid(ctx, name, box, run, run.Add(time.Duration(h)*time.Hour))
				if err != nil {
					cancel(err)
					return
				}
				at := make([]float64, len(points))
				for k, p := range points {
					at[k] = g.at(p)
				}
				values[i][j] = at
			})
		}
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	out := make([][]roadcast.Weather, len(points))
	for k := range points {
		out[k] = weather(run, hours, func(hour, layer int) float64 { return values[hour][layer][k] })
	}
	return out, nil
}

// weather turns the values of the layers at one point into what a road
// forecast takes. It is nil where there are none.
func weather(run time.Time, hours []int, value func(hour, layer int) float64) []roadcast.Weather {
	const air, dew, wind, cloud, sun, sky, all, snow = 0, 1, 2, 3, 4, 5, 6, 7
	for i := range hours {
		for j := range layers {
			if v := value(i, j); math.IsNaN(v) || math.Abs(v) > 1e9 || j < 2 && math.Abs(v) > 100 {
				return nil
			}
		}
	}
	// mean is what came per second between two hours, from their sums.
	mean := func(layer, i int) float64 {
		i = min(max(i, 1), len(hours)-1)
		return max(value(i, layer)-value(i-1, layer), 0) / (float64(hours[i]-hours[i-1]) * 3600)
	}
	out := make([]roadcast.Weather, len(hours))
	for i, h := range hours {
		// The heat at an hour is that of the time around it.
		around := func(layer int) *float64 {
			v := (mean(layer, i) + mean(layer, i+1)) / 2
			if i == 0 {
				v = mean(layer, 1)
			}
			return &v
		}
		w := roadcast.Weather{Time: run.Add(time.Duration(h) * time.Hour), Air: value(i, air), Wind: max(value(i, wind), 0),
			Cloud: min(max(value(i, cloud)/100, 0), 1), Solar: around(sun), Longwave: around(sky), Precip: mean(all, i) * 3600}
		w.Dew = min(value(i, dew), w.Air)
		if w.Precip > 0.005 {
			share := min(mean(snow, i)*3600/w.Precip, 1)
			w.Snow = &share
		} else {
			w.Precip = 0
		}
		out[i] = w
	}
	return out
}

type box struct{ west, south, east, north float64 }

func around(points []Point) box {
	b := box{points[0].Lon, points[0].Lat, points[0].Lon, points[0].Lat}
	for _, p := range points {
		b.west, b.east = min(b.west, p.Lon), max(b.east, p.Lon)
		b.south, b.north = min(b.south, p.Lat), max(b.north, p.Lat)
	}
	const more = 2
	return box{b.west - more*stepLon, b.south - more*stepLat, b.east + more*stepLon, b.north + more*stepLat}
}

func (c *Client) grid(ctx context.Context, name string, b box, run, at time.Time) (*grid, error) {
	q := url.Values{"SERVICE": {"WCS"}, "VERSION": {"2.0.1"}, "REQUEST": {"GetCoverage"}, "COVERAGEID": {layer(name)},
		"SUBSETTINGCRS": {"EPSG:4326"}, "OUTPUTCRS": {"EPSG:4326"}, "FORMAT": {"image/tiff"},
		"SUBSET":     {fmt.Sprintf("x(%.4f,%.4f)", b.west, b.east), fmt.Sprintf("y(%.4f,%.4f)", b.south, b.north)},
		"RESOLUTION": {fmt.Sprintf("x(%g)", stepLon), fmt.Sprintf("y(%g)", stepLat)},
		"TIME":       {at.UTC().Format(time.RFC3339)}, "DIM_REFERENCE_TIME": {run.UTC().Format(time.RFC3339)}}
	body, kind, err := c.get(ctx, q, 1<<20)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(kind, "image/tiff") {
		text := string(body)
		if strings.Contains(text, "ExtentError") || strings.Contains(text, "outside") || strings.Contains(text, "out of range") {
			return nil, ErrOutside
		}
		return nil, errors.New("the forecast service has no answer for this forecast right now")
	}
	return parseTIFF(body)
}

// get asks once more after a hiccup.
func (c *Client) get(ctx context.Context, q url.Values, most int64) (body []byte, kind string, err error) {
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(time.Duration(try) * 2 * time.Second):
			}
		}
		var again bool
		if body, kind, again, err = c.once(ctx, q, most); err == nil || !again || ctx.Err() != nil {
			return body, kind, err
		}
	}
	return nil, "", err
}

func (c *Client) once(ctx context.Context, q url.Values, most int64) (body []byte, kind string, again bool, err error) {
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	mark := "?"
	if strings.Contains(base, "?") {
		mark = "&"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+mark+q.Encode(), nil)
	if err != nil {
		return nil, "", false, err
	}
	r.Header.Set("User-Agent", agent)
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return nil, "", true, fmt.Errorf("the forecast service cannot be reached: %w", short(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", resp.StatusCode >= 500, fmt.Errorf("the forecast service answers with status %d", resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, "", true, fmt.Errorf("the forecast service broke off: %w", short(err))
	}
	if int64(len(body)) > most {
		return nil, "", false, errors.New("the forecast service sends more than expected")
	}
	return body, resp.Header.Get("Content-Type"), false, nil
}

// short leaves the long address out of an error.
func short(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
