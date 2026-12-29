package feeds

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	canadaAPI   = "https://api.weather.gc.ca/collections/"
	canadaFiles = "https://dd.weather.gc.ca/"
)

// Canada's weather service publishes its own stations and those of partners,
// such as the road departments of the provinces, some every minute.
var canada = Source{
	ID: "canada", Name: "Canada: weather and road stations",
	About:  "Stations of Environment Canada and its partners: airports, buoys, forest and farm stations, and road weather stations of Ontario, British Columbia, Nova Scotia, New Brunswick and Prince Edward Island.",
	Every:  600,
	Credit: "Contains information licenced under the Data Server End-use Licence of Environment and Climate Change Canada", CreditURL: "https://eccc-msc.github.io/open-data/licence/readme_en",
	Requests: func(n int) int { return 2 * n }, Batch: 40, Canada: true,
	find: func(ctx context.Context, c *Client, b Box) ([]Station, error) {
		all, err := c.kept(ctx, "canada", c.canadian)
		if err != nil {
			return nil, err
		}
		if n := nearNovaScotia; b.South < n.North && b.North > n.South && b.West < n.East && b.East > n.West {
			ns, err := c.kept(ctx, "nova scotia", c.novaScotian)
			if err != nil {
				return nil, err
			}
			all = slices.Concat(all, ns)
		}
		return all, nil
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		return each(ctx, ids, func(ctx context.Context, id string) ([]Sample, error) {
			if dir, name := roadFiles(id); dir != "" {
				return c.canadianRoad(ctx, dir, name)
			}
			return c.canadianStation(ctx, id)
		})
	},
}

func (c *Client) canadian(ctx context.Context) ([]Station, error) {
	var out []Station
	for _, collection := range []string{"swob-stations", "swob-partner-stations"} {
		var in struct {
			Features []struct {
				ID       string `json:"id"`
				Geometry struct {
					Coordinates []float64 `json:"coordinates"`
				} `json:"geometry"`
				Properties struct {
					Name   string `json:"name"`
					NameEn string `json:"name_en"`
					Owner  string `json:"data_provider_en"`
				} `json:"properties"`
			} `json:"features"`
		}
		if _, err := c.getJSON(ctx, canadaAPI+collection+"/items?f=json&limit=10000", 32<<20, &in); err != nil {
			return nil, err
		}
		for _, f := range in.Features {
			if len(f.Geometry.Coordinates) < 2 {
				continue
			}
			p := f.Properties
			x := Station{ID: f.ID, Name: p.Name + p.NameEn, Lon: f.Geometry.Coordinates[0], Lat: f.Geometry.Coordinates[1], Kind: Weather, Owner: p.Owner}
			if strings.Contains(p.Owner, "Transportation") {
				x.Kind = Road
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// canadianStation reads the newest report of a station from the API.
func (c *Client) canadianStation(ctx context.Context, id string) ([]Sample, error) {
	now := c.now().UTC()
	q := url.Values{"f": {"json"}, "limit": {"1"}, "sortby": {"-date_tm-value"}, "msc_id-value": {id},
		"datetime": {now.Add(-6*time.Hour).Format(time.RFC3339) + "/" + now.Add(ahead).Format(time.RFC3339)}}
	var in struct {
		Features []struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"features"`
	}
	if _, err := c.getJSON(ctx, canadaAPI+"swob-realtime/items?"+q.Encode(), 4<<20, &in); err != nil || len(in.Features) == 0 {
		return nil, err
	}
	p := in.Features[0].Properties
	var when string
	_ = json.Unmarshal(p["date_tm-value"], &when)
	at, err := time.Parse(time.RFC3339, when)
	if err != nil {
		return nil, ErrNone
	}
	els := map[string]element{}
	for name, raw := range p {
		var v *float64
		if strings.Contains(name, "-") || json.Unmarshal(raw, &v) != nil || v == nil {
			continue
		}
		e := element{value: strconv.FormatFloat(*v, 'f', -1, 64), qa: 100}
		_ = json.Unmarshal(p[name+"-uom"], &e.unit)
		_ = json.Unmarshal(p[name+"-qa"], &e.qa) // null leaves it: not checked
		els[name] = e
	}
	return []Sample{{At: at, Values: swob(els)}}, nil
}

// element is one value of a Canadian report, with its unit and what their
// own check says about it: 100 is fine.
type element struct {
	value, unit string
	qa          float64
}

// The road weather stations of the provinces come as files, which have the
// state of the road; the API leaves it out.
var roadNetworks = []struct{ prefix, dir, name string }{
	{"ON_MTO_", "on-mto", "ro"}, // ON_MTO_ER-02 is in roner02
	{"NB-DTI_", "nb-rwin", ""},
	{"PE-DTI_", "pe-rwin", ""},
	{"BC_TRAN_", "bc-tran", ""},
	{novaScotia, "ns-rwin", ""},
}

func roadFiles(id string) (dir, name string) {
	for _, n := range roadNetworks {
		rest, ok := strings.CutPrefix(id, n.prefix)
		if !ok || strings.ContainsAny(rest, "/.%?#") {
			continue
		}
		if n.name != "" {
			return n.dir, n.name + "n" + strings.ToLower(strings.ReplaceAll(rest, "-", ""))
		}
		return n.dir, strings.ToLower(rest)
	}
	return "", ""
}

// Nova Scotia's road stations are missing in the list of partner stations.
// Their files say where they are.
const novaScotia = "NS-RWIN_"

var (
	nearNovaScotia = Box{43, -67, 48, -59}
	dirRe          = regexp.MustCompile(`href="([a-z0-9]+)/"`)
)

func (c *Client) novaScotian(ctx context.Context) ([]Station, error) {
	d := c.now().UTC().Add(-time.Hour).Format("20060102") // not a day that has just begun
	page, err := c.get(ctx, fmt.Sprintf("%s%s/WXO-DD/observations/swob-ml/partners/ns-rwin/%s/", canadaFiles, d, d), 1<<20)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range dirRe.FindAllSubmatch(page, 200) {
		ids = append(ids, string(m[1]))
	}
	var mu sync.Mutex
	var out []Station
	_, err = each(ctx, ids, func(ctx context.Context, id string) ([]Sample, error) {
		body, err := c.newestFile(ctx, "ns-rwin", id)
		if err != nil || len(body) == 0 {
			return nil, err
		}
		f, err := readSwob(body)
		if err != nil {
			return nil, err
		}
		lat, err1 := strconv.ParseFloat(f.of["lat"], 64)
		lon, err2 := strconv.ParseFloat(f.of["long"], 64)
		if err1 == nil && err2 == nil {
			mu.Lock()
			defer mu.Unlock()
			out = append(out, Station{ID: novaScotia + id, Name: f.of["stn_nam"], Lat: lat, Lon: lon, Kind: Road, Owner: "Government of Nova Scotia"})
		}
		return nil, nil
	})
	return out, err
}

var fileRe = regexp.MustCompile(`href="([0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{4}-[A-Za-z0-9_.-]+-swob\.xml)"`)

func (c *Client) canadianRoad(ctx context.Context, dir, name string) ([]Sample, error) {
	body, err := c.newestFile(ctx, dir, name)
	if err != nil || len(body) == 0 {
		return nil, err
	}
	f, err := readSwob(body)
	if err != nil {
		return nil, err
	}
	at, _ := time.Parse(time.RFC3339, f.of["date_tm"])
	return []Sample{{At: at, Values: swob(f.is)}}, nil
}

// newestFile returns the last report of a station of the last hours.
func (c *Client) newestFile(ctx context.Context, dir, name string) ([]byte, error) {
	now := c.now().UTC()
	days := []string{now.Format("20060102"), now.Add(-6 * time.Hour).Format("20060102")}
	for _, d := range slices.Compact(days) {
		base := fmt.Sprintf("%s%s/WXO-DD/observations/swob-ml/partners/%s/%s/%s/", canadaFiles, d, dir, d, name)
		page, err := c.get(ctx, base, 4<<20)
		if err != nil {
			return nil, err
		}
		newest := ""
		for _, m := range fileRe.FindAllSubmatch(page, -1) {
			newest = max(newest, string(m[1])) // the names begin with the time
		}
		if newest != "" {
			return c.get(ctx, base+newest, 1<<20)
		}
	}
	return nil, nil
}

type swobReport struct {
	of map[string]string  // the station
	is map[string]element // what it measured
}

func readSwob(body []byte) (swobReport, error) {
	type xmlElement struct {
		Name  string `xml:"name,attr"`
		Unit  string `xml:"uom,attr"`
		Value string `xml:"value,attr"`
		Marks []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"qualifier"`
	}
	var in struct {
		Of []xmlElement `xml:"member>Observation>metadata>set>identification-elements>element"`
		Is []xmlElement `xml:"member>Observation>result>elements>element"`
	}
	out := swobReport{map[string]string{}, map[string]element{}}
	if err := xml.Unmarshal(body, &in); err != nil {
		return out, &failure{"the station's file is not understood", false}
	}
	for _, e := range in.Of {
		out.of[e.Name] = e.Value
	}
	for _, e := range in.Is {
		x := element{value: e.Value, unit: e.Unit, qa: 100}
		for _, m := range e.Marks {
			if m.Name != "qa_summary" {
				continue
			}
			if q, err := strconv.ParseFloat(m.Value, 64); err == nil {
				x.qa = q
			}
		}
		out.is[e.Name] = x
	}
	return out, nil
}

// swobStreams are their names for each stream, the best first.
var swobStreams = []struct {
	stream string
	names  []string
}{
	{"temperature", []string{"air_temp"}},
	{"dewpoint", []string{"dwpt_temp"}},
	{"humidity", []string{"rel_hum"}},
	{"pressure", []string{"stn_pres"}},
	{"pressure_sea_level", []string{"mslp"}},
	{"visibility", []string{"vis", "avg_vis_pst10mts", "avg_vis_pst2mts"}},
	{"wind_speed", []string{"avg_wnd_spd_10m_pst2mts", "avg_wnd_spd_10m_pst10mts", "avg_wnd_spd_10m_pst1mt", "avg_wnd_spd_10m_pst1hr", "avg_wnd_spd_pst10mts", "avg_wnd_spd_3m_pst1mt"}},
	{"wind_direction", []string{"avg_wnd_dir_10m_pst2mts", "avg_wnd_dir_10m_pst10mts", "avg_wnd_dir_10m_pst1mt", "avg_wnd_dir_10m_pst1hr", "avg_wnd_dir_pst10mts", "avg_wnd_dir_3m_pst1mt"}},
	{"wind_gust", []string{"max_wnd_gst_spd_10m_pst10mts", "max_wnd_spd_10m_pst10mts", "max_wnd_spd_10m_pst1hr", "max_wnd_spd_pst1hr", "max_wnd_spd_3m_pst1mt"}},
	{"precipitation_rate", []string{"pcpn_rt"}},
	{"precipitation_1h", []string{"pcpn_amt_pst1hr", "rnfl_amt_pst1hr"}},
	{"precipitation_24h", []string{"pcpn_amt_pst24hrs", "rnfl_amt_pst24hrs"}},
	{"snow_depth", []string{"avg_snw_dpth_pst5mts", "snw_dpth"}},
	{"solar_radiation", []string{"avg_globl_solr_radn_pst1mt", "avg_globl_solr_radn_pst1hr"}},
	{"water_temperature", []string{"sea_sfc_temp_100cm_dpth", "sfc_temp"}},
	{"wave_height", []string{"sig_wave_hgt_pst10mts"}},
	{"pavement1.surface_temperature", []string{"pvmnt_sfc_temp_1"}},
	{"pavement1.freeze_point", []string{"sfc_frzng_pt_1"}},
	{"pavement1.water_depth", []string{"pvmnt_sfc_wtr_dpth_1"}},
	{"pavement2.surface_temperature", []string{"pvmnt_sfc_temp_2"}},
	{"pavement2.freeze_point", []string{"sfc_frzng_pt_2"}},
	{"pavement2.water_depth", []string{"pvmnt_sfc_wtr_dpth_2"}},
	{"subsurface1.temperature", []string{"subsfc_temp_40cm_dpth_1"}},
}

// swobUnits are the units that are understood, and by how much a value is
// multiplied for ours. A value in any other unit is left out.
var swobUnits = map[string]float64{"°C": 1, "%": 1, "hPa": 1, "km": 1000, "m": 1, "km/h": kmh, "m/s": 1, "mm": 1, "mm/h": 1, "cm": 1, "W/m²": 1}

// swob turns their elements into streams. What did not pass their own check
// is left out.
func swob(els map[string]element) map[string]any {
	v := map[string]any{}
	for _, s := range swobStreams {
		for _, name := range s.names {
			e, ok := els[name]
			if !ok || e.qa < 100 {
				continue
			}
			f, err := strconv.ParseFloat(e.value, 64)
			if err != nil { // MSNG
				continue
			}
			if s.stream == "wind_direction" {
				direction(v, &f)
			} else {
				factor, ok := swobUnits[e.unit]
				if !ok {
					continue
				}
				if strings.HasSuffix(s.stream, "water_depth") && e.unit == "cm" {
					factor = 10 // to mm
				}
				put(v, s.stream, &f, factor)
			}
			break
		}
	}
	return v
}
