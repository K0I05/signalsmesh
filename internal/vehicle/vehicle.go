// Package vehicle works out what vehicles did from where they were: trips and
// stops, and which roads they plowed or treated.
package vehicle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

// SetupKey is the server attribute that makes a device a vehicle.
const SetupKey = "vehicle"

// The streams of a vehicle. A tracker, Traccar or any other sender fills in
// those it knows.
const (
	Latitude   = "latitude"
	Longitude  = "longitude"
	Speed      = "speed"   // km/h
	Heading    = "heading" // degrees from north
	Ignition   = "ignition"
	PlowDown   = "plow.down"
	SpreaderOn = "spreader.on"
	Rate       = "spreader.rate"        // kg per km driven
	LiquidRate = "spreader.liquid_rate" // L per km driven
	Material   = "spreader.material"
)

// Streams lists them. The first two have to be there.
var Streams = []string{Latitude, Longitude, Speed, Heading, Ignition, PlowDown, SpreaderOn, Rate, LiquidRate, Material}

// WorkStreams are those that tell what a maintenance vehicle does.
var WorkStreams = []string{PlowDown, SpreaderOn, Rate, LiquidRate, Material}

// Setup is what people say about a vehicle.
type Setup struct {
	Kind  string `json:"kind,omitempty"`  // one of Kinds
	Plate string `json:"plate,omitempty"` // or another number people know it by
	// Inputs says what is wired to the tracker, by the number that the
	// tracker gives a value.
	Inputs map[string]Input `json:"inputs,omitempty"`
}

// Kinds are the sorts of vehicle that have a name in the app.
var Kinds = []string{"plow", "truck", "van", "car", "bus", "trailer", "machine", "other"}

// Input turns a value of a tracker into a stream.
type Input struct {
	Stream string  `json:"stream"`
	Scale  float64 `json:"scale,omitempty"`  // it is multiplied by this; 0 is 1
	Offset float64 `json:"offset,omitempty"` // and this is added
	Invert bool    `json:"invert,omitempty"` // for contacts: 1 when the input is 0
	Signed bool    `json:"signed,omitempty"` // it can be below zero
}

const maxInputs = 50

var streamName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// ParseSetup reads a setup and checks it.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	var s Setup
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Setup{}, fmt.Errorf("vehicle: %w", err)
	}
	if len(s.Kind) > 40 || len(s.Plate) > 40 {
		return Setup{}, errors.New("vehicle: kind and plate have at most 40 characters")
	}
	if len(s.Inputs) > maxInputs {
		return Setup{}, fmt.Errorf("vehicle: at most %d inputs", maxInputs)
	}
	for id, in := range s.Inputs {
		if n, err := strconv.Atoi(id); err != nil || n < 1 || n > math.MaxUint16 || strconv.Itoa(n) != id {
			return Setup{}, fmt.Errorf("vehicle: input %q: use the number the tracker sends it with, 1 to 65535", id)
		}
		if !streamName.MatchString(in.Stream) {
			return Setup{}, fmt.Errorf("vehicle: input %s needs a stream: letters, digits, _ . - (max 64)", id)
		}
		if in.Stream == Latitude || in.Stream == Longitude {
			return Setup{}, fmt.Errorf("vehicle: input %s: the position comes from the tracker itself", id)
		}
	}
	return s, nil
}

// Value is what an input makes of a value.
func (in Input) Value(v float64) float64 {
	if in.Invert {
		if v == 0 {
			return 1
		}
		return 0
	}
	if in.Scale != 0 {
		v *= in.Scale
	}
	// Without the noise of the multiplication: 125 * 0.1 is 12.5.
	return math.Round((v+in.Offset)*1e6) / 1e6
}

// Fix is where a vehicle was at one time, and what is known of it then.
type Fix struct {
	Time     time.Time
	Lat, Lon float64
	Speed    *float64 // km/h
	Heading  *float64
	Ignition *bool
	Work
}

// Work is what a maintenance vehicle does at one time.
type Work struct {
	Plow     bool
	Spread   bool
	Rate     *float64 // kg/km, while it spreads
	Liquid   *float64 // L/km
	Material string
}

// Point is a value of a stream.
type Point struct {
	Time   time.Time
	Stream string
	Num    *float64
	Text   *string
}

func (p Point) on() bool {
	if p.Num != nil {
		return *p.Num != 0
	}
	return p.Text != nil && (*p.Text == "true" || *p.Text == "on" || *p.Text == "down" || *p.Text == "1")
}

const (
	// KnownFor is how long the last value of something counts, for trackers
	// that only send what changed. After that nobody knows.
	KnownFor = time.Hour
	// momentary is the same for speed and heading, which change all the time.
	momentary = 2 * time.Second
	// A position further than this from the last one, in metres a second, is
	// a mistake of the receiver.
	tooFast = 70
	// maxJumps is after how many of them in a row the vehicle is believed to
	// be there, having been carried or switched off meanwhile.
	maxJumps = 3
)

// Fixes puts values, sorted by time, together to fixes. Those before from
// only say how things stood then.
func Fixes(points []Point, from time.Time) []Fix {
	last := map[string]Point{}
	get := func(stream string, at time.Time, within time.Duration) (Point, bool) {
		p, ok := last[stream]
		return p, ok && at.Sub(p.Time) <= within
	}
	num := func(stream string, at time.Time, within time.Duration) *float64 {
		if p, ok := get(stream, at, within); ok {
			return p.Num
		}
		return nil
	}
	var out []Fix
	jumps := 0
	for i := 0; i < len(points); {
		at := points[i].Time
		for ; i < len(points) && points[i].Time.Equal(at); i++ {
			last[points[i].Stream] = points[i]
		}
		if at.Before(from) || !last[Latitude].Time.Equal(at) || !last[Longitude].Time.Equal(at) {
			continue
		}
		lat, lon := last[Latitude].Num, last[Longitude].Num
		if lat == nil || lon == nil || !(math.Abs(*lat) <= 90) || !(math.Abs(*lon) <= 180) || (*lat == 0 && *lon == 0) {
			continue
		}
		f := Fix{Time: at, Lat: *lat, Lon: *lon, Speed: num(Speed, at, momentary), Heading: num(Heading, at, momentary)}
		if n := len(out); n > 0 {
			if d := metres(out[n-1], f); d > 200 && d/at.Sub(out[n-1].Time).Seconds() > tooFast && jumps < maxJumps {
				jumps++
				continue
			}
		}
		jumps = 0
		if p, ok := get(Ignition, at, KnownFor); ok {
			on := p.on()
			f.Ignition = &on
		}
		if p, ok := get(PlowDown, at, KnownFor); ok {
			f.Plow = p.on()
		}
		f.Rate, f.Liquid = num(Rate, at, KnownFor), num(LiquidRate, at, KnownFor)
		if p, ok := get(SpreaderOn, at, KnownFor); ok {
			f.Spread = p.on()
		} else { // a rate alone tells it as well
			f.Spread = f.Rate != nil && *f.Rate > 0 || f.Liquid != nil && *f.Liquid > 0
		}
		if !f.Spread {
			f.Rate, f.Liquid = nil, nil
		} else if p, ok := get(Material, at, KnownFor); ok && p.Text != nil {
			f.Material = *p.Text
		}
		out = append(out, f)
	}
	return out
}

// metres is the distance between two fixes.
func metres(a, b Fix) float64 {
	x, y := flat(a.Lat, a.Lon, b.Lat, b.Lon)
	return math.Hypot(x, y)
}

const perDegree = 6371008.8 * math.Pi / 180

// flat returns how far east and north of the first point the second one is,
// in metres. It is good for distances on roads.
func flat(lat, lon, lat2, lon2 float64) (x, y float64) {
	d := math.Mod(lon2-lon+540, 360) - 180
	return d * perDegree * math.Cos((lat+lat2)/2*math.Pi/180), (lat2 - lat) * perDegree
}
