package feeds

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"strings"
	"time"
)

const ndbc = "https://www.ndbc.noaa.gov/"

// The National Data Buoy Center collects the reports of buoys, platforms and
// coastal stations of many owners, also those of Canada's weather buoys.
var buoys = Source{
	ID: "buoys", Name: "Buoys and coastal stations",
	About:  "About 800 buoys, platforms and stations on the coast that report to the National Data Buoy Center: most around North America, also those of Environment Canada, and some in other seas. Buoys that are ashore for the winter are left out.",
	Every:  600,
	Credit: "National Data Buoy Center, NOAA, and the owners of the stations", CreditURL: "https://www.ndbc.noaa.gov/",
	Requests: func(int) int { return 1 }, Batch: 500,
	find: func(ctx context.Context, c *Client, _ Box) ([]Station, error) {
		return c.kept(ctx, "buoys", func(ctx context.Context) ([]Station, error) {
			body, err := c.get(ctx, ndbc+"activestations.xml", 8<<20)
			if err != nil {
				return nil, err
			}
			var in struct {
				Stations []struct {
					ID    string  `xml:"id,attr"`
					Lat   float64 `xml:"lat,attr"`
					Lon   float64 `xml:"lon,attr"`
					Name  string  `xml:"name,attr"`
					Owner string  `xml:"owner,attr"`
					Met   string  `xml:"met,attr"` // sent weather or waves in the last hours
				} `xml:"station"`
			}
			if err := xml.Unmarshal(body, &in); err != nil {
				return nil, &failure{"www.ndbc.noaa.gov sends something that is not understood", true}
			}
			var out []Station
			for _, x := range in.Stations {
				if x.Met == "y" {
					id := strings.ToUpper(x.ID)
					out = append(out, Station{ID: id, Name: x.Name + " (" + id + ")", Lat: x.Lat, Lon: x.Lon, Kind: Sea, Owner: x.Owner})
				}
			}
			return out, nil
		})
	},
	read: func(ctx context.Context, c *Client, _ []string) (map[string]Reading, error) {
		body, err := c.get(ctx, ndbc+"data/latest_obs/latest_obs.txt", 4<<20)
		if err != nil {
			return nil, err
		}
		return readBuoys(body)
	},
}

// readBuoys reads a table with one line for each station. MM is no value.
func readBuoys(body []byte) (map[string]Reading, error) {
	var names []string
	out := map[string]Reading{}
	for s := bufio.NewScanner(bytes.NewReader(body)); s.Scan(); {
		cells := strings.Fields(s.Text())
		if len(cells) == 0 {
			continue
		}
		if strings.HasPrefix(cells[0], "#") {
			if names == nil {
				names = cells
				names[0] = "STN"
			}
			continue
		}
		if len(cells) != len(names) {
			continue
		}
		is := map[string]string{}
		for i, n := range names {
			is[n] = cells[i]
		}
		at, err := time.Parse("2006 01 02 15 04", strings.Join([]string{is["YYYY"], is["MM"], is["DD"], is["hh"], is["mm"]}, " "))
		if err != nil {
			continue
		}
		v := map[string]any{}
		put(v, "wind_speed", parse(is["WSPD"]), 1)
		put(v, "wind_gust", parse(is["GST"]), 1)
		if w := parse(is["WSPD"]); w != nil && *w > 0 {
			direction(v, parse(is["WDIR"]))
		}
		put(v, "wave_height", parse(is["WVHT"]), 1)
		// Some send 0 for a period that they do not measure.
		if p := parse(is["DPD"]); p != nil && *p > 0 {
			put(v, "wave_period", p, 1)
		}
		put(v, "wave_direction", parse(is["MWD"]), 1)
		// The pressure is that at the level of the sea, or of a Great Lake
		// taken down to it. On a buoy at sea it is also that of the station.
		put(v, "pressure_sea_level", parse(is["PRES"]), 1)
		if id := cells[0]; len(id) == 5 && strings.Trim(id, "0123456789") == "" && !strings.HasPrefix(id, "45") {
			put(v, "pressure", parse(is["PRES"]), 1)
		}
		put(v, "temperature", parse(is["ATMP"]), 1)
		put(v, "water_temperature", parse(is["WTMP"]), 1)
		put(v, "dewpoint", parse(is["DEWP"]), 1)
		put(v, "visibility", parse(is["VIS"]), 1852)
		put(v, "water_level", parse(is["TIDE"]), foot)
		out[strings.ToUpper(cells[0])] = Reading{Samples: []Sample{{At: at, Values: v}}}
	}
	if names == nil {
		return nil, &failure{"www.ndbc.noaa.gov sends something that is not understood", true}
	}
	return out, nil
}
