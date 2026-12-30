// Package radar tells from the weather radar whether rain or snow is about
// to reach a place, such as a stretch of road.
package radar

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
)

// SetupKey is the server attribute that holds a Setup.
const SetupKey = "radar_watch"

// Setup is what people set to have a place watched.
type Setup struct {
	Enabled bool    `json:"enabled"`
	Within  float64 `json:"within,omitempty"` // km around it that count too, 5 if 0
	From    string  `json:"from,omitempty"`   // the weakest that counts, one of Strengths; light if empty
}

// Strengths are the words for how strong rain or snow is, from none.
var Strengths = []string{"none", "very light", "light", "moderate", "heavy"}

const (
	usualWithin = 5
	usualFrom   = 2 // light
)

// ParseSetup reads a Setup and checks it.
func ParseSetup(b []byte) (Setup, error) {
	var s Setup
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return Setup{}, fmt.Errorf(`%s must be like {"enabled": true, "within": 5, "from": "light"}`, SetupKey)
	}
	if err := s.Check(); err != nil {
		return s, fmt.Errorf("%s: %w", SetupKey, err)
	}
	return s, nil
}

// Check says what is wrong with the limits, if anything.
func (s Setup) Check() error {
	if s.Within != 0 && !(s.Within >= 1 && s.Within <= 50) {
		return errors.New("within must be from 1 to 50 km")
	}
	if s.From != "" && slices.Index(Strengths, s.From) < 1 {
		return errors.New("from must be very light, light, moderate or heavy")
	}
	return nil
}

// Or fills in what a place leaves open with the limits of its workspace.
func (s Setup) Or(within float64, from string) Setup {
	s.Within, s.From = cmp.Or(s.Within, within), cmp.Or(s.From, from)
	return s
}

func (s Setup) within() float64 { return cmp.Or(s.Within, usualWithin) }

func (s Setup) from() int {
	if s.From == "" {
		return usualFrom
	}
	return slices.Index(Strengths, s.From)
}

// limits are the rates from which each strength begins.
var limits = map[geomet.Picture][]float64{
	geomet.Rain: {0.1, 1, 2, 8},   // mm/h
	geomet.Snow: {0.1, 0.2, 1, 2}, // cm/h
}

func strengthOf(p geomet.Picture, rate float64) int {
	n := 0
	for i, from := range limits[p] {
		if rate >= from {
			n = i + 1
		}
	}
	return n
}

// Kinds are the names of what falls.
var Kinds = map[geomet.Fall]string{geomet.NoFall: "none", geomet.RainFall: "rain", geomet.SnowFall: "snow", geomet.MixedFall: "mixed",
	geomet.FreezingRain: "freezing_rain", geomet.Hail: "hail"}

// longest is the most degrees that a place may stretch over.
const longest = 4

// Place is what is watched: a point, or a line with corners.
type Place struct {
	Line  []geomet.Point
	Setup Setup
}

// Check says why a place cannot be watched.
func (p Place) Check() error {
	if len(p.Line) == 0 {
		return errors.New("it has no position")
	}
	s, w, n, e := p.box()
	if n-s > longest || e-w > longest {
		return errors.New("this road is too long to watch as one; divide it into shorter stretches")
	}
	return nil
}

func (p Place) box() (south, west, north, east float64) {
	south, west, north, east = 90, 180, -90, -180
	for _, q := range p.Line {
		south, north = min(south, q.Lat), max(north, q.Lat)
		west, east = min(west, q.Lon), max(east, q.Lon)
	}
	return south, west, north, east
}

// near is how far around a place the kind of what comes is looked up, in km.
const near = 120

// Group is places that one set of radar pictures covers.
type Group struct {
	Area   geomet.Area
	Places []int // which of those given
}

// Groups divides places by where they are.
func Groups(places []Place) []Group {
	const side = 5 // degrees
	by := map[[2]int][]int{}
	for i, p := range places {
		q := p.Line[0]
		k := [2]int{int(math.Floor(q.Lat / side)), int(math.Floor(q.Lon / side))}
		by[k] = append(by[k], i)
	}
	out := make([]Group, 0, len(by))
	for _, list := range by {
		south, west, north, east := 90.0, 180.0, -90.0, -180.0
		for _, i := range list {
			s, w, n, e := places[i].box()
			south, west, north, east = min(south, s), min(west, w), max(north, n), max(east, e)
		}
		out = append(out, Group{Area: geomet.AreaAround(south, west, north, east, near/kmLat), Places: list})
	}
	slices.SortFunc(out, func(a, b Group) int { return cmp.Compare(a.Places[0], b.Places[0]) })
	return out
}

const kmLat = 111.2 // km in a degree of latitude

// away is how far a point is from the line, in km.
func (p Place) away(q geomet.Point) float64 {
	// Flat around q, which is good for the distances that count here.
	kx := kmLat * math.Cos(q.Lat*math.Pi/180)
	x := func(o geomet.Point) float64 { return (o.Lon - q.Lon) * kx }
	y := func(o geomet.Point) float64 { return (o.Lat - q.Lat) * kmLat }
	best := math.Hypot(x(p.Line[0]), y(p.Line[0]))
	for i := 1; i < len(p.Line); i++ {
		ax, ay := x(p.Line[i-1]), y(p.Line[i-1])
		dx, dy := x(p.Line[i])-ax, y(p.Line[i])-ay
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = min(max(-(ax*dx+ay*dy)/l, 0), 1)
		}
		best = min(best, math.Hypot(ax+t*dx, ay+t*dy))
	}
	return best
}

// Cells lists the cells of an area that count for the place.
func (p Place) Cells(a geomet.Area) [][2]int {
	return p.cells(a, p.Setup.within())
}

func (p Place) cells(a geomet.Area, km float64) [][2]int {
	s, w, n, e := p.box()
	up := km / kmLat
	side := up / max(math.Cos(max(math.Abs(s), math.Abs(n))*math.Pi/180), 0.1)
	x0, y0 := a.Cell(geomet.Point{Lat: n + up, Lon: w - side})
	x1, y1 := a.Cell(geomet.Point{Lat: s - up, Lon: e + side})
	var out [][2]int
	for y := max(y0, 0); y <= min(y1, a.H-1); y++ {
		for x := max(x0, 0); x <= min(x1, a.W-1); x++ {
			if p.away(a.Center(x, y)) <= km {
				out = append(out, [2]int{x, y})
			}
		}
	}
	return out
}

// Seen reports whether the radar sees most of the place.
func Seen(blind *geomet.Field, cells [][2]int) bool {
	n := 0
	for _, c := range cells {
		if blind.At(c[0], c[1]) > 0 {
			n++
		}
	}
	return n*2 < len(cells)
}

// speck is how many cells need rain or snow for it to count: single ones are
// often birds, or an echo of the ground.
const speck = 3

// Rate is the strongest rate that at least a few cells have, 0 for none.
func Rate(f *geomet.Field, scale []geomet.Step, cells [][2]int) float64 {
	var top [speck]int
	for _, c := range cells {
		if s := f.At(c[0], c[1]); s > top[speck-1] {
			top[speck-1] = s
			slices.SortFunc(top[:], func(a, b int) int { return b - a })
		}
	}
	if s := top[speck-1]; s > 0 {
		return scale[s-1].From
	}
	return 0
}

// KindAt tells what falls at a place, or else in the clouds next to it: the
// radar says that only for now. Of the cells closest to the place, the most
// common kind counts, and freezing rain from a quarter on.
func KindAt(kinds *geomet.Field, p Place) geomet.Fall {
	const enough = 40 // cells
	for _, km := range []float64{p.Setup.within(), 25, 60, near} {
		count := map[geomet.Fall]int{}
		sum := 0
		for _, c := range p.cells(kinds.Area, km) {
			if s := kinds.At(c[0], c[1]); s > 0 {
				count[geomet.Fall(geomet.Scales[geomet.Kind][s-1].From)]++
				sum++
			}
		}
		if sum < enough && (km < near || sum < speck) {
			continue
		}
		if count[geomet.FreezingRain]*4 >= sum {
			return geomet.FreezingRain
		}
		best := geomet.NoFall
		for k := geomet.RainFall; k <= geomet.Hail; k++ {
			if count[k] > count[best] {
				best = k
			}
		}
		return best
	}
	return geomet.NoFall
}

// PictureFor is the picture that has the rate of a kind.
func PictureFor(k geomet.Fall) geomet.Picture {
	if k == geomet.SnowFall {
		return geomet.Snow
	}
	return geomet.Rain
}

// Moment is what the radar has for a place at one time.
type Moment struct {
	Time     time.Time `json:"time"`
	Rate     float64   `json:"rate"` // at least this much, mm/h, or cm/h of snow
	Strength int       `json:"strength"`
}

// Outlook is what comes to a place in the next hour.
type Outlook struct {
	Kind    string     `json:"kind"`           // what falls, or would: one of Kinds
	Unit    string     `json:"unit"`           // of the rates
	Moments []Moment   `json:"moments"`        // the first is now
	Since   *time.Time `json:"when,omitempty"` // it counts from here on, if it does
	Now     bool       `json:"now"`            // it is there already
	// Freezing says that freezing rain falls or comes, however weak.
	Freezing bool `json:"freezing"`
}

// Look makes an outlook from the rates at some times, the first being now.
func Look(s Setup, k geomet.Fall, times []time.Time, rates []float64) Outlook {
	p := PictureFor(k)
	o := Outlook{Kind: Kinds[k], Unit: "mm/h"}
	if p == geomet.Snow {
		o.Unit = "cm/h"
	}
	from := s.from()
	if k == geomet.FreezingRain {
		from = 1
	}
	for i, r := range rates {
		m := Moment{Time: times[i], Rate: r, Strength: strengthOf(p, r)}
		o.Moments = append(o.Moments, m)
		if m.Strength >= from && o.Since == nil {
			o.Since = &m.Time
			o.Now = i == 0
		}
	}
	o.Freezing = o.Since != nil && k == geomet.FreezingRain
	return o
}

// Top is the greatest strength of all moments.
func (o Outlook) Top() int {
	n := 0
	for _, m := range o.Moments {
		n = max(n, m.Strength)
	}
	return n
}
