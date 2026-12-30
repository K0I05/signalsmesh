package farm

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

const (
	// SetupKey is the server attribute that makes an asset a field.
	SetupKey = "field"
	// AreaKey is the server attribute with its corners, [[lat, lon], ...].
	// It is model.AreaAttribute.
	AreaKey = "area"
	// MostCorners is how many an area may have.
	MostCorners = 2000

	usualTZ = "UTC"
)

// Setup is what the server needs to know about a field.
type Setup struct {
	Enabled bool     `json:"enabled"`
	Crop    string   `json:"crop,omitempty"` // an id of Crops, or other
	Name    string   `json:"cropName,omitempty"`
	Stage   string   `json:"stage,omitempty"`
	StageOn string   `json:"stageOn,omitempty"` // the day it was set
	Some    *float64 `json:"some,omitempty"`    // own limits in °C instead of those of the stage
	Most    *float64 `json:"most,omitempty"`
	Station string   `json:"station,omitempty"` // the device that measures there
	Stream  string   `json:"stream,omitempty"`  // its air temperature in °C, if not one with a usual name
	Low     float64  `json:"low,omitempty"`     // how much colder the lowest spot gets on a clear, calm night, °C
	Weather string   `json:"weather,omitempty"` // the forecast to use; empty chooses
	TZ      string   `json:"tz,omitempty"`
	Since   string   `json:"since,omitempty"` // the first day of the degree days
	Method  string   `json:"method,omitempty"`
	Base    *float64 `json:"base,omitempty"`
	Cap     *float64 `json:"cap,omitempty"`
	Water   *Water   `json:"water,omitempty"`
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("%s: %w", SetupKey, err)
		}
	}
	bad := func(msg string) (Setup, error) { return s, errors.New(SetupKey + ": " + msg) }
	if s.Crop == "" {
		s.Crop = Other
	}
	crop, known := CropOf(s.Crop)
	if !known && s.Crop != Other {
		return bad("crop is not one that we know; use other with limits of your own")
	}
	if s.Stage != "" && known {
		if _, ok := crop.Stage(s.Stage); !ok {
			return bad("stage is not one of this crop")
		}
	}
	if s.TZ == "" {
		s.TZ = usualTZ
	}
	if _, err := time.LoadLocation(s.TZ); err != nil || s.TZ == "Local" {
		return bad("tz is not a time zone, like America/Halifax")
	}
	for name, d := range map[string]string{"stageOn": s.StageOn, "since": s.Since} {
		if d != "" {
			if _, err := time.Parse(time.DateOnly, d); err != nil {
				return bad(name + " is a day, like 2026-05-14")
			}
		}
	}
	within := func(v *float64, low, high float64) bool {
		return v == nil || *v >= low && *v <= high && !math.IsNaN(*v)
	}
	if s.Method == "" {
		s.Method = Average
		if known {
			s.Method = crop.Method
		}
	}
	if s.Base == nil {
		b := 5.0
		if known {
			b = crop.Base
		}
		s.Base = &b
		if s.Cap == nil {
			s.Cap = crop.Cap
		}
	}
	switch {
	case !within(s.Some, -40, 10) || !within(s.Most, -40, 10):
		return bad("limits must be -40 to 10 °C")
	case s.Some != nil && s.Most != nil && *s.Most > *s.Some:
		return bad("the limit for heavy damage is below the one for the first damage")
	case s.Low < 0 || s.Low > 8 || math.IsNaN(s.Low):
		return bad("low must be 0 to 8 °C")
	case !slices.Contains(Methods, s.Method):
		return bad(ErrMethod.Error())
	case !within(s.Base, -10, 25) || !within(s.Cap, 15, 45):
		return bad("base must be -10 to 25 °C and cap 15 to 45 °C")
	case s.Weather != "" && !slices.Contains([]string{roadcast.Public, roadcast.NWS, roadcast.Own}, s.Weather):
		return bad("weather is public, nws or own")
	case len(s.Name) > 100 || len(s.Station) > 100 || len(s.Stream) > 200:
		return bad("a name is too long")
	}
	if s.Water != nil {
		w := *s.Water
		if err := w.check(crop, known); err != nil {
			return bad(err.Error())
		}
		s.Water = &w
	}
	return s, nil
}

// Limits are the temperatures that harm the field now, in °C. Without Some
// there is nothing to watch.
type Limits struct {
	Some *float64 `json:"some,omitempty"`
	Most *float64 `json:"most,omitempty"`
}

// Limits returns those of the crop's stage, or the grower's own.
func (s Setup) Limits() Limits {
	l := Limits{Some: s.Some, Most: s.Most}
	if l.Some != nil {
		return l
	}
	l.Most = nil
	if c, ok := CropOf(s.Crop); ok {
		if st, ok := c.Stage(s.Stage); ok {
			l.Some, l.Most = st.Some, st.Most
		}
	}
	return l
}

// Zone is the time zone of the field.
func (s Setup) Zone() *time.Location {
	if z, err := time.LoadLocation(s.TZ); err == nil {
		return z
	}
	return time.UTC
}

// ParseArea reads the corners of an area.
func ParseArea(raw json.RawMessage) ([][2]float64, error) {
	var a [][2]float64
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, errors.New(AreaKey + " is a list of corners, [[lat, lon], ...]")
	}
	if len(a) < 3 || len(a) > MostCorners {
		return nil, fmt.Errorf("%s needs 3 to %d corners", AreaKey, MostCorners)
	}
	for _, p := range a {
		if !(math.Abs(p[0]) <= 90 && math.Abs(p[1]) <= 180) {
			return nil, fmt.Errorf("%s: [%g, %g] is not [lat, lon] in degrees", AreaKey, p[0], p[1])
		}
	}
	return a, nil
}

const metres = 111194.93 // of a degree of latitude

// Hectares is how big an area is, and Middle its centre of gravity. Areas are
// taken as flat, which is fine for fields.
func Hectares(a [][2]float64) float64 {
	sum, _, _ := gravity(a)
	return math.Abs(sum) / 2 / 10000
}

// Middle returns a place in the middle of an area.
func Middle(a [][2]float64) (lat, lon float64) {
	sum, x, y := gravity(a)
	if math.Abs(sum) < 1 { // all corners in a line
		for _, p := range a {
			lat, lon = lat+p[0]/float64(len(a)), lon+p[1]/float64(len(a))
		}
		return lat, lon
	}
	return a[0][0] + y/(3*sum)/metres, a[0][1] + x/(3*sum)/(metres*math.Cos(a[0][0]*math.Pi/180))
}

func gravity(a [][2]float64) (sum, x, y float64) {
	wide := metres * math.Cos(a[0][0]*math.Pi/180)
	at := func(i int) (float64, float64) {
		p := a[i%len(a)]
		return (p[1] - a[0][1]) * wide, (p[0] - a[0][0]) * metres
	}
	for i := range a {
		x1, y1 := at(i)
		x2, y2 := at(i + 1)
		c := x1*y2 - x2*y1
		sum += c
		x += (x1 + x2) * c
		y += (y1 + y2) * c
	}
	return sum, x, y
}
