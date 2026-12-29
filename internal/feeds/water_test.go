package feeds

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAQHI(t *testing.T) {
	c, n := newClient()
	town := func(id, name, at, aqhi string) string {
		return `{"geometry":{"coordinates":[-63.5,44.6]},"properties":{"location_id":"` + id + `","location_name_en":"` + name + `","observation_datetime":"` + at + `","aqhi":` + aqhi + `}}`
	}
	n.Set("aqhi-observations-realtime/items", `{"features":[`+town("AAAAA", "Port", "2026-12-28T21:00:00Z", "3.42")+`,`+town("BBBBB", "Old", "2026-12-26T00:00:00Z", "1")+`,`+town("CCCCC", "None", "2026-12-28T21:00:00Z", "null")+`]}`)
	found, _, err := c.Find(context.Background(), &air, Box{44, -64, 45, -63})
	if err != nil || len(found) != 3 || found[2] != (Station{ID: "AAAAA", Name: "Port", Lat: 44.6, Lon: -63.5, Kind: Air}) {
		t.Fatal(found, err)
	}
	same(t, read(t, c, &air, "AAAAA"), "2026-12-28T21:00:00Z", map[string]any{"aqhi": 3.42})
	for _, id := range []string{"BBBBB", "CCCCC"} {
		if r := read(t, c, &air, id); !errors.Is(r.Err, ErrNone) {
			t.Error(id, "has", r)
		}
	}
}

func TestBuoys(t *testing.T) {
	c, n := newClient()
	n.Set("activestations.xml", `<?xml version="1.0"?><stations><!-- x --><station id="44999" lat="44.5" lon="-63.4" name="Harbour" owner="Weather service" met="y"/>
		<station id="45999" lat="44.6" lon="-63.4" name="Ashore" owner="x" met="n"/><station id="abcd1" lat="44.7" lon="-63.4" name="Point" owner="Port" met="y"/></stations>`)
	found, _, err := c.Find(context.Background(), &buoys, Box{44, -64, 45, -63})
	if err != nil || len(found) != 2 || found[0] != (Station{ID: "44999", Name: "Harbour (44999)", Lat: 44.5, Lon: -63.4, Kind: Sea, Owner: "Weather service"}) || found[1].ID != "ABCD1" {
		t.Fatal(found, err)
	}
	n.Set("latest_obs.txt", `#STN       LAT      LON  YYYY MM DD hh mm WDIR WSPD   GST WVHT  DPD APD MWD   PRES  PTDY  ATMP  WTMP  DEWP  VIS   TIDE
#text      deg      deg   yr mo day hr mn degT  m/s   m/s   m   sec sec degT   hPa   hPa  degC  degC  degC  nmi     ft
44999    44.500  -63.400 2026 12 28 21 00  70  16.0  20.0  3.1   7  MM 360 1022.2  -3.8   5.9   5.7    MM   MM     MM
45999    44.500  -63.400 2026 12 28 21 00 360   0.0    MM  0.5   0  MM  MM 1010.0    MM    MM    MM    MM   MM     MM
ABCD1    44.700  -63.400 2026 12 28 20 54  MM    MM    MM   MM  MM  MM  MM 1012.0    MM    MM    MM   1.0    2  -1.00
44998    a line that is cut
`)
	same(t, read(t, c, &buoys, "44999"), "2026-12-28T21:00:00Z", map[string]any{"wind_direction": 70.0, "wind_speed": 16.0, "wind_gust": 20.0, "wave_height": 3.1, "wave_period": 7.0, "wave_direction": 360.0,
		"pressure_sea_level": 1022.2, "pressure": 1022.2, "temperature": 5.9, "water_temperature": 5.7})
	// No wind has no direction, no wave has a period of 0, and a lake lies
	// higher than the level that its pressure is for.
	same(t, read(t, c, &buoys, "45999"), "2026-12-28T21:00:00Z", map[string]any{"wind_speed": 0.0, "wave_height": 0.5, "pressure_sea_level": 1010.0})
	same(t, read(t, c, &buoys, "ABCD1"), "2026-12-28T20:54:00Z", map[string]any{"pressure_sea_level": 1012.0, "dewpoint": 1.0, "visibility": 3704.0, "water_level": -0.305})
	n.Set("latest_obs.txt", "<html>")
	if _, err := c.Read(context.Background(), &buoys, []string{"44999"}); err == nil {
		t.Error("read a web page as a table")
	}
}

func TestRivers(t *testing.T) {
	c, n := newClient()
	one := func(series, station, code, at, value, unit, remark string, lat float64) string {
		return fmt.Sprintf(`{"geometry":{"coordinates":[-70.5,%g]},"properties":{"time_series_id":"%s","monitoring_location_id":"%s","parameter_code":"%s","statistic_id":"00011","time":"%s","value":"%s","unit_of_measure":"%s","qualifier":%s}}`,
			lat, series, station, code, at, value, unit, remark)
	}
	const now = "2026-12-28T21:00:00+00:00"
	n.Set("latest-continuous/items", `{"features":[`+strings.Join([]string{
		one("b", "USGS-1", "00010", "2026-12-28T20:45:00+00:00", "9.0", "degC", "null", 42.5),
		one("a", "USGS-1", "00010", "2026-12-28T20:45:00+00:00", "4.5", "degC", "null", 42.5),
		one("c", "USGS-1", "00060", now, "1000", "ft^3/s", `["ESTIMATED"]`, 42.5),
		one("d", "USGS-1", "00300", now, "11.2", "mg/l", `["EQUIP"]`, 42.5),
		one("e", "USGS-1", "00095", now, "120", "mS/cm", "null", 42.5),
		one("f", "ME-2", "00065", now, "10", "ft", "null", 42.6)}, ",")+`]}`)
	n.Set("monitoring-locations/items", `{"features":[{"properties":{"id":"USGS-1","monitoring_location_name":"Brook","agency_code":"USGS","agency_name":"U.S. Geological Survey"}},{"properties":{"id":"ME-2","monitoring_location_name":"Pond","agency_code":"ME","agency_name":"State"}}]}`)
	found, _, err := c.Find(context.Background(), &rivers, Box{42, -71, 43, -70})
	if want := []Station{{ID: "USGS-1", Name: "Brook", Lat: 42.5, Lon: -70.5, Kind: Water}, {ID: "ME-2", Name: "Pond", Lat: 42.6, Lon: -70.5, Kind: River, Owner: "State"}}; err != nil || !reflect.DeepEqual(found, want) {
		t.Fatal(found, err)
	}
	r := read(t, c, &rivers, "USGS-1")
	got := map[string]any{}
	for _, s := range r.Samples {
		for k, v := range s.Values {
			got[k+" "+s.Part+" "+s.At.UTC().Format("15:04")] = v
		}
	}
	// One of two sensors, no value of a broken one, none in a strange unit.
	if want := map[string]any{"water_temperature 00010 20:45": 4.5, "flow 00060 21:00": 28.317}; !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
	same(t, read(t, c, &rivers, "ME-2"), "2026-12-28T21:00:00Z", map[string]any{"water_level": 3.048})
}

func TestTidesCanada(t *testing.T) {
	had := tidePause
	tidePause = 0
	defer func() { tidePause = had }()
	c, n := newClient()
	now := clock
	c.Now = func() time.Time { return now }
	n.Set("api/v1/stations", `[{"id":"h","code":"00490","officialName":"Harbour","operating":true,"latitude":44.6,"longitude":-63.5,"timeSeries":[{"code":"wlo"},{"code":"wlp"}]},
		{"id":"x","code":"1","officialName":"Closed","operating":false,"latitude":44.6,"longitude":-63.5,"timeSeries":[{"code":"wlo"}]},
		{"id":"y","code":"2","officialName":"Tables only","operating":true,"latitude":44.6,"longitude":-63.5,"timeSeries":[{"code":"wlp"}]}]`)
	found, _, err := c.Find(context.Background(), &tidesCanada, Box{44, -64, 45, -63})
	if err != nil || len(found) != 1 || found[0] != (Station{ID: "h", Name: "Harbour (00490)", Lat: 44.6, Lon: -63.5, Kind: Tide}) {
		t.Fatal(found, err)
	}
	n.Set("api/v1/stations/data/latest", `[{"stationId":"h","measurementDTOs":[{"eventDate":"2026-12-28T21:04:00Z","qcFlagCode":"1","value":1.1},{"eventDate":"2026-12-28T21:05:00Z","qcFlagCode":"1","value":1.25},{"eventDate":"2026-12-28T21:06:00Z","qcFlagCode":"3","value":9}]},
		{"stationId":"lake","measurementDTOs":[{"eventDate":"2026-12-28T21:05:00Z","qcFlagCode":"2","value":0.4}]}]`)
	n.Set("api/v1/stations/h/data", `[{"eventDate":"2026-12-28T21:00:00Z","value":0.9},{"eventDate":"2026-12-28T21:15:00Z","value":1.2}]`)
	n.Set("api/v1/stations/lake/data", `[]`)
	for range 2 { // the table is kept
		same(t, read(t, c, &tidesCanada, "h"), "2026-12-28T21:05:00Z", map[string]any{"water_level": 1.25, "water_level_predicted": 1.0})
		same(t, read(t, c, &tidesCanada, "lake"), "2026-12-28T21:05:00Z", map[string]any{"water_level": 0.4})
	}
	if n.Count("/h/data") != 1 || n.Count("/lake/data") != 1 {
		t.Error("asked again for a tide table")
	}
	// Of many gauges, only some tables come in one minute.
	var ids, all []string
	for i := range 30 {
		id := fmt.Sprintf("g%02d", i)
		ids = append(ids, id)
		all = append(all, `{"stationId":"`+id+`","measurementDTOs":[{"eventDate":"2026-12-28T21:05:00Z","qcFlagCode":"1","value":1}]}`)
		n.Set("api/v1/stations/"+id+"/data", `[{"eventDate":"2026-12-28T21:00:00Z","value":0.9},{"eventDate":"2026-12-28T21:15:00Z","value":1.2}]`)
	}
	// One that sends seldom is not in the list of the last 20 minutes.
	n.Set("api/v1/stations/slow/data?from=2026-12-28T18%3A10%3A00Z", `[{"eventDate":"2026-12-28T20:45:00Z","qcFlagCode":"1","value":2}]`)
	same(t, read(t, c, &tidesCanada, "slow"), "2026-12-28T20:45:00Z", map[string]any{"water_level": 2.0})
	now = now.Add(2 * time.Minute)
	n.Set("api/v1/stations/data/latest", "["+strings.Join(all, ",")+"]")
	count := func() (with int) {
		now = now.Add(2 * time.Minute)
		got, err := c.Read(context.Background(), &tidesCanada, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got {
			if r.Samples[0].Values["water_level_predicted"] != nil {
				with++
			}
		}
		return with
	}
	if a, b := count(), count(); a != tideAsks || b != 30 {
		t.Error("tables for", a, "and then", b, "gauges")
	}
}

func TestBetween(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	table := []level{{At: clock, Value: f(1)}, {At: clock.Add(15 * time.Minute), Value: f(4)}, {At: clock.Add(5 * time.Hour), Value: f(9)}}
	for minutes, want := range map[int]float64{0: 1, 5: 2, 15: 4} {
		if got := between(table, clock.Add(time.Duration(minutes)*time.Minute)); got == nil || math.Abs(*got-want) > 1e-9 {
			t.Error(minutes, got)
		}
	}
	for _, minutes := range []int{-1, 60, 301} { // before, in a gap, after
		if got := between(table, clock.Add(time.Duration(minutes)*time.Minute)); got != nil {
			t.Error(minutes, *got)
		}
	}
}
