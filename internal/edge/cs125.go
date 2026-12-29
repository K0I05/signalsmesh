package edge

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The messages of the Campbell Scientific CS125 present weather and
// visibility sensor, and of the CS120A, which measures visibility alone. A
// message is texts with spaces between them, then a checksum:
//
//	STX 5 0 0 12 20880 M 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0.00 0 24.1 -99 CAFA ETX CR LF

// crcCCITT is the checksum of its messages and commands: CRC-16 with the
// polynomial 1021 that starts from 0.
func crcCCITT(s string) uint16 {
	var c uint16
	for i := range len(s) {
		c ^= uint16(s[i]) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// cs125Poll asks the sensor with this ID for a message.
func cs125Poll(id int) string {
	s := fmt.Sprintf("POLL:%d:0", id)
	return fmt.Sprintf("%s:%04X:\r\n", s, crcCCITT(s))
}

var (
	cs125Lens  = []string{"", "signal out of range, or something in front", "slightly dirty", "dirty"}
	cs125Temp  = []string{"", "too cold", "too hot", "no sensor"}
	cs125Fault = []string{"", "failed"}
)

// cs125Alarms are the system alarms of the full messages, in order, with what
// each number means. The CS120A's own message has the first ten.
var cs125Alarms = []struct {
	name string
	is   []string
}{
	{"light source", []string{"", "too weak", "too strong"}},
	{"light source lens", cs125Lens},
	{"light source temperature", cs125Temp},
	{"detector lens", cs125Lens},
	{"detector temperature", cs125Temp},
	{"detector", []string{"", "blinded by light"}},
	{"hood temperature", cs125Temp},
	{"", nil}, // the outside temperature: many have no such sensor
	{"memory", []string{"", "wrong checksum of the program", "wrong checksum of the settings", "settings restored from the copy", "settings lost, needs calibration"}},
	{"reading the memory", cs125Fault},
	{"writing the memory", cs125Fault},
	{"particles", []string{"", "more than it can count"}},
}

const noTempSensor = 3

// cs125ID is whose message this is, or -1.
func cs125ID(msg string) int {
	f := strings.Fields(msg)
	if len(f) < 2 {
		return -1
	}
	id, err := strconv.Atoi(f[1])
	if err != nil {
		return -1
	}
	return id
}

// parseCS125 turns what stands between STX and ETX into readings.
func parseCS125(msg string) (map[string]any, error) {
	msg = strings.TrimSpace(msg)
	cut := strings.LastIndexByte(msg, ' ')
	if cut < 0 {
		return nil, fmt.Errorf("not a message of a CS125: %.60q", msg)
	}
	body, sum := strings.TrimRight(msg[:cut], " "), msg[cut+1:]
	if want, err := strconv.ParseUint(sum, 16, 16); err != nil || len(sum) != 4 || uint16(want) != crcCCITT(body) {
		return nil, errors.New("a message with a wrong checksum: look at the wiring and the speed of the line")
	}
	f := strings.Fields(body)
	bad := fmt.Errorf("can't read the message %.80q", body)
	at := 0
	next := func() string {
		if at >= len(f) {
			at++
			return ""
		}
		at++
		return f[at-1]
	}
	number := func() float64 {
		n, err := strconv.ParseFloat(next(), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			at = len(f) + 1 // shows below
			return 0
		}
		return n
	}
	kind := number()
	if at > len(f) || kind != math.Trunc(kind) || kind < 0 || kind > 11 {
		return nil, fmt.Errorf("the sensor sends message %.10q; set it to one of its own messages 0 to 11, best 5", f[0])
	}
	number() // its ID
	out := map[string]any{"sensor_status": number()}
	size := int(kind) % 3 // basic, partial or full
	if size > 0 {
		number() // seconds between messages
	}
	visibility := number()
	switch next() {
	case "M":
	case "F":
		visibility = math.Round(visibility * 0.3048)
	default:
		return nil, bad
	}
	out["visibility"] = visibility
	if size == 2 {
		number() // minutes of the average
	}
	alarms := 0
	if size > 0 {
		number() // the two alarms that people set in the sensor
		number()
	}
	if size == 2 {
		if alarms = 12; kind == 2 {
			alarms = 10
		}
	}
	var faults []string
	outside := true
	for i := range alarms {
		n := int(number())
		a := cs125Alarms[i]
		switch {
		case n == 0:
		case a.name == "":
			outside = n != noTempSensor
		case n > 0 && n < len(a.is):
			faults = append(faults, a.name+" "+a.is[n])
		default:
			faults = append(faults, fmt.Sprintf("%s: fault %d", a.name, n))
		}
	}
	if at > len(f) {
		return nil, bad
	}
	if size == 2 {
		out["sensor_faults"] = "none"
		if len(faults) > 0 {
			out["sensor_faults"] = strings.Join(faults, ", ")
		}
	}
	if kind < 3 {
		return out, nil // sees no weather
	}
	rest := f[at:]
	if size > 0 { // particles and rate before the codes, temperature and humidity after
		if len(rest) < 5 {
			return nil, bad
		}
		var v [4]float64
		for i, s := range []string{rest[0], rest[1], rest[len(rest)-2], rest[len(rest)-1]} {
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, bad
			}
			v[i] = n
		}
		if v[0] >= 0 { // -99 in the first minute, or when it can't
			out["particles"] = v[0]
		}
		if v[1] >= 0 {
			out["precipitation_rate"] = v[1]
		}
		if outside && v[2] > -99 {
			out["temperature"] = v[2]
		}
		if v[3] >= 0 {
			out["humidity"] = v[3]
		}
		rest = rest[2 : len(rest)-2]
	}
	// The codes: one or two numbers (the general one comes first), letters.
	code, letters := -1, []string{}
	for _, s := range rest {
		if n, err := strconv.Atoi(s); err == nil {
			code = n
		} else {
			letters = append(letters, s)
		}
	}
	if len(letters) > 0 {
		out["weather_metar"] = strings.Join(letters, " ")
	}
	if code < 0 && len(letters) == 0 {
		return nil, bad
	}
	if code >= 0 {
		out["weather_code"] = float64(code)
		w, ok := presentWeather[code]
		if !ok {
			w = weather{fmt.Sprintf("code_%d", code), "unknown"}
		}
		out["weather"], out["precipitation_type"], out["precipitation"] = w.name, w.precipitation, w.precipitation != "none"
	}
	return out, nil
}

type weather struct {
	name          string
	precipitation string // as weather stations with NTCIP 1204 call it
}

// presentWeather has the codes of the sensor, which are those of table 4680
// of the WMO.
var presentWeather = map[int]weather{
	0: {"clear", "none"}, 4: {"haze", "none"}, 5: {"thick_haze", "none"}, 10: {"mist", "none"},
	20: {"fog_past_hour", "none"}, 21: {"precipitation_past_hour", "none"}, 22: {"drizzle_past_hour", "none"},
	23: {"rain_past_hour", "none"}, 24: {"snow_past_hour", "none"}, 25: {"freezing_rain_past_hour", "none"},
	30: {"fog", "none"}, 31: {"fog_patches", "none"}, 32: {"fog_clearing", "none"}, 33: {"fog", "none"}, 34: {"fog_thickening", "none"},
	35: {"freezing_fog", "none"},
	40: {"precipitation", "unknown"}, 41: {"precipitation", "moderate"}, 42: {"heavy_precipitation", "heavy"},
	50: {"drizzle", "rain_slight"}, 51: {"drizzle_slight", "rain_slight"}, 52: {"drizzle_moderate", "rain_moderate"}, 53: {"drizzle_heavy", "rain_heavy"},
	54: {"freezing_drizzle_slight", "frozen_slight"}, 55: {"freezing_drizzle_moderate", "frozen_moderate"}, 56: {"freezing_drizzle_heavy", "frozen_heavy"},
	57: {"drizzle_and_rain_slight", "rain_slight"}, 58: {"drizzle_and_rain_moderate", "rain_moderate"},
	60: {"rain", "rain_moderate"}, 61: {"rain_slight", "rain_slight"}, 62: {"rain_moderate", "rain_moderate"}, 63: {"rain_heavy", "rain_heavy"},
	64: {"freezing_rain_slight", "frozen_slight"}, 65: {"freezing_rain_moderate", "frozen_moderate"}, 66: {"freezing_rain_heavy", "frozen_heavy"},
	67: {"rain_and_snow_slight", "snow_slight"}, 68: {"rain_and_snow_moderate", "snow_moderate"},
	70: {"snow", "snow_moderate"}, 71: {"snow_slight", "snow_slight"}, 72: {"snow_moderate", "snow_moderate"}, 73: {"snow_heavy", "snow_heavy"},
	74: {"ice_pellets_slight", "frozen_slight"}, 75: {"ice_pellets_moderate", "frozen_moderate"}, 76: {"ice_pellets_heavy", "frozen_heavy"},
	77: {"snow_grains", "snow_slight"},
	80: {"showers", "unknown"}, 81: {"rain_showers_slight", "rain_slight"}, 82: {"rain_showers_moderate", "rain_moderate"},
	83: {"rain_showers_heavy", "rain_heavy"}, 84: {"rain_showers_violent", "rain_heavy"},
	85: {"snow_showers_slight", "snow_slight"}, 86: {"snow_showers_moderate", "snow_moderate"}, 87: {"snow_showers_heavy", "snow_heavy"},
	89: {"hail", "frozen_heavy"},
}
