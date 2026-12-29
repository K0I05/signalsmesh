package feeds

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

const usgs = "https://api.waterdata.usgs.gov/ogcapi/v1/collections/"

// Rivers, lakes and estuaries of the United States.
var rivers = Source{
	ID: "rivers", Name: "United States: rivers and lakes",
	About:  "About 10,000 stations of the Geological Survey with water level and flow, some also with temperature, oxygen, pH, conductivity and turbidity. Most send once an hour. The figures are provisional.",
	Every:  1800, // they ask for few requests without a key
	Credit: "U.S. Geological Survey, National Water Information System", CreditURL: "https://waterdata.usgs.gov/provisional-data-statement/",
	Requests: func(int) int { return 1 }, Batch: 100,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		got, err := c.waters(ctx, url.Values{"bbox": {fmt.Sprintf("%g,%g,%g,%g", b.West, b.South, b.East, b.North)}, "time": {"P1D"},
			"properties": {"monitoring_location_id,parameter_code"}})
		if err != nil {
			return nil, err
		}
		found := map[string]*Station{}
		var out []*Station
		for _, f := range got {
			at := f.Geometry.Coordinates
			p := f.Properties
			if len(at) < 2 {
				continue
			}
			x := found[p.Station]
			if x == nil {
				x = &Station{ID: p.Station, Name: p.Station, Lon: at[0], Lat: at[1], Kind: River}
				found[p.Station] = x
				out = append(out, x)
			}
			if p.Code != flowCode && p.Code != levelCode {
				x.Kind = Water
			}
		}
		// Names are asked for apart, so only for as many as are shown: those
		// in the middle, and one more that says there are others.
		far := func(x *Station) float64 { return math.Hypot(x.Lat-(b.South+b.North)/2, x.Lon-(b.West+b.East)/2) }
		slices.SortFunc(out, func(x, y *Station) int {
			if d := far(x) - far(y); d != 0 {
				return int(math.Copysign(1, d))
			}
			return strings.Compare(x.ID, y.ID)
		})
		out = out[:min(len(out), Most+1)]
		var list []Station
		for some := range slices.Chunk(out, 200) {
			var ids []string
			for _, x := range some {
				ids = append(ids, x.ID)
			}
			var in struct {
				Features []struct {
					Properties struct {
						ID     string `json:"id"`
						Name   string `json:"monitoring_location_name"`
						Agency string `json:"agency_code"`
						Owner  string `json:"agency_name"`
					} `json:"properties"`
				} `json:"features"`
			}
			q := url.Values{"f": {"json"}, "limit": {"1000"}, "skipGeometry": {"true"}, "properties": {"id,monitoring_location_name,agency_code,agency_name"}, "id": {strings.Join(ids, ",")}}
			if _, err := c.getJSON(ctx, usgs+"monitoring-locations/items?"+q.Encode(), 8<<20, &in); err != nil {
				return nil, err
			}
			for _, f := range in.Features {
				if x := found[f.Properties.ID]; x != nil {
					x.Name = f.Properties.Name
					if f.Properties.Agency != "USGS" {
						x.Owner = f.Properties.Owner
					}
				}
			}
			for _, x := range some {
				list = append(list, *x)
			}
		}
		return list, nil
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		// A sensor that stopped keeps its last value there for years.
		got, err := c.waters(ctx, url.Values{"monitoring_location_id": {strings.Join(ids, ",")}, "time": {"PT6H"}, "skipGeometry": {"true"}})
		if err != nil {
			return nil, err
		}
		// Some have several sensors for the same, such as at several depths.
		// It is always the same one that counts, so that nothing jumps.
		slices.SortFunc(got, func(a, b water) int { return strings.Compare(a.Properties.Series, b.Properties.Series) })
		out := map[string]Reading{}
		had := map[string]bool{}
		for _, f := range got {
			p := f.Properties
			w, ok := waterStreams[p.Code]
			if key := p.Station + " " + p.Code; !ok || had[key] || p.Statistic != "00011" || p.Unit != w.unit || slices.ContainsFunc(brokenWater, func(s string) bool { return strings.Contains(string(p.Qualifier), s) }) {
				continue
			} else if v := parse(p.Value); v != nil {
				had[key] = true
				values := map[string]any{}
				put(values, w.stream, v, w.factor)
				r := out[p.Station]
				r.Samples = append(r.Samples, Sample{p.Code, p.At, values})
				out[p.Station] = r
			}
		}
		return out, nil
	},
}

const (
	flowCode  = "00060"
	levelCode = "00065"
)

// waterStreams are the codes of what is measured, each with the one unit that
// belongs to it.
var waterStreams = map[string]struct {
	stream, unit string
	factor       float64
}{
	"00010":   {"water_temperature", "degC", 1},
	"00095":   {"specific_conductance", "uS/cm", 1},
	"00300":   {"oxygen", "mg/l", 1},
	"00400":   {"ph", "pH Units", 1},
	"63680":   {"turbidity", "_FNU", 1},
	flowCode:  {"flow", "ft^3/s", foot * foot * foot},
	levelCode: {"water_level", "ft", foot},
}

// brokenWater are the remarks on a value that is not one of the water, or
// counts from another zero.
var brokenWater = []string{"EQUIP", "UNAVAIL", "DISCONTINUED", "DRY", "DIFFDATUM"}

type water struct {
	Geometry struct {
		Coordinates []float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		Series    string          `json:"time_series_id"`
		Station   string          `json:"monitoring_location_id"`
		Code      string          `json:"parameter_code"`
		Statistic string          `json:"statistic_id"`
		At        time.Time       `json:"time"`
		Value     string          `json:"value"`
		Unit      string          `json:"unit_of_measure"`
		Qualifier json.RawMessage `json:"qualifier"` // a list, or null
	} `json:"properties"`
}

// waters asks for the newest value of each sensor.
func (c *Client) waters(ctx context.Context, q url.Values) ([]water, error) {
	q.Set("f", "json")
	q.Set("limit", "20000")
	q.Set("parameter_code", "00010,00060,00065,00095,00300,00400,63680")
	var in struct {
		Features []water `json:"features"`
	}
	_, err := c.getJSON(ctx, usgs+"latest-continuous/items?"+q.Encode(), 32<<20, &in)
	return in.Features, err
}
