package feeds

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Airports report by METAR, from their ASOS and AWOS stations or by hand, once
// an hour and when the weather changes. The Aviation Weather Center collects
// them from all over the world.
var airports = Source{
	ID: "airports", Name: "Airports, worldwide",
	About:  "Reports of airports (METAR), also from their automatic ASOS and AWOS stations. New every hour, and when the weather changes.",
	Every:  600,
	Credit: "Aviation Weather Center, National Weather Service", CreditURL: "https://aviationweather.gov/data/api/",
	Requests: func(int) int { return 1 }, Batch: 100,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		var in []struct {
			ICAO  string   `json:"icaoId"`
			Site  string   `json:"site"`
			Lat   float64  `json:"lat"`
			Lon   float64  `json:"lon"`
			Types []string `json:"siteType"`
		}
		_, err := c.getJSON(ctx, fmt.Sprintf("https://aviationweather.gov/api/data/stationinfo?format=json&bbox=%g,%g,%g,%g", b.South, b.West, b.North, b.East), 8<<20, &in)
		var out []Station
		for _, x := range in {
			for _, t := range x.Types {
				if t == "METAR" && x.ICAO != "" {
					out = append(out, Station{ID: x.ICAO, Name: x.Site, Lat: x.Lat, Lon: x.Lon, Kind: Weather})
				}
			}
		}
		return out, err
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		var in []metar
		if _, err := c.getJSON(ctx, "https://aviationweather.gov/api/data/metar?format=json&ids="+url.QueryEscape(strings.Join(ids, ",")), 8<<20, &in); err != nil {
			return nil, err
		}
		out := map[string]Reading{}
		for _, m := range in {
			at := time.Unix(m.ObsTime, 0).UTC()
			if had := out[m.ICAO].Samples; len(had) == 0 || had[0].At.Before(at) {
				out[m.ICAO] = Reading{Samples: []Sample{{At: at, Values: m.values()}}}
			}
		}
		return out, nil
	},
}

type metar struct {
	ICAO    string          `json:"icaoId"`
	ObsTime int64           `json:"obsTime"`
	Temp    *float64        `json:"temp"`
	Dew     *float64        `json:"dewp"`
	Dir     json.RawMessage `json:"wdir"` // a number, or "VRB"
	Speed   *float64        `json:"wspd"` // knots
	Gust    *float64        `json:"wgst"`
	Visible json.RawMessage `json:"visib"` // miles: a number, or "10+"
	SLP     *float64        `json:"slp"`
	Weather string          `json:"wxString"`
	Precip  *float64        `json:"precip"` // inches in the last hour
	Flight  string          `json:"fltCat"`
	Clouds  []struct {
		Cover string   `json:"cover"`
		Base  *float64 `json:"base"` // feet
	} `json:"clouds"`
	Raw string `json:"rawOb"`
}

func (m metar) values() map[string]any {
	v := map[string]any{}
	put(v, "temperature", m.Temp, 1)
	put(v, "dewpoint", m.Dew, 1)
	put(v, "wind_speed", m.Speed, knot)
	put(v, "wind_gust", m.Gust, knot)
	// Calm wind is reported as coming from 0.
	if d, ok := number(m.Dir); ok && m.Speed != nil && *m.Speed > 0 {
		direction(v, &d)
	}
	if d, ok := number(m.Visible); ok {
		put(v, "visibility", &d, mile)
	}
	put(v, "pressure_sea_level", m.SLP, 1)
	put(v, "precipitation_1h", m.Precip, inch)
	v["weather"] = m.Weather
	if m.Flight != "" {
		v["flight_category"] = m.Flight
	}
	// The ceiling is the lowest layer that covers more than half of the sky.
	var ceiling *float64
	for _, l := range m.Clouds {
		if l.Base != nil && (l.Cover == "BKN" || l.Cover == "OVC" || l.Cover == "OVX") && (ceiling == nil || *l.Base < *ceiling) {
			ceiling = l.Base
		}
	}
	put(v, "cloud_ceiling", ceiling, foot)
	if m.Raw != "" {
		v["report"] = m.Raw
	}
	return v
}

// number reads 5, "5" and "10+".
func number(b json.RawMessage) (float64, bool) {
	s := strings.TrimSuffix(strings.Trim(string(b), `"`), "+")
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}
