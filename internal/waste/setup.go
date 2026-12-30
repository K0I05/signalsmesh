// Package waste works out when bins are full, and a round that empties those
// that need it.
package waste

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

// SetupKey is the server attribute that makes an asset an area with bins.
const SetupKey = "waste"

const (
	usualLimit = 80 // % full
	usualAhead = 1  // days
	// MostAhead is how many days a round can look ahead.
	MostAhead = 14
)

// Setup is what the server needs to know about the bins of an area.
type Setup struct {
	Enabled bool              `json:"enabled"`
	Bins    map[string]string `json:"bins"` // labels of their sensors
	Stream  string            `json:"stream"`
	// Of a sensor that reads the distance down to the waste: what it reads
	// when the bin is empty and when it is full. Without both it reads % full.
	Empty *float64 `json:"empty,omitempty"`
	Full  *float64 `json:"full,omitempty"`
	Limit float64  `json:"limit,omitempty"` // % full from which a bin is to be emptied
	Ahead *float64 `json:"ahead,omitempty"` // days that a round looks ahead
	// Start is where the truck sets out, [latitude, longitude].
	Start []float64 `json:"start,omitempty"`
	TZ    string    `json:"tz,omitempty"`
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("%s: %w", SetupKey, err)
		}
	}
	if s.Limit == 0 {
		s.Limit = usualLimit
	}
	if s.Ahead == nil {
		v := float64(usualAhead)
		s.Ahead = &v
	}
	if s.TZ == "" {
		s.TZ = "UTC"
	}
	bad := func(msg string) (Setup, error) { return s, errors.New(SetupKey + ": " + msg) }
	_, zone := time.LoadLocation(s.TZ)
	switch {
	case len(s.Bins) == 0 || len(s.Bins) > 10:
		return bad("bins are the labels that the sensors in the bins have")
	case s.Stream == "" || len(s.Stream) > 200:
		return bad("stream says how full a bin is")
	case (s.Empty == nil) != (s.Full == nil):
		return bad("empty and full belong together: what the sensor reads when the bin is empty and when it is full")
	case s.Empty != nil && math.Abs(*s.Empty-*s.Full) < 1e-6:
		return bad("the sensor must read something else when the bin is empty than when it is full")
	case s.Limit < 10 || s.Limit > 100:
		return bad("limit is from how many % full a bin is to be emptied, 10 to 100")
	case *s.Ahead < 0 || *s.Ahead > MostAhead:
		return bad("ahead is how many days a round looks ahead, 0 to 14")
	case len(s.Start) != 0 && (len(s.Start) != 2 || !(math.Abs(s.Start[0]) <= 90) || !(math.Abs(s.Start[1]) <= 180)):
		return bad("start is where the truck sets out: latitude and longitude")
	case zone != nil || s.TZ == "Local":
		return bad("tz is not a time zone, like America/Halifax")
	}
	return s, nil
}

// Zone is its time zone.
func (s Setup) Zone() *time.Location {
	z, err := time.LoadLocation(s.TZ)
	if err != nil {
		return time.UTC
	}
	return z
}

// Fill makes % full of what a sensor reads.
func (s Setup) Fill(v float64) float64 {
	if s.Empty != nil && s.Full != nil {
		v = (*s.Empty - v) / (*s.Empty - *s.Full) * 100
	}
	return math.Round(min(max(v, 0), 100)*10) / 10
}
