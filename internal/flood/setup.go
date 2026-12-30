// Package flood works out from a water level when water reaches a road.
package flood

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// SetupKey is the server attribute that makes an asset a place that is
// watched for high water.
const SetupKey = "flood"

const (
	usualLead  = 30  // minutes
	usualWatch = 0.5 // m below the road
	mostHeight = 9000
)

// What a sensor reads.
const (
	Level    = "level"    // the water's height
	Distance = "distance" // from the sensor down to the water
)

// Units of a level in metres.
var Units = map[string]float64{"m": 1, "cm": 0.01, "mm": 0.001, "ft": 0.3048, "in": 0.0254}

// How a rain gauge counts, in mm.
const (
	Rate    = "rate"    // mm/h now
	Amount  = "amount"  // what fell since the reading before
	Counter = "counter" // goes up, and may start again
)

// Setup is what the server needs to know about a place. Heights are in metres
// over any one mark, such as the bed of the stream or the sea.
type Setup struct {
	Enabled bool     `json:"enabled"`
	Device  string   `json:"device"`
	Stream  string   `json:"stream"`
	Reads   string   `json:"reads,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Zero    float64  `json:"zero,omitempty"`  // height of the sensor, or where a level counts from
	Road    float64  `json:"road"`            // height at which the water reaches the road
	Watch   *float64 `json:"watch,omitempty"` // height that counts as high water
	Lead    int      `json:"lead,omitempty"`  // minutes to warn before the water reaches the road
	Rain    *Gauge   `json:"rain,omitempty"`
}

// Gauge is a rain gauge near the place.
type Gauge struct {
	Device string `json:"device"`
	Stream string `json:"stream"`
	Counts string `json:"counts,omitempty"`
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("%s: %w", SetupKey, err)
		}
	}
	if s.Reads == "" {
		s.Reads = Level
	}
	if s.Unit == "" {
		s.Unit = "m"
	}
	if s.Lead == 0 {
		s.Lead = usualLead
	}
	if s.Watch == nil {
		w := s.Road - usualWatch
		s.Watch = &w
	}
	if s.Rain != nil && s.Rain.Counts == "" {
		s.Rain.Counts = Rate
	}
	bad := func(msg string) (Setup, error) { return s, errors.New(SetupKey + ": " + msg) }
	named := func(device, stream string) bool {
		return device != "" && stream != "" && len(device) <= 100 && len(stream) <= 200
	}
	switch {
	case !named(s.Device, s.Stream):
		return bad("device and stream say what measures the water")
	case s.Reads != Level && s.Reads != Distance:
		return bad("reads is level or distance")
	case Units[s.Unit] == 0:
		return bad("unit is m, cm, mm, ft or in")
	case math.Abs(s.Zero) > mostHeight || math.Abs(s.Road) > mostHeight:
		return bad("heights are in metres")
	case s.Reads == Distance && s.Zero <= s.Road:
		return bad("a sensor that looks down hangs above the road: zero must be higher than road")
	case *s.Watch >= s.Road || s.Road-*s.Watch > 100:
		return bad("watch must be below road")
	case s.Lead < 5 || s.Lead > 360:
		return bad("lead must be 5 to 360 minutes")
	case s.Rain != nil && !named(s.Rain.Device, s.Rain.Stream):
		return bad("rain needs a device and a stream")
	case s.Rain != nil && s.Rain.Counts != Rate && s.Rain.Counts != Amount && s.Rain.Counts != Counter:
		return bad("rain counts as rate, amount or counter")
	}
	return s, nil
}

// Height makes a height in metres of what the sensor reads.
func (s Setup) Height(v float64) float64 {
	v *= Units[s.Unit]
	if s.Reads == Distance {
		return s.Zero - v
	}
	return s.Zero + v
}
