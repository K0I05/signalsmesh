package ntcip

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// NTCIP 1204 objects. Version 1, which most stations in the field follow,
// has a single object for most readings. Version 2 gave wind a table with a
// row per sensor, and version 4 nearly everything else.
const (
	essWind      = ess + ".2.4.8.1"    // windSensorEntry
	essTemp      = ess + ".2.5"        // essNtcipTemperature
	essPrecip    = ess + ".2.6"        // essNtcipPrecip
	essPrecipRow = essPrecip + ".14.1" // precipitationSensorEntry
	essLevel     = essPrecip + ".12.1" // waterLevelSensorEntry
	essHumidity  = essPrecip + ".16.1" // humiditySensorEntry
	essRadiation = ess + ".2.7"        // essNtcipRadiation
	essPressure  = ess + ".2.16.2.1"   // essPressureSensorEntry
	essVis       = ess + ".2.8"        // essNtcipVisibility
	essPavement  = ess + ".2.9.2.1"    // essPavementSensorEntry
	essSub       = ess + ".2.9.4.1"    // essSubSurfaceSensorEntry
	essMobile    = ess + ".2.10"       // essNtcipMobile
	essTreat     = ess + ".2.11"       // essNtcipTreatment
	essAir       = ess + ".2.12"       // essNtcipAirQuality
	essStation   = ess + ".2.15"       // essNtcipInstrumentation

	oldWind      = ess + ".1.11" // essBufrWind
	oldPrecip    = ess + ".1.13" // essBufrPrecip
	oldRadiation = ess + ".1.14" // essBufrRadiation
	oldHeight    = ess + ".1.7"  // essBufrLocationVertical

	pavementCount = ess + ".2.9.1.0"
	subCount      = ess + ".2.9.3.0"
	lineVolts     = essStation + ".3.0"
	stationStatus = essStation + ".9.0"
)

var (
	windTypes = names("other", "unknown", "calm", "light_breeze", "moderate_breeze", "strong_breeze", "gale", "moderate_gale",
		"strong_gale", "storm_winds", "hurricane_force_winds", "gusty_winds")
	precipTypes = names("other", "unknown", "none", "slight", "moderate", "heavy", "snow_slight", "snow_moderate",
		"snow_heavy", "rain_slight", "rain_moderate", "rain_heavy", "frozen_slight", "frozen_moderate", "frozen_heavy")
	cloudTypes      = names("overcast", "cloudy", "partly_cloudy", "mostly_clear", "clear")
	visibilityTypes = names("other", "unknown", "clear", "fog", "patchy_fog", "blowing_snow", "smoke", "sea_spray",
		"vehicle_spray", "blowing_dust", "sun_glare", "insects")
	surfaceConditions = names("other", "error", "dry", "moist", "chemically_moist", "wet", "chemically_wet",
		"standing_water", "frost", "slush", "snow", "ice", "no_report")
	surfaceStatuses = names("other", "error", "dry", "trace_moisture", "wet", "chemically_wet", "ice_warning",
		"ice_watch", "snow_warning", "snow_watch", "absorption", "dew", "frost", "absorption_at_dewpoint")
	surfaceForecasts = names("other", "error", "none", "ice_advisory", "slush_advisory", "freeze_advisory",
		"freeze_hazard", "no_report")
	sensorErrors  = names("other error", "", "no response", "cut cable", "short circuit", "dirty lens")
	sprayerModes  = names("off", "manual", "automatic")
	sprayerErrors = names("other error", "", "generic error", "tank low")
)

// scale multiplies, treating missing and above as no value.
func scale(by float64, missing int64) func(int64) any {
	return func(n int64) any {
		if n >= missing {
			return nil
		}
		return math.Round(float64(n)*by*1000) / 1000
	}
}

func enum(f func(int64) string) func(int64) any { return func(n int64) any { return f(n) } }

// moment is a time in seconds since 1970, of which 0 is none.
func moment(n int64) any {
	if n <= 0 {
		return nil
	}
	return time.Unix(n, 0).UTC().Format(time.RFC3339)
}

func yesNo(yes, no int64) func(int64) any {
	return func(n int64) any {
		if n != yes && n != no {
			return nil
		}
		return n == yes
	}
}

var (
	degrees  = scale(0.1, 1001)
	speed    = scale(0.1, missingCount)
	percent  = scale(1, 101)
	heading  = scale(1, 361)
	tenthsOf = scale(0.1, missingCount)
	whole    = scale(1, missingCount)
	snow     = scale(1, 3001)
	watts    = scale(1, 2049)
	// 0.1 g/m2/s of water is 0.36 mm/h.
	rate = scale(0.36, missingCount)
)

// reading is a stream and where its value comes from: columns of a table,
// best first, or else single objects.
type reading struct {
	stream  string
	columns []int
	single  []string
	conv    func(int64) any // nil for the standard's "missing" codes
}

// sensorTable is a table with a row per sensor. The first is the station's
// main one, and its streams have no number. The streams that the
// weather-station starter pack uses have the names it expects.
type sensorTable struct {
	what         string
	count, entry string
	readings     []reading // the first tells whether the sensor works
}

var weatherTables = []sensorTable{
	{"Wind sensor", ess + ".2.4.7.0", essWind, []reading{
		// Fixed stations of version 1 have averages and gusts alone.
		{"wind_speed", []int{6, 4}, []string{ess + ".2.4.2.0", oldWind + ".2.0"}, speed},
		{"wind_direction", []int{7, 5}, []string{ess + ".2.4.1.0", oldWind + ".1.0"}, heading},
		{"wind_avg_speed", []int{4}, []string{oldWind + ".2.0"}, speed},
		{"wind_avg_direction", []int{5}, []string{oldWind + ".1.0"}, heading},
		{"wind_gust", []int{8}, []string{oldWind + ".41.0"}, speed},
		{"wind_gust_direction", []int{9}, []string{oldWind + ".43.0"}, heading},
		{"wind_situation", []int{10}, []string{ess + ".2.4.3.0"}, enum(windTypes)},
	}},
	{"Temperature sensor", essTemp + ".1.0", essTemp + ".2.1", []reading{
		{"temperature", []int{3}, nil, degrees},
	}},
	{"Humidity sensor", essPrecip + ".15.0", essHumidity, []reading{
		{"humidity", []int{7}, []string{oldPrecip + ".3.0"}, percent},
		{"wet_bulb", []int{9}, []string{essTemp + ".3.0"}, degrees},
		{"dewpoint", []int{10}, []string{essTemp + ".4.0"}, degrees},
	}},
	{"Pressure sensor", ess + ".2.16.1.0", essPressure, []reading{
		{"pressure", []int{7}, []string{oldHeight + ".4.0"}, tenthsOf},
	}},
	{"Precipitation sensor", essPrecip + ".13.0", essPrecipRow, []reading{
		{"precipitation", []int{11}, []string{essPrecip + ".5.0"}, yesNo(1, 2)},
		{"precipitation_type", []int{14}, []string{essPrecip + ".6.0"}, enum(precipTypes)},
		{"precipitation_rate", []int{12}, []string{oldPrecip + ".14.0"}, rate},
		{"precipitation_1h", []int{18}, []string{oldPrecip + ".19.0"}, tenthsOf},
		{"precipitation_3h", []int{19}, []string{oldPrecip + ".20.0"}, tenthsOf},
		{"precipitation_6h", []int{20}, []string{oldPrecip + ".21.0"}, tenthsOf},
		{"precipitation_12h", []int{21}, []string{oldPrecip + ".22.0"}, tenthsOf},
		{"precipitation_24h", []int{22}, []string{oldPrecip + ".23.0"}, tenthsOf},
		{"precipitation_start", []int{16}, []string{essPrecip + ".8.0"}, moment},
		{"precipitation_end", []int{17}, []string{essPrecip + ".9.0"}, moment},
		{"snowfall_rate", []int{13}, []string{oldPrecip + ".15.0"}, rate},
		{"snow_depth", []int{8}, []string{essPrecip + ".2.0"}, snow},
		{"road_snow_depth", []int{9}, []string{essPrecip + ".3.0"}, snow},
		{"road_snow_pack", []int{10}, []string{essPrecip + ".4.0"}, snow},
		{"ice_thickness", []int{15}, []string{essPrecip + ".7.0"}, whole},
	}},
	{"Water level sensor", essPrecip + ".11.0", essLevel, []reading{
		{"water_level", []int{2}, []string{essPrecip + ".1.0"}, whole},
		{"water_level_warning", []int{3}, nil, whole},
	}},
	{"Radiation sensor", essRadiation + ".3.0", essRadiation + ".4.1", []reading{
		{"solar_radiation", []int{9}, []string{oldRadiation + ".18.0"}, watts},
		{"terrestrial_radiation", []int{8}, []string{oldRadiation + ".17.0"}, watts},
		{"total_radiation", []int{10}, []string{oldRadiation + ".25.0"}, watts},
		{"sun_minutes", []int{7}, []string{oldRadiation + ".31.0"}, scale(1, 1441)},
	}},
}

// weatherSingles have no table in any version. essSolarRadiation is left
// out: a day of sun is many times what it can hold.
var weatherSingles = []reading{
	{"temperature_max", nil, []string{essTemp + ".5.0"}, degrees},
	{"temperature_min", nil, []string{essTemp + ".6.0"}, degrees},
	{"cloud_situation", nil, []string{essRadiation + ".1.0"}, enum(cloudTypes)},
	{"cloud_cover", nil, []string{essRadiation + ".5.0"}, scale(1, 9)},
	{"visibility", nil, []string{essVis + ".1.0"}, scale(0.1, 1000001)},
	{"visibility_situation", nil, []string{essVis + ".3.0"}, enum(visibilityTypes)},
	{"co", nil, []string{essAir + ".1.0"}, scale(1, 255)},                               // ppm
	{"co2", nil, []string{essAir + ".13.0"}, whole},                                     // ppm
	{"no", nil, []string{essAir + ".14.0"}, scale(1, 255)},                              // ppb
	{"no2", nil, []string{essAir + ".4.0"}, scale(1, 255)},                              // ppb
	{"so2", nil, []string{essAir + ".5.0"}, whole},                                      // ppb
	{"o3", nil, []string{essAir + ".15.0"}, whole},                                      // ppb
	{"pm10", nil, []string{essAir + ".7.0"}, whole},                                     // µg/m3
	{"pm25", nil, []string{essAir + ".9.0"}, whole},                                     // µg/m3
	{"door_open", nil, []string{essStation + ".1.0"}, yesNo(1, 0)},                      // since version 2, with the next two
	{"battery", nil, []string{essStation + ".2.0"}, percent},                            //
	{"line_voltage", nil, []string{lineVolts}, scale(2, 255)},                           // it holds half of it
	{"friction", nil, []string{essMobile + ".1.0"}, scale(0.01, 101)},                   // on a truck
	{"treatment_amount", nil, []string{essTreat + ".3.0"}, scale(1, 255)},               // kg per lane km
	{"treatment_width", nil, []string{essTreat + ".4.0"}, scale(1, 255)},                // m
	{"sprayer_mode", nil, []string{essTreat + ".18.0", sprayMode2}, enum(sprayerModes)}, // the second in version 2 only
	{"spraying", nil, []string{essTreat + ".8.0"}, yesNo(3, 2)},
	{"sprayings", nil, []string{essTreat + ".12.0"}, scale(1, math.MaxInt64)},
	{"last_sprayed", nil, []string{essTreat + ".14.0"}, moment},
}

// Older objects whose units leave no room for what the air really holds.
// They are read when the station has no newer one.
var oldGases = []reading{
	{"co2", nil, []string{essAir + ".2.0"}, scale(0.001, missingCount)}, // ppb
	{"no", nil, []string{essAir + ".3.0"}, scale(1000, 255)},            // ppm
	{"o3", nil, []string{essAir + ".6.0"}, scale(0.01, 255)},            // parts per hundred billion
}

// The readings of every pavement sensor, as pavement<n>.<stream>.
var pavementReadings = []reading{
	{"surface_temperature", []int{8}, nil, degrees},
	{"temperature", []int{9}, nil, degrees},
	{"freeze_point", []int{13}, nil, degrees},
	{"water_depth", []int{16}, nil, tenthsOf}, // mm, or ice
	{"water_depth", []int{10}, nil, scale(1, 255)},
	{"salinity", []int{11}, nil, scale(0.001, missingCount)}, // percent
	{"conductivity", []int{17}, nil, tenthsOf},               // mS/cm
	{"black_ice", []int{14}, nil, yesNo(3, 2)},
	{"condition", []int{22}, nil, enum(surfaceConditions)}, // version 4
	{"condition", []int{7}, nil, enum(surfaceStatuses)},
	{"forecast", []int{23}, nil, enum(surfaceForecasts)},
	{"friction", []int{24}, nil, scale(0.01, 101)},
	{"ice_percentage", []int{27}, nil, percent},
}

const (
	pavementNew      = essPavement + ".22" // pavementSensorSurfaceCondition, version 4
	pavementOld      = essPavement + ".7"  // essSurfaceStatus
	pavementLocation = essPavement + ".2"
	pavementError    = essPavement + ".15"
	subLocation      = essSub + ".2"

	sprayMode2, sprayMode3       = essTreat + ".6.0", essTreat + ".18.0"
	sprayCommand2, sprayCommand3 = essTreat + ".7.0", essTreat + ".19.0"
	sprayError                   = essTreat + ".16.0"
)

// mostSensors is how many of a kind are read.
const mostSensors = 32

func rowOf(entry string, column, row int) string { return fmt.Sprintf("%s.%d.%d", entry, column, row) }

func (r reading) at(entry string, row int) (out []string) {
	for _, c := range r.columns {
		out = append(out, rowOf(entry, c, row))
	}
	return out
}

// put stores the value of the first object that has one. It returns whether
// the station has any of them.
func (r reading) put(v values, oids []string, stream string, out map[string]any) (has bool) {
	for _, o := range oids {
		if n, ok := v.num(o); ok {
			has = true
			if x := r.conv(n); x != nil {
				if _, done := out[stream]; !done {
					out[stream] = x
				}
				return true
			}
		}
	}
	return has
}

// ReadWeather reads an environmental sensor station: wind (m/s and
// degrees), temperatures (°C), humidity (%), pressure (hPa), visibility
// (m), precipitation (mm/h and mm), snow and water depths (cm), radiation
// (W/m2) and air quality, and for each sensor in the road its temperatures,
// water or ice depth (mm), friction and condition. The second sensor of a
// kind has _2 after its streams' names, and so on. faults has a line for
// each thing that is wrong, and fault_count their number.
func (c *Client) ReadWeather() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// How many sensors there are tells which objects to ask for: every one
	// that the station lacks costs a round trip the first time.
	ask := []string{pavementCount, subCount, ess + ".2.1.1.0", ess + ".2.1.2.0"}
	for _, t := range weatherTables {
		ask = append(ask, t.count)
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, []error{err}
	}
	found := len(v) > 0
	out := map[string]any{}
	var faults []string
	ask = nil
	for _, r := range weatherSingles {
		ask = append(ask, r.single...)
	}
	for _, t := range weatherTables {
		n := t.rows(v)
		for _, r := range t.readings {
			for i := 1; i <= n; i++ {
				ask = append(ask, r.at(t.entry, i)...)
			}
			if n == 0 {
				ask = append(ask, r.single...)
			}
		}
	}
	mobile := stationCategory(v) == 4
	if mobile {
		ask = append(ask, mobileObjects(v)...)
	}
	ask = append(ask, stationStatus, sprayError)
	slices.Sort(ask)
	w, err := c.get(slices.Compact(ask)...)
	if err != nil {
		return nil, []error{err}
	}
	found = found || len(w) > 0

	// What the tables lack may be in the older objects, and a table can be
	// there without its count.
	ask = nil
	for _, t := range weatherTables {
		n := t.rows(v)
		_, counted := v.num(t.count)
		had := false
		for i := 1; i <= n; i++ {
			for k, r := range t.readings {
				stream := r.stream
				if i > 1 {
					stream = fmt.Sprintf("%s_%d", stream, i)
				}
				has := r.put(w, r.at(t.entry, i), stream, out)
				if _, ok := out[stream]; k == 0 && has && !ok {
					faults = append(faults, fmt.Sprintf("%s %d: no reading", t.what, i))
				}
				if i == 1 && !has {
					ask = append(ask, r.single...)
				}
			}
		}
		for _, r := range t.readings {
			if n == 0 {
				had = r.put(w, r.single, r.stream, out) || had
			}
		}
		if n == 0 && !had && !counted {
			for _, r := range t.readings {
				ask = append(ask, r.at(t.entry, 1)...)
			}
		}
	}
	for _, r := range weatherSingles {
		r.put(w, r.single, r.stream, out)
	}
	for _, r := range oldGases {
		if _, ok := out[r.stream]; !ok {
			ask = append(ask, r.single...)
		}
	}
	slices.Sort(ask)
	x, err := c.get(slices.Compact(ask)...)
	if err != nil {
		return nil, []error{err}
	}
	found = found || len(x) > 0
	if !found {
		clear(c.missing)
		return nil, []error{errors.New("the device answers but has no weather readings (NTCIP 1204)")}
	}
	for _, t := range weatherTables {
		for _, r := range t.readings {
			r.put(x, append(r.at(t.entry, 1), r.single...), r.stream, out)
		}
	}
	for _, r := range oldGases {
		r.put(x, r.single, r.stream, out)
	}
	calm(out)
	if mobile {
		putMobile(v, w, out)
	}
	switch n, _ := w.num(stationStatus); n {
	case 1:
		faults = append(faults, "Station: watchdog failure")
	case 2:
		faults = append(faults, "Station: trouble with the power")
	case 3:
		faults = append(faults, "Station: a sensor fails")
	}
	if n, ok := w.num(lineVolts); ok && n == 0 {
		faults = append(faults, "Station: no line power")
	}
	if n, ok := w.num(sprayError); ok && sprayerErrors(n) != "" {
		faults = append(faults, "Sprayer: "+sprayerErrors(n))
	}
	if err := c.readPavement(v, out, &faults); err != nil {
		return out, []error{err}
	}
	roadRisk(out)
	out["faults"], out["fault_count"] = strings.Join(faults, "\n"), float64(len(faults))
	return out, nil
}

var (
	frozen   = []any{"ice", "ice_warning", "snow", "snow_warning", "slush", "frost", "freeze_hazard"}
	freezing = []any{"ice_watch", "snow_watch", "ice_advisory", "slush_advisory", "freeze_advisory"}
	damp     = []any{"moist", "chemically_moist", "trace_moisture", "wet", "chemically_wet", "standing_water", "dew"}
)

// roadRisk sums up the road sensors in streams that an alarm can watch,
// since the words for a road's condition differ between versions: road_icy
// when one sees anything frozen, road_ice_risk also when one is about to,
// and the lowest surface temperature.
func roadRisk(out map[string]any) {
	known, icy, risk, coldest := false, false, false, math.Inf(1)
	for i := 1; i <= mostSensors; i++ {
		get := func(stream string) any { return out[fmt.Sprintf("pavement%d.%s", i, stream)] }
		condition, forecast, black := get("condition"), get("forecast"), get("black_ice")
		surface, has := get("surface_temperature").(float64)
		if has {
			coldest = min(coldest, surface)
		}
		known = known || condition != nil && condition != "error" && condition != "no_report" || black != nil
		icy = icy || slices.Contains(frozen, condition) || forecast == "freeze_hazard" || black == true
		freeze, ok := get("freeze_point").(float64)
		risk = risk || slices.Contains(freezing, condition) || slices.Contains(freezing, forecast) ||
			has && ok && slices.Contains(damp, condition) && surface <= freeze+1
	}
	if known {
		out["road_icy"], out["road_ice_risk"] = icy, icy || risk
	}
	if !math.IsInf(coldest, 1) {
		out["road_surface_min"] = coldest
	}
}

func (t sensorTable) rows(v values) int {
	n, _ := v.num(t.count)
	return int(min(max(n, 0), mostSensors))
}

// calm leaves out directions that aren't: 0 means calm at no speed, but
// "light and variable" at any other, and would read as north.
func calm(out map[string]any) {
	for stream, d := range out {
		if !strings.HasPrefix(stream, "wind_") || !strings.Contains(stream, "direction") || d != 0.0 {
			continue
		}
		of := strings.Replace(stream, "gust_direction", "gust", 1)
		of = strings.Replace(of, "direction", "speed", 1)
		if s, ok := out[of].(float64); ok && s > 0 {
			delete(out, stream)
		}
	}
}

func (c *Client) readPavement(v values, out map[string]any, faults *[]string) error {
	count := func(oid string) int { n, _ := v.num(oid); return int(min(max(n, 0), mostSensors)) }
	pavement, sub := count(pavementCount), count(subCount)
	var ask []string
	for i := 1; i <= pavement; i++ {
		for _, r := range pavementReadings {
			ask = append(ask, r.at(essPavement, i)...)
		}
		ask = append(ask, fmt.Sprintf("%s.%d", pavementError, i))
	}
	for i := 1; i <= sub; i++ {
		for column := 5; column <= 8; column++ {
			ask = append(ask, rowOf(essSub, column, i))
		}
	}
	p, err := c.get(ask...)
	if err != nil {
		return err
	}
	type fault struct{ what, location, state string }
	var bad []fault
	for i := 1; i <= pavement; i++ {
		for _, r := range pavementReadings {
			r.put(p, r.at(essPavement, i), fmt.Sprintf("pavement%d.%s", i, r.stream), out)
		}
		n, ok := p.num(fmt.Sprintf("%s.%d", pavementError, i))
		if ok {
			out[fmt.Sprintf("pavement%d.sensor", i)] = cmp.Or(sensorErrors(n), "ok")
		}
		if ok && sensorErrors(n) != "" {
			bad = append(bad, fault{fmt.Sprintf("Road sensor %d", i), fmt.Sprintf("%s.%d", pavementLocation, i), sensorErrors(n)})
		}
	}
	for i := 1; i <= sub; i++ {
		name := fmt.Sprintf("subsurface%d.", i)
		moisture, failure := 7, 8
		if _, ok := p.num(rowOf(essSub, 8, i)); !ok {
			moisture, failure = 6, 7 // version 2 numbered them so
		}
		reading{conv: degrees}.put(p, []string{rowOf(essSub, 5, i)}, name+"temperature", out)
		reading{conv: percent}.put(p, []string{rowOf(essSub, moisture, i)}, name+"moisture", out)
		n, ok := p.num(rowOf(essSub, failure, i))
		if ok {
			out[name+"sensor"] = cmp.Or(sensorErrors(n), "ok")
		}
		if ok && sensorErrors(n) != "" {
			bad = append(bad, fault{fmt.Sprintf("Subsurface sensor %d", i), fmt.Sprintf("%s.%d", subLocation, i), sensorErrors(n)})
		}
	}
	ask = nil
	for _, f := range bad {
		ask = append(ask, f.location)
	}
	if p, err = c.get(ask...); err != nil {
		return err
	}
	for _, f := range bad {
		if b, _ := p.bytes(f.location); strings.TrimSpace(decodeText(b)) != "" {
			f.what += " (" + strings.TrimSpace(decodeText(b)) + ")"
		}
		*faults = append(*faults, f.what+": "+f.state)
	}
	return nil
}
