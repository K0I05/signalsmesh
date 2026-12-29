package feeds

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Tide gauges of the United States, on its coasts, islands and Great Lakes.
var tides = Source{
	ID: "tides", Name: "United States: tide gauges",
	About:  "Water level at about 300 gauges of NOAA on the coasts and the Great Lakes, every 6 minutes, some with wind, pressure and temperatures.",
	Every:  720,
	Credit: "NOAA Center for Operational Oceanographic Products and Services", CreditURL: "https://tidesandcurrents.noaa.gov/disclaimers.html",
	Requests: func(n int) int { return 6 * n }, Batch: 20,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		return c.kept(ctx, "tides", func(ctx context.Context) ([]Station, error) {
			var in struct {
				Stations []struct {
					ID    string  `json:"id"`
					Name  string  `json:"name"`
					State string  `json:"state"`
					Lat   float64 `json:"lat"`
					Lon   float64 `json:"lng"`
					Lakes bool    `json:"greatlakes"`
				} `json:"stations"`
			}
			_, err := c.getJSON(ctx, "https://api.tidesandcurrents.noaa.gov/mdapi/prod/webapi/stations.json?type=waterlevels", 16<<20, &in)
			var out []Station
			for _, x := range in.Stations {
				name := x.Name
				if x.State != "" {
					name += ", " + x.State
				}
				id := x.ID
				if x.Lakes {
					id += lake
				}
				out = append(out, Station{ID: id, Name: name, Lat: x.Lat, Lon: x.Lon, Kind: Tide})
			}
			return out, err
		})
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		return each(ctx, ids, c.tideGauge)
	},
}

// lake marks a gauge on the Great Lakes, which measures from another zero.
const lake = "@lake"

var tideProducts = []string{"water_level", "wind", "air_temperature", "water_temperature", "air_pressure"}

func (c *Client) tideGauge(ctx context.Context, id string) ([]Sample, error) {
	station, onLake := strings.CutSuffix(id, lake)
	var out []Sample
	for _, product := range tideProducts {
		key := station + " " + product
		if c.isQuiet(key) {
			continue
		}
		q := url.Values{"date": {"latest"}, "station": {station}, "product": {product}, "time_zone": {"gmt"}, "units": {"metric"}, "format": {"json"}}
		if product == "water_level" {
			// The tide tables of the coast count from the mean of the lower
			// low waters, those of the lakes from a zero of their own.
			q.Set("datum", map[bool]string{false: "MLLW", true: "IGLD"}[onLake])
		}
		var in struct {
			Data []struct {
				At    string `json:"t"`
				Value string `json:"v"`
				Speed string `json:"s"` // of the wind
				Dir   string `json:"d"`
				Gust  string `json:"g"`
			} `json:"data"`
		}
		if _, err := c.getJSON(ctx, "https://api.tidesandcurrents.noaa.gov/api/prod/datagetter?"+q.Encode(), 1<<20, &in); err != nil {
			return out, err
		}
		if len(in.Data) == 0 {
			// Most gauges lack some sensors. Do not ask for those all day.
			if product != "water_level" {
				c.beQuiet(key)
			}
			continue
		}
		x := in.Data[len(in.Data)-1]
		at, _ := time.Parse("2006-01-02 15:04", x.At)
		v := map[string]any{}
		switch product {
		case "wind":
			put(v, "wind_speed", parse(x.Speed), 1)
			put(v, "wind_gust", parse(x.Gust), 1)
			direction(v, parse(x.Dir))
		case "water_level":
			put(v, "water_level", parse(x.Value), 1)
			if !onLake {
				put(v, "water_level_predicted", c.tideTable(ctx, station, at), 1)
			}
		case "air_temperature":
			put(v, "temperature", parse(x.Value), 1)
		case "water_temperature":
			put(v, "water_temperature", parse(x.Value), 1)
		case "air_pressure":
			put(v, "pressure", parse(x.Value), 1)
		}
		out = append(out, Sample{product, at, v})
	}
	return out, nil
}

func parse(s string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return &f
}

// tideTable returns the water level that the tide tables foretell for a time.
// The difference to what is measured is what the weather does. Without a table
// there is no such value, and the gauge is still good.
func (c *Client) tideTable(ctx context.Context, station string, at time.Time) *float64 {
	key := station + " predictions"
	if at.IsZero() || c.isQuiet(key) {
		return nil
	}
	const minute = "20060102 15:04"
	q := url.Values{"begin_date": {at.Format(minute)}, "end_date": {at.Add(6 * time.Minute).Format(minute)}, "interval": {"6"}, "station": {station}, "product": {"predictions"},
		"datum": {"MLLW"}, "time_zone": {"gmt"}, "units": {"metric"}, "format": {"json"}}
	var in struct {
		Predictions []struct {
			Value string `json:"v"`
		} `json:"predictions"`
	}
	if _, err := c.getJSON(ctx, "https://api.tidesandcurrents.noaa.gov/api/prod/datagetter?"+q.Encode(), 1<<20, &in); err != nil {
		return nil
	}
	if len(in.Predictions) == 0 {
		c.beQuiet(key)
		return nil
	}
	return parse(in.Predictions[0].Value)
}

// quietFor is how long a sensor that a station lacks is not asked for.
const quietFor = 3 * time.Hour

func (c *Client) isQuiet(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now().Before(c.quiet[key])
}

func (c *Client) beQuiet(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.quiet == nil {
		c.quiet = map[string]time.Time{}
	}
	c.quiet[key] = c.now().Add(quietFor)
}
