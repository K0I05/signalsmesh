package feeds

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds/feedstest"
)

var clock = time.Date(2026, 12, 28, 21, 10, 0, 0, time.UTC)

func newClient() (*Client, *feedstest.Net) {
	n := &feedstest.Net{}
	return &Client{HTTP: n.Client(), Now: func() time.Time { return clock }}, n
}

func read(t *testing.T, c *Client, s *Source, id string) Reading {
	t.Helper()
	got, err := c.Read(context.Background(), s, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	return got[id]
}

func same(t *testing.T, r Reading, at string, want map[string]any) {
	t.Helper()
	if r.Err != nil || len(r.Samples) != 1 {
		t.Fatal(r)
	}
	if got := r.Samples[0].At.UTC().Format(time.RFC3339); got != at {
		t.Errorf("time %s, not %s", got, at)
	}
	if got := r.Samples[0].Values; !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestBox(t *testing.T) {
	for _, b := range []Box{{45, -64, 44, -63}, {44, -63, 45, -64}, {30, -64, 45, -63}, {44, -80, 45, -60}, {math.NaN(), 0, 1, 1}, {-91, 0, -85, 1}, {80, 0, 85, math.Inf(1)}} {
		if b.Check() == nil {
			t.Error("no complaint about", b)
		}
	}
	if err := (Box{40, -70, 52, -58}).Check(); err != nil {
		t.Error(err)
	}
}

func TestAirports(t *testing.T) {
	c, n := newClient()
	n.Set("aviationweather.gov/api/data/stationinfo", `[
		{"icaoId":"CYAA","site":"Bay  Airport","lat":44.6,"lon":-63.5,"siteType":["METAR","TAF"]},
		{"icaoId":"CYBB","site":"Forecast only","lat":44.6,"lon":-63.5,"siteType":["TAF"]},
		{"icaoId":"CYCC","site":"Too far","lat":50,"lon":-63.5,"siteType":["METAR"]},
		{"icaoId":"CYDD","site":"","lat":44.7,"lon":-63.5,"siteType":["METAR"]}]`)
	found, more, err := c.Find(context.Background(), &airports, Box{44, -64, 45, -63})
	if err != nil || more || len(found) != 2 || found[0].Name != "Bay Airport" || found[1].Name != "CYDD" || found[0].Kind != Weather {
		t.Fatal(found, more, err)
	}
	n.Set("aviationweather.gov/api/data/metar", `[
		{"icaoId":"CYAA","obsTime":1798488000,"temp":1,"wspd":0,"wdir":0},
		{"icaoId":"CYAA","obsTime":1798491600,"temp":-2.5,"dewp":-4,"wdir":360,"wspd":10,"wgst":20,"visib":"10+","slp":1013.2,"wxString":"-SN","precip":0.1,"fltCat":"MVFR",
		 "clouds":[{"cover":"FEW","base":500},{"cover":"OVC","base":3000},{"cover":"BKN","base":2000}],"rawOb":"METAR CYAA"},
		{"icaoId":"CYVV","obsTime":1798491600,"temp":null,"wdir":"VRB","wspd":3,"visib":2.5}]`)
	same(t, read(t, c, &airports, "CYAA"), "2026-12-28T21:00:00Z", map[string]any{"temperature": -2.5, "dewpoint": -4.0, "wind_direction": 0.0, "wind_speed": 5.144, "wind_gust": 10.289,
		"visibility": 16093.44, "pressure_sea_level": 1013.2, "precipitation_1h": 2.54, "weather": "-SN", "flight_category": "MVFR", "cloud_ceiling": 609.6, "report": "METAR CYAA"})
	same(t, read(t, c, &airports, "CYVV"), "2026-12-28T21:00:00Z", map[string]any{"wind_speed": 1.543, "visibility": 4023.36, "weather": ""})
	if r := read(t, c, &airports, "CYDD"); !errors.Is(r.Err, ErrNone) {
		t.Error("a silent airport has", r)
	}
}

func TestSourceThatStumbles(t *testing.T) {
	c, n := newClient()
	n.Down("aviationweather.gov", 502)
	if _, err := c.Read(context.Background(), &airports, []string{"CYAA"}); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatal(err)
	}
	if len(n.Asked) != 2 {
		t.Error("asked", len(n.Asked), "times, not twice")
	}
	n.Down("aviationweather.gov", 429)
	if _, err := c.Read(context.Background(), &airports, []string{"CYAA"}); err == nil || len(n.Asked) != 3 {
		t.Error("too many requests, and asked again:", err, len(n.Asked))
	}
	// When every station of a source fails, the source is down.
	n.Down("api.weather.gov", 503)
	if _, err := c.Read(context.Background(), &us, []string{"KAAA", "KBBB"}); err == nil {
		t.Error("no error of the source")
	}
	// An answer that is not understood is not shown as an answer.
	n.Down("aviationweather.gov", 0)
	n.Set("aviationweather.gov", "<html>")
	if _, err := c.Read(context.Background(), &airports, []string{"CYAA"}); err == nil {
		t.Error("read a web page as a report")
	}
}

func TestUS(t *testing.T) {
	c, n := newClient()
	n.Set("api.weather.gov/points/44.500,-69.500/stations", `{"features":[{"geometry":{"coordinates":[-69.4,44.4]},"properties":{"stationIdentifier":"KAAA","name":"Town","provider":"ASOS"}}]}`)
	found, _, err := c.Find(context.Background(), &us, Box{44, -70, 45, -69})
	if err != nil || len(found) != 1 || found[0] != (Station{ID: "KAAA", Name: "Town", Lat: 44.4, Lon: -69.4, Kind: Weather, Owner: "ASOS"}) {
		t.Fatal(found, err)
	}
	n.Set("api.weather.gov/stations/KAAA/observations/latest", `{"properties":{"timestamp":"2026-12-28T21:00:00+00:00","textDescription":"Snow",
		"temperature":{"unitCode":"wmoUnit:degC","value":-3,"qualityControl":"V"},"dewpoint":{"unitCode":"wmoUnit:degC","value":50,"qualityControl":"X"},
		"windDirection":{"unitCode":"wmoUnit:degree_(angle)","value":90,"qualityControl":"V"},"windSpeed":{"unitCode":"wmoUnit:km_h-1","value":36,"qualityControl":"V"},
		"windGust":{"unitCode":"wmoUnit:km_h-1","value":null,"qualityControl":"Z"},"seaLevelPressure":{"unitCode":"wmoUnit:Pa","value":101320,"qualityControl":"V"},
		"visibility":{"unitCode":"furlongs","value":3,"qualityControl":"C"}}}`)
	same(t, read(t, c, &us, "KAAA"), "2026-12-28T21:00:00Z", map[string]any{"temperature": -3.0, "wind_direction": 90.0, "wind_speed": 10.0, "pressure_sea_level": 1013.2, "weather": "Snow"})
}

func polygon(b Box) string {
	raw := []byte{1, 3, 0, 0, 0x20, 0xe6, 0x10, 0, 0, 1, 0, 0, 0, 5, 0, 0, 0}
	for _, p := range [][2]float64{{b.West, b.South}, {b.East, b.South}, {b.East, b.North}, {b.West, b.North}, {b.West, b.South}} {
		raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(p[0]))
		raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(p[1]))
	}
	return hex.EncodeToString(raw)
}

func TestUSRoads(t *testing.T) {
	c, n := newClient()
	n.Set("networks.json", `{"data":[{"id":"ME_RWIS","extent":"`+polygon(Box{43, -71, 47, -67})+`"},{"id":"IA_RWIS","extent":"`+polygon(Box{40, -96, 43, -90})+`"},{"id":"ME_ASOS","extent":""}]}`)
	n.Set("network=ME_RWIS", `{"data":[{"station":"R1","name":"Hill","state":"ME","lat":44.5,"lon":-69.5,"utc_valid":"2026-12-28T21:00:00Z","tmpf":32,"sknt":0,"drct":180,"tsf0":23,"tsf1":null,"tsf2":50,"scond0":"Wet","scond2":"NA"}]}`)
	found, _, err := c.Find(context.Background(), &usRoads, Box{44, -70, 45, -69})
	if err != nil || len(found) != 1 || found[0].ID != "ME_RWIS/R1" || found[0].Name != "Hill, ME" || found[0].Kind != Road {
		t.Fatal(found, err)
	}
	if n.Count("IA_RWIS") > 0 {
		t.Error("asked for a state that is far away")
	}
	same(t, read(t, c, &usRoads, "ME_RWIS/R1"), "2026-12-28T21:00:00Z", map[string]any{"temperature": 0.0, "wind_speed": 0.0,
		"pavement1.surface_temperature": -5.0, "pavement1.reported_state": "Wet", "pavement3.surface_temperature": 10.0})
}

func TestTides(t *testing.T) {
	c, n := newClient()
	n.Set("webapi/stations.json", `{"stations":[{"id":"1","name":"Harbour","state":"ME","lat":44,"lng":-69},{"id":"9","name":"Lake","state":"","lat":44.1,"lng":-69,"greatlakes":true}]}`)
	found, _, err := c.Find(context.Background(), &tides, Box{43, -70, 45, -68})
	if err != nil || len(found) != 2 || found[0].Name != "Harbour, ME" || found[1].ID != "9@lake" || found[0].Kind != Tide {
		t.Fatal(found, err)
	}
	n.Set("station=1&", `{"error":{"message":"No data was found."}}`)
	at := func(product, data string) {
		n.Set("product="+product+"&station=1&", `{"data":[{"t":"2026-12-28 21:06",`+data+`}]}`)
	}
	at("water_level", `"v":"3.608"`)
	at("wind", `"s":"5.10","d":"200.00","g":"7.2"`)
	n.Set("begin_date=20261228+21%3A06&datum=MLLW&end_date=20261228+21%3A12&format=json&interval=6&product=predictions&station=1&", `{"predictions":[{"t":"2026-12-28 21:06","v":"2.726"},{"t":"2026-12-28 21:12","v":"2.666"}]}`)
	r := read(t, c, &tides, "1")
	if len(r.Samples) != 2 || r.Err != nil {
		t.Fatal(r)
	}
	if want := map[string]any{"water_level": 3.608, "water_level_predicted": 2.726}; !reflect.DeepEqual(r.Samples[0].Values, want) {
		t.Error(r.Samples[0].Values)
	}
	if want := map[string]any{"wind_speed": 5.1, "wind_direction": 200.0, "wind_gust": 7.2}; !reflect.DeepEqual(r.Samples[1].Values, want) {
		t.Error(r.Samples[1].Values)
	}
	// Sensors that the gauge lacks are not asked for again at once.
	before := n.Count("product=air_pressure")
	read(t, c, &tides, "1")
	if n.Count("product=air_pressure") != before || n.Count("product=water_level") != 2 {
		t.Error("asked again for a sensor that is not there, or not for the water level")
	}
	// The lakes have another zero, and no tide tables.
	n.Set("datum=IGLD&format=json&product=water_level&station=9&", `{"data":[{"t":"2026-12-28 21:06","v":"74.1"}]}`)
	same(t, read(t, c, &tides, "9@lake"), "2026-12-28T21:06:00Z", map[string]any{"water_level": 74.1})
}

const swobFile = `<ObservationCollection><member><Observation><metadata><set><identification-elements>
	<element name="date_tm" value="2026-12-28T21:00:00.000Z"/><element name="stn_nam" value="Shore road"/><element name="lat" value="44.7"/><element name="long" value="-63.7"/>
	</identification-elements></set></metadata><result><elements>
	<element name="air_temp" uom="°C" value="-1.5"><qualifier name="qa_summary" value="100"/></element>
	<element name="rel_hum" uom="%" value="250"><qualifier name="qa_summary" value="-10"/></element>
	<element name="avg_wnd_spd_10m_pst10mts" uom="km/h" value="36"/>
	<element name="avg_wnd_dir_10m_pst10mts" uom="°" value="360"/>
	<element name="pvmnt_sfc_temp_1" uom="°C" value="MSNG"/>
	<element name="pvmnt_sfc_temp_2" uom="°C" value="-0.4"/>
	<element name="stn_pres" uom="inHg" value="29.9"/>
	</elements></result></Observation></member></ObservationCollection>`

func TestCanada(t *testing.T) {
	c, n := newClient()
	n.Set("swob-stations/items", `{"features":[{"id":"8200001","geometry":{"coordinates":[-63.5,44.6,10]},"properties":{"name":"HARBOUR"}}]}`)
	n.Set("swob-partner-stations/items", `{"features":[{"id":"NB-DTI_ab1","geometry":{"coordinates":[-63.9,44.9]},"properties":{"name_en":"Bridge","data_provider_en":"Department of Transportation"}}]}`)
	const partners = "https://dd.weather.gc.ca/20261228/WXO-DD/observations/swob-ml/partners/"
	n.Set(partners+"ns-rwin/20261228/", `<a href="../">up</a><a href="rx1/">rx1/</a>`)
	n.Set(partners+"ns-rwin/20261228/rx1/", `<a href="2026-12-28-2050-ns-rwin-rx1-rx1-swob.xml">a</a><a href="2026-12-28-2100-ns-rwin-rx1-rx1-swob.xml">b</a>`)
	n.Set(partners+"ns-rwin/20261228/rx1/2026-12-28-2100-ns-rwin-rx1-rx1-swob.xml", swobFile)
	found, _, err := c.Find(context.Background(), &canada, Box{44, -65, 45, -63})
	if err != nil || len(found) != 3 {
		t.Fatal(found, err)
	}
	if found[0].ID != "NB-DTI_ab1" || found[0].Kind != Road || found[1].Kind != Weather || found[2] != (Station{ID: "NS-RWIN_rx1", Name: "Shore road", Lat: 44.7, Lon: -63.7, Kind: Road, Owner: "Government of Nova Scotia"}) {
		t.Error(found)
	}
	want := map[string]any{"temperature": -1.5, "wind_speed": 10.0, "wind_direction": 0.0, "pavement2.surface_temperature": -0.4}
	same(t, read(t, c, &canada, "NS-RWIN_rx1"), "2026-12-28T21:00:00Z", want)
	if n.Count("2026-12-28-2050") > 0 {
		t.Error("read an old file")
	}

	n.Set("swob-realtime/items", `{"features":[{"properties":{"date_tm-value":"2026-12-28T21:00:00.000Z","air_temp":2.25,"air_temp-uom":"°C","air_temp-qa":100,"mslp":1000,"mslp-uom":"hPa","mslp-qa":null,"vis":12,"vis-uom":"km","vis-qa":10}}]}`)
	same(t, read(t, c, &canada, "8200001"), "2026-12-28T21:00:00Z", map[string]any{"temperature": 2.25, "pressure_sea_level": 1000.0})
	// A station with a clock that is years off has no reading.
	n.Set("swob-realtime/items", `{"features":[{"properties":{"date_tm-value":"2091-12-28T21:00:00.000Z","air_temp":2.25,"air_temp-uom":"°C"}}]}`)
	if r := read(t, c, &canada, "8200001"); !errors.Is(r.Err, ErrNone) {
		t.Error("read the future:", r)
	}
	for id, want := range map[string]string{"ON_MTO_ER-02": "on-mto roner02", "NB-DTI_AB1": "nb-rwin ab1", "8200001": " ", "NB-DTI_../../x": " "} {
		if dir, name := roadFiles(id); dir+" "+name != want {
			t.Error(id, dir, name)
		}
	}
}

func TestEverySourceIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Sources {
		if s.ID == "" || seen[s.ID] || s.Name == "" || s.About == "" || s.Credit == "" || !strings.HasPrefix(s.CreditURL, "https://") || s.Every < 60 || s.Batch < 1 || s.Requests == nil || s.find == nil || s.read == nil {
			t.Error("source", s.ID, "lacks something")
		}
		seen[s.ID] = true
		if Get(s.ID) != s {
			t.Error("cannot get", s.ID)
		}
	}
	if Get("nowhere") != nil {
		t.Error("a source that does not exist")
	}
}

func TestGridForecast(t *testing.T) {
	c, n := newClient()
	f := Forecasters[0]
	if _, err := c.Forecast(context.Background(), f, 60, 10); !errors.Is(err, ErrNoForecast) {
		t.Fatal(err)
	}
	n.Set("api.weather.gov/points/44.5000,-69.5000", `{"properties":{"forecastGridData":"https://api.weather.gov/gridpoints/GYX/1,2"}}`)
	n.Set("gridpoints/GYX/1,2", `{"properties":{"updateTime":"2026-12-28T19:00:00+00:00",
		"temperature":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/PT6H","value":-1},{"validTime":"2026-12-29T00:00:00+00:00/P1DT6H","value":-5}]},
		"dewpoint":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/P3D","value":-3}]},
		"windSpeed":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/P3D","value":18}]},
		"skyCover":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/P3D","value":90}]},
		"quantitativePrecipitation":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/PT6H","value":6},{"validTime":"2026-12-29T00:00:00+00:00/PT6H","value":3}]},
		"snowfallAmount":{"values":[{"validTime":"2026-12-28T18:00:00+00:00/PT6H","value":30},{"validTime":"2026-12-29T00:00:00+00:00/PT6H","value":0}]},
		"weather":{"values":[{"validTime":"2026-12-28T21:00:00+00:00/PT2H","value":[{"weather":"snow"}]},{"validTime":"2026-12-28T23:00:00+00:00/PT9H","value":[{"weather":null}]}]}}}`)
	o, err := c.Forecast(context.Background(), f, 44.5, -69.5)
	if err != nil || o.Issued.Hour() != 19 || o.Hours[0].Time.Hour() != 20 {
		t.Fatal(o, err)
	}
	// It is 21:10. All snow of the six hours falls in the two that have it.
	if w := o.Hours[1]; w.Precip != 3 || *w.Snow != 0.5 || w.Air != -1 || w.Dew != -3 || w.Wind != 5 || w.Cloud != 0.9 {
		t.Error(w)
	}
	if w := o.Hours[3]; w.Precip != 0 {
		t.Error("falls when it should not", w)
	}
	if w := o.Hours[5]; w.Precip != 0.5 || w.Dew != -5 { // no words, so evenly; the dew point is not above the air
		t.Error(w)
	}
	if last := o.Hours[len(o.Hours)-1].Time; !last.Equal(time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC)) {
		t.Error("ends", last)
	}
}

func TestAirportForecast(t *testing.T) {
	c, n := newClient()
	f := Forecasters[1]
	n.Set("api/data/taf", `[]`)
	if _, err := c.Forecast(context.Background(), f, 44.5, -63.5); !errors.Is(err, ErrNoForecast) {
		t.Fatal(err)
	}
	const h = 1798491600 // 21:00
	n.Set("api/data/taf", fmt.Sprintf(`[{"name":"Far","lat":44.9,"lon":-63.5,"issueTime":"2026-12-28T20:40:00Z","fcsts":[{"timeFrom":1,"timeTo":2}]},
		{"name":"Near","lat":44.6,"lon":-63.5,"issueTime":"2026-12-28T20:40:00Z","fcsts":[
		{"timeFrom":%d,"timeTo":%d,"fcstChange":null,"wspd":10,"wxString":null,"clouds":[{"cover":"FEW"},{"cover":"BKN"}]},
		{"timeFrom":%d,"timeTo":%d,"fcstChange":"TEMPO","wxString":"SHRA"},
		{"timeFrom":%d,"timeTo":%d,"fcstChange":"FM","wspd":20,"wxString":"-SN BR","clouds":[{"cover":"OVC"}]},
		{"timeFrom":%d,"timeTo":%d,"timeBec":%d,"fcstChange":"BECMG","wxString":"+RASN VCSH"}]}]`, h, h+3*3600, h+3600, h+2*3600, h+3*3600, h+8*3600, h+4*3600, h+6*3600, h+5*3600))
	o, err := c.Forecast(context.Background(), f, 44.5, -63.5)
	if err != nil || o.Place != "Near" || len(o.Hours) != 9 {
		t.Fatal(o, err)
	}
	check := func(i int, wind, cloud, rate, snow float64) {
		t.Helper()
		w := o.Hours[i]
		s := 0.0
		if w.Snow != nil {
			s = *w.Snow
		}
		if math.Abs(w.Wind-wind*knot) > 1e-9 || w.Cloud != cloud || w.Precip != rate || s != snow {
			t.Error(i, w, s)
		}
	}
	check(0, 10, 0.75, 0, 0)
	check(1, 10, 0.75, 1, 0) // showers at times count for less
	check(2, 10, 0.75, 0, 0)
	check(3, 20, 1, 0.4, 1)
	check(4, 20, 1, 0.4, 1)
	check(5, 20, 1, 2.5, 0.5)
	check(8, 20, 1, 2.5, 0.5)
}
