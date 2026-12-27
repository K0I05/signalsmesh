package roadcast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// SetupKey is the server attribute that holds a Setup.
const SetupKey = "road_forecast"

// Where the weather of a forecast comes from.
const (
	Public  = "public"  // the public weather forecast
	Station = "station" // what the station measured alone
)

// Setup is what people set to have a station's road forecast.
type Setup struct {
	Enabled bool    `json:"enabled"`
	Weather string  `json:"weather,omitempty"` // Public, which is usual, or Station
	Sensor  int     `json:"sensor,omitempty"`  // number of the road sensor, 1 if 0
	Surface string  `json:"surface,omitempty"` // asphalt, which is usual, or concrete
	Bridge  bool    `json:"bridge,omitempty"`
	SkyView float64 `json:"skyView,omitempty"` // share of the sky that is open, 1 if 0
	Traffic float64 `json:"traffic,omitempty"` // 1 is usual
	// Salt says whether the road is salted and ploughed in winter: yes, no,
	// or empty to learn it from the readings.
	Salt string `json:"salt,omitempty"`
	// BelowDepth is how deep the sensor below the road is, in m; 0.4 if 0.
	BelowDepth float64 `json:"belowDepth,omitempty"`
	// Streams names the streams of a station that calls them differently.
	Streams map[string]string `json:"streams,omitempty"`
}

// What a forecast reads, for Setup.Streams. FreezePoint and the rest are
// those of the road.
const (
	RoleRoad      = "road"
	RoleCondition = "condition"
	RoleDepth     = "depth"
	RoleFreezes   = "freezePoint"
	RoleGrip      = "grip"
	RoleBelow     = "below"
	RoleAir       = "air"
	RoleDew       = "dew"
	RoleHumidity  = "humidity"
	RoleWind      = "wind"
	RoleCloud     = "cloud"
	RoleSolar     = "solar"
	RolePrecip    = "precip"
	RoleKind      = "precipType"
)

// roles and the streams that they are in, the best first. %d is the sensor.
var roles = map[string][]string{
	RoleRoad:      {"pavement%d.surface_temperature"},
	RoleCondition: {"pavement%d.condition"},
	RoleDepth:     {"pavement%d.water_depth"},
	RoleFreezes:   {"pavement%d.freeze_point"},
	RoleGrip:      {"pavement%d.friction"},
	RoleBelow:     {"subsurface%d.temperature"},
	RoleAir:       {"temperature"},
	RoleDew:       {"dewpoint"},
	RoleHumidity:  {"humidity"},
	RoleWind:      {"wind_avg_speed", "wind_speed"},
	RoleCloud:     {"cloud_cover"},
	RoleSolar:     {"solar_radiation"},
	RolePrecip:    {"precipitation_rate"},
	RoleKind:      {"precipitation_type"},
}

// ParseSetup reads a Setup and checks it.
func ParseSetup(b []byte) (Setup, error) {
	s := Setup{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return Setup{}, fmt.Errorf(`%s must be like {"enabled": true, "weather": "public", "sensor": 1, "surface": "asphalt", "bridge": false}`, SetupKey)
	}
	switch {
	case s.Weather != "" && s.Weather != Public && s.Weather != Station:
		return s, fmt.Errorf("%s: weather must be %s or %s", SetupKey, Public, Station)
	case s.Sensor < 0 || s.Sensor > 99:
		return s, fmt.Errorf("%s: sensors are numbered 1 to 99", SetupKey)
	case s.Surface != "" && s.Surface != "asphalt" && s.Surface != "concrete":
		return s, fmt.Errorf("%s: surface must be asphalt or concrete", SetupKey)
	case s.Salt != "" && s.Salt != "yes" && s.Salt != "no":
		return s, fmt.Errorf("%s: salt must be yes or no; leave it out to learn it from the readings", SetupKey)
	case s.SkyView != 0 && (s.SkyView < 0.1 || s.SkyView > 1):
		return s, fmt.Errorf("%s: skyView must be 0.1 to 1", SetupKey)
	case s.BelowDepth < 0 || s.BelowDepth > 5:
		return s, fmt.Errorf("%s: belowDepth must be 0 to 5 m", SetupKey)
	case s.Traffic < 0 || s.Traffic > 5:
		return s, fmt.Errorf("%s: traffic must be 0 to 5", SetupKey)
	}
	for role, stream := range s.Streams {
		if _, ok := roles[role]; !ok || strings.TrimSpace(stream) == "" {
			return s, fmt.Errorf("%s: streams has no %q", SetupKey, role)
		}
	}
	return s, nil
}

// Road is the road at a place.
func (s Setup) Road(lat, lon float64) Road {
	r := Road{Lat: lat, Lon: lon, Concrete: s.Surface == "concrete", Bridge: s.Bridge, SkyView: s.SkyView, Traffic: s.Traffic}
	if r.Traffic == 0 {
		r.Traffic = 1
	}
	switch s.Salt {
	case "":
		r.Crew = Learned
	case "yes":
		r.Crew = 1
	}
	return r
}

// streams of a role, the best first.
func (s Setup) streams(role string) []string {
	if v := s.Streams[role]; v != "" {
		return []string{v}
	}
	var out []string
	for _, n := range roles[role] {
		if strings.Contains(n, "%d") {
			n = fmt.Sprintf(n, max(s.Sensor, 1))
		}
		out = append(out, n)
	}
	return out
}

// Reads lists the streams that a forecast reads.
func (s Setup) Reads() []string {
	var out []string
	for role := range roles {
		out = append(out, s.streams(role)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Reading makes a reading from the values of streams.
func (s Setup) Reading(num func(stream string) *float64, txt func(stream string) string) Reading {
	n := func(role string, low, high float64) *float64 {
		for _, stream := range s.streams(role) {
			if v := num(stream); v != nil && *v >= low && *v <= high {
				return v
			}
		}
		return nil
	}
	word := func(role string) string {
		for _, stream := range s.streams(role) {
			if v := txt(stream); v != "" {
				return v
			}
		}
		return ""
	}
	r := Reading{Air: n(RoleAir, -70, 60), Dew: n(RoleDew, -90, 40), Wind: n(RoleWind, 0, 90), Solar: n(RoleSolar, 0, 1500), Precip: n(RolePrecip, 0, 300),
		Road: n(RoleRoad, -60, 90), Depth: n(RoleDepth, 0, 100), FreezesAt: n(RoleFreezes, -60, 1), Below: n(RoleBelow, -50, 60), BelowDepth: s.BelowDepth,
		Condition: conditions[strings.ToLower(word(RoleCondition))]}
	if r.BelowDepth == 0 {
		r.BelowDepth = belowDepth
	}
	if r.Dew == nil && r.Air != nil {
		if h := n(RoleHumidity, 1, 100); h != nil {
			v := DewPoint(*r.Air, *h)
			r.Dew = &v
		}
	}
	if v := n(RoleCloud, 0, 8); v != nil { // eighths of the sky
		c := *v / 8
		r.Cloud = &c
	}
	if v := n(RoleGrip, 0, 100); v != nil && !math.IsNaN(*v) {
		g := *v
		if g > 1.2 { // in percent
			g /= 100
		}
		r.Grip = &g
	}
	if kind := strings.ToLower(word(RoleKind)); kind != "" {
		snows := strings.HasPrefix(kind, "snow")
		if snows || strings.HasPrefix(kind, "rain") || strings.HasPrefix(kind, "frozen") {
			r.Snowing = &snows
		}
	}
	return r
}

// belowDepth is taken for a sensor below the road of which nobody told how
// deep it is; 40 to 45 cm is usual.
const belowDepth = 0.4

// conditions are the words of stations, among them those of all versions of
// NTCIP 1204. What does not tell is left out.
var conditions = map[string]string{
	"dry": Dry, "moist": Moist, "damp": Moist, "chemically_moist": Moist, "trace_moisture": Moist, "absorption": Moist, "dew": Moist, "absorption_at_dewpoint": Moist,
	"wet": Wet, "chemically_wet": Wet, "standing_water": Wet,
	"slush": Slush, "snow": Snow, "snow_warning": Snow, "snow_watch": Slush,
	"frost": Frost, "ice_watch": Frost, // a thin film that freezes
	"ice": Ice, "ice_warning": Ice, "black_ice": Ice,
}
