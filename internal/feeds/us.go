package feeds

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The National Weather Service has its own stations and those of many others,
// which report through it.
var us = Source{
	ID: "us", Name: "United States: weather stations",
	About:  "Stations that report to the National Weather Service: airports (ASOS, AWOS), and those of states, parks and others. The search finds the ones around the middle of the map.",
	Every:  600,
	Credit: "National Weather Service", CreditURL: "https://www.weather.gov/disclaimer",
	Requests: func(n int) int { return n }, Batch: 40,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		var in struct {
			Features []struct {
				Geometry struct {
					Coordinates []float64 `json:"coordinates"`
				} `json:"geometry"`
				Properties struct {
					ID       string `json:"stationIdentifier"`
					Name     string `json:"name"`
					Provider string `json:"provider"`
				} `json:"properties"`
			} `json:"features"`
		}
		// Nothing is found where the service forecasts no weather, such as
		// at sea and abroad.
		_, err := c.getJSON(ctx, fmt.Sprintf("https://api.weather.gov/points/%.3f,%.3f/stations", (b.South+b.North)/2, (b.West+b.East)/2), 8<<20, &in)
		var out []Station
		for _, f := range in.Features {
			if len(f.Geometry.Coordinates) >= 2 {
				out = append(out, Station{ID: f.Properties.ID, Name: f.Properties.Name, Lon: f.Geometry.Coordinates[0], Lat: f.Geometry.Coordinates[1], Kind: Weather, Owner: f.Properties.Provider})
			}
		}
		return out, err
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		return each(ctx, ids, c.usStation)
	},
}

// amount is a value of the National Weather Service. Check is what its own
// check found: X, Q and B are not to be trusted.
type amount struct {
	Unit  string   `json:"unitCode"`
	Value *float64 `json:"value"`
	Check string   `json:"qualityControl"`
}

var usUnits = map[string]float64{"wmoUnit:degC": 1, "wmoUnit:km_h-1": kmh, "wmoUnit:m_s-1": 1, "wmoUnit:m": 1, "wmoUnit:mm": 1, "wmoUnit:percent": 1, "wmoUnit:Pa": 0.01, "wmoUnit:degree_(angle)": 1}

func (c *Client) usStation(ctx context.Context, id string) ([]Sample, error) {
	var in struct {
		Properties struct {
			At       time.Time `json:"timestamp"`
			Text     string    `json:"textDescription"`
			Temp     amount    `json:"temperature"`
			Dew      amount    `json:"dewpoint"`
			Humidity amount    `json:"relativeHumidity"`
			Dir      amount    `json:"windDirection"`
			Speed    amount    `json:"windSpeed"`
			Gust     amount    `json:"windGust"`
			SLP      amount    `json:"seaLevelPressure"`
			Visible  amount    `json:"visibility"`
			Precip   amount    `json:"precipitationLastHour"`
		} `json:"properties"`
	}
	if found, err := c.getJSON(ctx, "https://api.weather.gov/stations/"+url.PathEscape(id)+"/observations/latest", 1<<20, &in); err != nil || !found {
		return nil, err
	}
	p := in.Properties
	v := map[string]any{}
	for _, x := range []struct {
		stream string
		a      amount
	}{{"temperature", p.Temp}, {"dewpoint", p.Dew}, {"humidity", p.Humidity}, {"wind_direction", p.Dir}, {"wind_speed", p.Speed}, {"wind_gust", p.Gust},
		{"pressure_sea_level", p.SLP}, {"visibility", p.Visible}, {"precipitation_1h", p.Precip}} {
		factor, ok := usUnits[x.a.Unit]
		if !ok || strings.Contains("XQB", x.a.Check) && x.a.Check != "" {
			continue
		}
		if x.stream == "wind_direction" {
			direction(v, x.a.Value)
		} else {
			put(v, x.stream, x.a.Value, factor)
		}
	}
	if len(v) > 0 && p.Text != "" {
		v["weather"] = p.Text
	}
	return []Sample{{At: p.At, Values: v}}, nil
}

// Road weather stations of the states, as the Iowa Environmental Mesonet
// collects them. A network is all stations of one state.
var usRoads = Source{
	ID: "us-roads", Name: "United States: road weather stations",
	About:  "Stations beside highways of about 40 states, with the temperature of the road where the state publishes it.",
	Every:  600,
	Credit: "Iowa Environmental Mesonet, Iowa State University", CreditURL: "https://mesonet.agron.iastate.edu/disclaimer.php",
	Requests: func(int) int { return 1 }, Batch: 100,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		var nets struct {
			Data []struct {
				ID     string `json:"id"`
				Extent string `json:"extent"`
			} `json:"data"`
		}
		// Only the names of networks are kept, as stations.
		all, err := c.kept(ctx, "networks", func(ctx context.Context) ([]Station, error) {
			var out []Station
			_, err := c.getJSON(ctx, iem+"networks.json", 8<<20, &nets)
			for _, n := range nets.Data {
				if strings.HasSuffix(n.ID, "_RWIS") {
					out = append(out, Station{ID: n.ID, Name: n.Extent})
				}
			}
			return out, err
		})
		if err != nil {
			return nil, err
		}
		var out []Station
		for _, n := range all {
			if e, ok := extent(n.Name); ok && (b.South > e.North || b.North < e.South || b.West > e.East || b.East < e.West) {
				continue
			}
			got, err := c.kept(ctx, n.ID, func(ctx context.Context) ([]Station, error) {
				rows, err := c.currents(ctx, n.ID)
				var out []Station
				for _, r := range rows {
					out = append(out, Station{ID: n.ID + "/" + r.Station, Name: r.Name + ", " + r.State, Lat: r.Lat, Lon: r.Lon, Kind: Road})
				}
				return out, err
			})
			if err != nil {
				return nil, err
			}
			out = append(out, got...)
		}
		return out, nil
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		var nets []string
		for _, id := range ids {
			if n, _, ok := strings.Cut(id, "/"); ok && !slices.Contains(nets, n) {
				nets = append(nets, n)
			}
		}
		out := map[string]Reading{}
		for _, n := range nets {
			rows, err := c.currents(ctx, n)
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				out[n+"/"+r.Station] = Reading{Samples: []Sample{{At: r.At, Values: r.values()}}}
			}
		}
		return out, nil
	},
}

const iem = "https://mesonet.agron.iastate.edu/api/1/"

type current struct {
	Station string    `json:"station"`
	Name    string    `json:"name"`
	State   string    `json:"state"`
	Lat     float64   `json:"lat"`
	Lon     float64   `json:"lon"`
	At      time.Time `json:"utc_valid"`
	Temp    *float64  `json:"tmpf"`
	Dew     *float64  `json:"dwpf"`
	Humid   *float64  `json:"relh"`
	Visible *float64  `json:"vsby"` // miles
	Speed   *float64  `json:"sknt"`
	Dir     *float64  `json:"drct"`
	Gust    *float64  `json:"gust"`
	Road0   *float64  `json:"tsf0"`
	Road1   *float64  `json:"tsf1"`
	Road2   *float64  `json:"tsf2"`
	Road3   *float64  `json:"tsf3"`
	Below   *float64  `json:"rwis_subf"`
	State0  *string   `json:"scond0"`
	State1  *string   `json:"scond1"`
	State2  *string   `json:"scond2"`
	State3  *string   `json:"scond3"`
}

func (c *Client) currents(ctx context.Context, network string) ([]current, error) {
	var in struct {
		Data []current `json:"data"`
	}
	_, err := c.getJSON(ctx, iem+"currents.json?network="+url.QueryEscape(network), 16<<20, &in)
	return in.Data, err
}

func (r current) values() map[string]any {
	v := map[string]any{}
	putF(v, "temperature", r.Temp)
	putF(v, "dewpoint", r.Dew)
	put(v, "humidity", r.Humid, 1)
	put(v, "wind_speed", r.Speed, knot)
	put(v, "wind_gust", r.Gust, knot)
	if r.Speed != nil && *r.Speed > 0 {
		direction(v, r.Dir)
	}
	put(v, "visibility", r.Visible, mile)
	putF(v, "subsurface1.temperature", r.Below)
	state := []*string{r.State0, r.State1, r.State2, r.State3}
	for i, t := range []*float64{r.Road0, r.Road1, r.Road2, r.Road3} {
		name := fmt.Sprintf("pavement%d.", i+1)
		putF(v, name+"surface_temperature", t)
		if s := state[i]; s != nil && *s != "" && *s != "NA" {
			v[name+"reported_state"] = *s
		}
	}
	return v
}

// extent reads the area of a network: a polygon in the binary form of PostGIS,
// of which the corners are enough.
func extent(s string) (Box, bool) {
	b, err := hex.DecodeString(s)
	const head = 1 + 4 + 4 + 4 + 4 // order, type, SRID, rings, points
	if err != nil || len(b) < head+16 || b[0] != 1 || (len(b)-head)%16 != 0 {
		return Box{}, false
	}
	out := Box{90, 180, -90, -180}
	for at := head; at < len(b); at += 16 {
		x := math.Float64frombits(binary.LittleEndian.Uint64(b[at:]))
		y := math.Float64frombits(binary.LittleEndian.Uint64(b[at+8:]))
		out = Box{min(out.South, y), min(out.West, x), max(out.North, y), max(out.East, x)}
	}
	return out, true
}
