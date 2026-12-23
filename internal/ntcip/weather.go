package ntcip

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// NTCIP 1204 objects. Version 4 moved most readings into tables, one row
// per sensor; older stations have single objects for them.
const (
	essWind      = ess + ".2.4.8.1"    // windSensorEntry
	essTemp      = ess + ".2.5"        // essNtcipTemperature
	essPrecip    = ess + ".2.6"        // essNtcipPrecip
	essPrecipRow = essPrecip + ".14.1" // precipitationSensorEntry
	essHumidity  = essPrecip + ".16.1" // humiditySensorEntry
	essPressure  = ess + ".2.16.2.1"   // essPressureSensorEntry
	essVis       = ess + ".2.8"        // essNtcipVisibility
	essPavement  = ess + ".2.9.2.1"    // essPavementSensorEntry
	essSub       = ess + ".2.9.4.1"    // essSubSurfaceSensorEntry
	essStation   = ess + ".2.15"       // essNtcipInstrumentation

	oldWind   = ess + ".1.11" // essBufrWind
	oldPrecip = ess + ".1.13" // essBufrPrecip
	oldHeight = ess + ".1.7"  // essBufrLocationVertical
)

var (
	precipTypes = names("other", "unknown", "none", "slight", "moderate", "heavy", "snow_slight", "snow_moderate",
		"snow_heavy", "rain_slight", "rain_moderate", "rain_heavy", "frozen_slight", "frozen_moderate", "frozen_heavy")
	visibilityTypes = names("other", "unknown", "clear", "fog", "patchy_fog", "blowing_snow", "smoke", "sea_spray",
		"vehicle_spray", "blowing_dust", "sun_glare", "insects")
	surfaceConditions = names("other", "error", "dry", "moist", "chemically_moist", "wet", "chemically_wet",
		"standing_water", "frost", "slush", "snow", "ice", "no_report")
	surfaceStatuses = names("other", "error", "dry", "trace_moisture", "wet", "chemically_wet", "ice_warning",
		"ice_watch", "snow_warning", "snow_watch", "absorption", "dew", "frost", "absorption_at_dewpoint")
)

// field is one reading: where to look for it, newest object first, and
// how to turn the raw number into the stream's value. conv returns nil
// for the standard's "missing" codes.
type field struct {
	stream string
	oids   []string
	conv   func(int64) any
}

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

var (
	degrees = scale(0.1, 1001)
	speed   = scale(0.1, missingCount)
	percent = scale(1, 101)
	heading = scale(1, 361)
	depth   = scale(0.1, missingCount)
)

// The first row of each table is the station's main sensor. Streams that
// the weather-station starter pack uses have the names it expects.
var weatherFields = []field{
	{"wind_speed", []string{essWind + ".6.1", ess + ".2.4.2.0", essWind + ".4.1", oldWind + ".2.0"}, speed},
	{"wind_direction", []string{essWind + ".7.1", ess + ".2.4.1.0", essWind + ".5.1", oldWind + ".1.0"}, heading},
	{"wind_avg_speed", []string{essWind + ".4.1", oldWind + ".2.0"}, speed},
	{"wind_avg_direction", []string{essWind + ".5.1", oldWind + ".1.0"}, heading},
	{"wind_gust", []string{essWind + ".8.1", oldWind + ".41.0"}, speed},
	{"wind_gust_direction", []string{essWind + ".9.1", oldWind + ".43.0"}, heading},
	{"temperature", []string{essTemp + ".2.1.3.1"}, degrees},
	{"dewpoint", []string{essHumidity + ".10.1", essTemp + ".4.0"}, degrees},
	{"wet_bulb", []string{essHumidity + ".9.1", essTemp + ".3.0"}, degrees},
	{"humidity", []string{essHumidity + ".7.1", oldPrecip + ".3.0"}, percent},
	{"pressure", []string{essPressure + ".7.1", oldHeight + ".4.0"}, scale(0.1, missingCount)},
	{"visibility", []string{essVis + ".1.0"}, scale(0.1, 1000001)},
	{"visibility_situation", []string{essVis + ".3.0"}, enum(visibilityTypes)},
	{"precipitation", []string{essPrecipRow + ".11.1", essPrecip + ".5.0"}, func(n int64) any {
		if n != 1 && n != 2 {
			return nil
		}
		return n == 1
	}},
	{"precipitation_type", []string{essPrecipRow + ".14.1", essPrecip + ".6.0"}, enum(precipTypes)},
	// 0.1 g/m2/s of water is 0.36 mm/h.
	{"precipitation_rate", []string{essPrecipRow + ".12.1", oldPrecip + ".14.0"}, scale(0.36, missingCount)},
	{"precipitation_1h", []string{essPrecipRow + ".18.1", oldPrecip + ".19.0"}, scale(0.1, missingCount)},
	{"door_open", []string{essStation + ".1.0"}, func(n int64) any { return n == 1 }},
	{"battery", []string{essStation + ".2.0"}, percent},
}

// pavementFields are read for every pavement sensor, as pavement<n>.<stream>.
var pavementFields = []field{
	{"surface_temperature", []string{essPavement + ".8"}, degrees},
	{"temperature", []string{essPavement + ".9"}, degrees},
	{"freeze_point", []string{essPavement + ".13"}, degrees},
	{"water_depth", []string{essPavement + ".16"}, depth},
	{"friction", []string{essPavement + ".24"}, scale(0.01, 101)},
}

const (
	pavementNew = essPavement + ".22" // pavementSensorSurfaceCondition, version 4
	pavementOld = essPavement + ".7"  // essSurfaceStatus
)

// ReadWeather reads an environmental sensor station: wind (m/s and
// degrees), temperatures (°C), humidity (%), pressure (hPa), visibility
// (m), precipitation (mm/h and mm), and for each sensor in the road its
// temperatures, water or ice depth (mm), friction and condition.
func (c *Client) ReadWeather() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ask []string
	for _, f := range weatherFields {
		for _, o := range f.oids {
			if !slices.Contains(ask, o) {
				ask = append(ask, o)
			}
		}
	}
	v, err := c.get(append(ask, ess+".2.9.1.0", ess+".2.9.3.0")...)
	if err != nil {
		return nil, []error{err}
	}
	if len(v) == 0 {
		clear(c.missing)
		return nil, []error{errors.New("the device answers but has no weather readings (NTCIP 1204)")}
	}
	out := map[string]any{}
	for _, f := range weatherFields {
		f.put(v, "", "", out)
	}
	// Direction 0 means calm at no speed, but "light and variable" at any
	// other: then there is no direction, and 0 would read as north.
	for _, w := range [][2]string{{"wind_speed", "wind_direction"}, {"wind_avg_speed", "wind_avg_direction"},
		{"wind_gust", "wind_gust_direction"}} {
		if s, ok := out[w[0]].(float64); ok && s > 0 && out[w[1]] == 0.0 {
			delete(out, w[1])
		}
	}
	if err := c.readPavement(v, out); err != nil {
		return out, []error{err}
	}
	return out, nil
}

func (c *Client) readPavement(v values, out map[string]any) error {
	pavement, _ := v.num(ess + ".2.9.1.0")
	sub, _ := v.num(ess + ".2.9.3.0")
	for i := 1; i <= int(pavement); i++ {
		row, name := "."+strconv.Itoa(i), fmt.Sprintf("pavement%d.", i)
		ask := []string{pavementNew + row, pavementOld + row}
		for _, f := range pavementFields {
			ask = append(ask, f.oids[0]+row)
		}
		p, err := c.get(ask...)
		if err != nil {
			return err
		}
		for _, f := range pavementFields {
			f.put(p, name, row, out)
		}
		if n, ok := p.num(pavementNew + row); ok {
			out[name+"condition"] = surfaceConditions(n)
		} else if n, ok := p.num(pavementOld + row); ok {
			out[name+"condition"] = surfaceStatuses(n)
		}
	}
	var ask []string
	for i := 1; i <= int(sub); i++ {
		ask = append(ask, fmt.Sprintf("%s.5.%d", essSub, i))
	}
	s, err := c.get(ask...)
	if err != nil {
		return err
	}
	for i, o := range ask {
		field{"temperature", []string{o}, degrees}.put(s, fmt.Sprintf("subsurface%d.", i+1), "", out)
	}
	return nil
}

// put stores the field's value from the first object that has one.
func (f field) put(v values, prefix, row string, out map[string]any) {
	for _, o := range f.oids {
		if n, ok := v.num(o + row); ok {
			if x := f.conv(n); x != nil {
				out[prefix+f.stream] = x
				return
			}
		}
	}
}
