// Package parking works out how full a street or a parking lot is.
package parking

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SetupKey is the server attribute that makes an asset a place to park.
const SetupKey = "parking"

const (
	usualAlmost, usualFull = 85, 95 // % taken
	mostSpaces             = 20_000
	mostGates              = 20
	// KindLabel is the label of a sensor that says what its space is for,
	// such as accessible or charging.
	KindLabel = "space"
)

// How the cars are counted.
const (
	Spaces = "spaces" // a sensor in each space
	Gates  = "gates"  // counters of cars that go in and out
	Taken  = "taken"  // something else counts, and sends how many are taken
	Free   = "free"   // or how many are free
)

// Setup is what the server needs to know about a place to park.
type Setup struct {
	Enabled bool   `json:"enabled"`
	Spaces  int    `json:"spaces"`
	Counts  string `json:"counts"`
	// Of Spaces: the labels of the sensors. Of Spaces, Taken and Free: the stream.
	Sensors map[string]string `json:"sensors,omitempty"`
	Device  string            `json:"device,omitempty"` // of Taken and Free
	Stream  string            `json:"stream,omitempty"`
	Gates   []Gate            `json:"gates,omitempty"`
	Counted *Counted          `json:"counted,omitempty"` // of Gates
	Almost  float64           `json:"almost,omitempty"`  // % taken
	Full    float64           `json:"full,omitempty"`
	Limit   int               `json:"limit,omitempty"` // minutes that a car may stay
	From    string            `json:"from,omitempty"`  // when the limit holds, "08:00"
	To      string            `json:"to,omitempty"`
	Days    []int             `json:"days,omitempty"` // 1 is Monday; none: every day
	TZ      string            `json:"tz,omitempty"`
}

// Gate is a counter that goes up with each car. It may start again at 0.
type Gate struct {
	Device string `json:"device"`
	Stream string `json:"stream"`
	Out    bool   `json:"out,omitempty"`
}

// Counted is how many cars a person counted, from which the gates go on.
type Counted struct {
	At    time.Time `json:"at"`
	Taken int       `json:"taken"`
}

func clock(s string) (int, bool) {
	if s == "24:00" {
		return 24 * 60, true
	}
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("%s: %w", SetupKey, err)
		}
	}
	if s.Counts == "" {
		s.Counts = Spaces
	}
	if s.Almost == 0 {
		s.Almost = usualAlmost
	}
	if s.Full == 0 {
		s.Full = usualFull
	}
	if s.From == "" {
		s.From = "00:00"
	}
	if s.To == "" {
		s.To = "24:00"
	}
	if s.TZ == "" {
		s.TZ = "UTC"
	}
	bad := func(msg string) (Setup, error) { return s, errors.New(SetupKey + ": " + msg) }
	named := func(device, stream string) bool {
		return device != "" && stream != "" && len(device) <= 100 && len(stream) <= 200
	}
	from, ok1 := clock(s.From)
	to, ok2 := clock(s.To)
	_, zone := time.LoadLocation(s.TZ)
	in := slices.ContainsFunc(s.Gates, func(g Gate) bool { return !g.Out })
	out := slices.ContainsFunc(s.Gates, func(g Gate) bool { return g.Out })
	switch {
	case s.Spaces < 1 || s.Spaces > mostSpaces:
		return bad("spaces is how many there are, 1 to 20,000")
	case s.Counts != Spaces && s.Counts != Gates && s.Counts != Taken && s.Counts != Free:
		return bad("counts is spaces, gates, taken or free")
	case s.Counts == Spaces && (len(s.Sensors) == 0 || len(s.Sensors) > 10):
		return bad("sensors are the labels that the sensors in the spaces have")
	case s.Counts == Spaces && (s.Stream == "" || len(s.Stream) > 200):
		return bad("stream says whether a space is taken")
	case (s.Counts == Taken || s.Counts == Free) && !named(s.Device, s.Stream):
		return bad("device and stream say how many are taken or free")
	case s.Counts == Gates && (!in || !out || len(s.Gates) > mostGates):
		return bad("gates need a counter for cars that go in and one for those that go out, 20 at most")
	case s.Counts == Gates && slices.ContainsFunc(s.Gates, func(g Gate) bool { return !named(g.Device, g.Stream) }):
		return bad("each gate needs a device and a stream")
	case s.Counts == Gates && (s.Counted == nil || s.Counted.At.IsZero() || s.Counted.Taken < 0 || s.Counted.Taken > s.Spaces):
		return bad("gates only know how many come and go: counted says when somebody counted the cars, and how many there were")
	case !(s.Almost > 0 && s.Almost < s.Full && s.Full <= 100):
		return bad("almost must be below full, and both are in % taken")
	case s.Limit != 0 && (s.Limit < 5 || s.Limit > 7*24*60 || s.Counts != Spaces):
		return bad("limit is 5 minutes to 7 days, and needs a sensor in each space")
	case !ok1 || !ok2 || from >= to:
		return bad("from and to are times of one day, like 08:00 and 18:00")
	case slices.ContainsFunc(s.Days, func(d int) bool { return d < 1 || d > 7 }):
		return bad("days are 1 for Monday to 7 for Sunday")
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

// limited returns when the limit began to hold today, if it holds now.
func (s Setup) limited(now time.Time) (time.Time, bool) {
	t := now.In(s.Zone())
	day := (int(t.Weekday())+6)%7 + 1
	if s.Limit == 0 || len(s.Days) > 0 && !slices.Contains(s.Days, day) {
		return now, false
	}
	from, _ := clock(s.From)
	to, _ := clock(s.To)
	at := func(m int) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, m, 0, 0, t.Location()) }
	return at(from), !t.Before(at(from)) && t.Before(at(to))
}

// Busy reads whether a space is taken of what its sensor sends.
func Busy(num *float64, txt *string) (taken, ok bool) {
	if num != nil {
		return *num >= 0.5, *num == *num
	}
	if txt == nil {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(*txt)) {
	case "occupied", "taken", "busy", "parked", "true", "yes", "on", "1":
		return true, true
	case "free", "vacant", "empty", "available", "unoccupied", "false", "no", "off", "0":
		return false, true
	}
	return false, false
}
