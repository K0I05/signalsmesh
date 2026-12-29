// Package stretch cuts a road into pieces, so that each can be forecast.
package stretch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// SetupKey is the server attribute of a road that holds its Setup.
const SetupKey = "road_stretches"

const (
	usualLength = 1000.0
	shortest    = 200.0
	longest     = 5000.0
	// Most is how many pieces a road may have.
	Most = 1000
	// mostParts is how many parts of a road can be described.
	mostParts = 2000
	// tiny pieces, such as the last metres before a bridge, join the next.
	tiny = 20.0
)

// Setup says that a road is to be forecast, and what it is like.
type Setup struct {
	Enabled bool    `json:"enabled"`
	Length  float64 `json:"length,omitempty"`  // of a stretch, m
	Surface string  `json:"surface,omitempty"` // asphalt (or empty) or concrete
	SkyView float64 `json:"skyView,omitempty"` // 0 leaves it to the land around
	Traffic float64 `json:"traffic,omitempty"`
	Salt    string  `json:"salt,omitempty"` // yes, no, or empty: as at the stations around
	Parts   []Part  `json:"parts,omitempty"`
}

// Part is a piece of the road that differs from the rest, from its beginning
// in m.
type Part struct {
	From    float64 `json:"from"`
	To      float64 `json:"to"`
	Bridge  bool    `json:"bridge,omitempty"`
	Surface string  `json:"surface,omitempty"`
	SkyView float64 `json:"skyView,omitempty"`
}

// ParseSetup reads and checks a setup.
func ParseSetup(b []byte) (Setup, error) {
	var s Setup
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, fmt.Errorf("the attribute %s cannot be read: %w", SetupKey, err)
	}
	surface := func(v string) bool { return v == "" || v == "asphalt" || v == "concrete" }
	sky := func(v float64) bool { return v == 0 || v >= 0.1 && v <= 1 }
	switch {
	case s.Length != 0 && (s.Length < shortest || s.Length > longest):
		return s, fmt.Errorf("the length of a stretch must be %g to %g m", shortest, longest)
	case !surface(s.Surface):
		return s, errors.New("the surface must be asphalt or concrete")
	case !sky(s.SkyView):
		return s, errors.New("skyView must be 0.1 to 1")
	case s.Traffic < 0 || s.Traffic > 5:
		return s, errors.New("traffic must be 0 to 5")
	case s.Salt != "" && s.Salt != "yes" && s.Salt != "no":
		return s, errors.New("salt must be yes or no")
	case len(s.Parts) > mostParts:
		return s, fmt.Errorf("at most %d parts of a road can be described", mostParts)
	}
	for i, p := range s.Parts {
		if !(p.From >= 0) || !(p.To > p.From) || !surface(p.Surface) || !sky(p.SkyView) {
			return s, fmt.Errorf("part %d: from and to are in m, from first, with a surface of asphalt or concrete and a skyView of 0.1 to 1", i+1)
		}
	}
	return s, nil
}

// Point is a place on the earth.
type Point struct{ Lat, Lon float64 }

// Km is how far it is from one point to another.
func Km(a, b Point) float64 {
	const radius = 6371.0
	la, lb := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	x, y := math.Sin((lb-la)/2), math.Sin((b.Lon-a.Lon)*math.Pi/360)
	return 2 * radius * math.Asin(math.Sqrt(min(x*x+math.Cos(la)*math.Cos(lb)*y*y, 1)))
}

// Piece is one stretch of a road.
type Piece struct {
	From, To float64 // m from the beginning
	Line     []Point
	Middle   Point
	Bridge   bool
	Concrete bool
	SkyView  float64 // 0: nobody said
}

// Cut divides a road. Bridges and other parts begin and end a stretch.
func (s Setup) Cut(line []Point) ([]Piece, error) {
	if len(line) < 2 {
		return nil, errors.New("the road has no line on the map yet")
	}
	along := make([]float64, len(line))
	for i := 1; i < len(line); i++ {
		along[i] = along[i-1] + 1000*Km(line[i-1], line[i])
	}
	total := along[len(along)-1]
	if total < 1 {
		return nil, errors.New("the line of the road has no length")
	}
	length := s.Length
	if length == 0 {
		length = usualLength
	}
	ends := []float64{0, total}
	for _, p := range s.Parts {
		for _, x := range []float64{p.From, p.To} {
			if x > 0 && x < total {
				ends = append(ends, x)
			}
		}
	}
	slices.Sort(ends)
	kept := ends[:1]
	for _, x := range ends[1:] {
		if x-kept[len(kept)-1] >= tiny {
			kept = append(kept, x)
		}
	}
	if kept[len(kept)-1] != total {
		if len(kept) > 1 {
			kept[len(kept)-1] = total
		} else {
			kept = append(kept, total)
		}
	}
	var out []Piece
	for i := 1; i < len(kept); i++ {
		a, b := kept[i-1], kept[i]
		n := max(1, int(math.Round((b-a)/length)))
		if len(out)+n > Most {
			return nil, fmt.Errorf("the road would have more than %d stretches; make them longer, or divide the road", Most)
		}
		for k := range n {
			x := Piece{From: a + (b-a)*float64(k)/float64(n), To: a + (b-a)*float64(k+1)/float64(n), Concrete: s.Surface == "concrete", SkyView: s.SkyView}
			mid := (x.From + x.To) / 2
			for _, p := range s.Parts {
				if mid < p.From || mid > p.To {
					continue
				}
				x.Bridge = x.Bridge || p.Bridge
				if p.Surface != "" {
					x.Concrete = p.Surface == "concrete"
				}
				if p.SkyView > 0 {
					x.SkyView = p.SkyView
				}
			}
			x.Middle = at(line, along, mid)
			x.Line = append(x.Line, at(line, along, x.From))
			for j, d := range along {
				if d > x.From+0.5 && d < x.To-0.5 {
					x.Line = append(x.Line, line[j])
				}
			}
			x.Line = append(x.Line, at(line, along, x.To))
			out = append(out, x)
		}
	}
	return out, nil
}

func at(line []Point, along []float64, d float64) Point {
	i, _ := slices.BinarySearch(along, d)
	if i == 0 {
		return line[0]
	}
	if i >= len(line) {
		return line[len(line)-1]
	}
	part := 0.0
	if w := along[i] - along[i-1]; w > 0 {
		part = (d - along[i-1]) / w
	}
	a, b := line[i-1], line[i]
	return Point{a.Lat + (b.Lat-a.Lat)*part, a.Lon + (b.Lon-a.Lon)*part}
}

// Key names a place, to keep something by.
func Key(p Point) string { return fmt.Sprintf("%.4f,%.4f", p.Lat, p.Lon) }

// Road is a piece as the model needs it. land is the share of the sky that
// the land around leaves open, and crew how well roads near by are looked
// after.
func (s Setup) Road(p Piece, land, crew float64) roadcast.Road {
	r := roadcast.Road{Lat: p.Middle.Lat, Lon: p.Middle.Lon, Concrete: p.Concrete, Bridge: p.Bridge, SkyView: p.SkyView, Traffic: s.Traffic, Crew: crew}
	if r.Traffic == 0 {
		r.Traffic = 1
	}
	if r.SkyView == 0 {
		if r.SkyView = land; land > 0.95 {
			r.SkyView = 1 // low hills far away
		}
	}
	switch s.Salt {
	case "yes":
		r.Crew = 1
	case "no":
		r.Crew = 0
	}
	return r
}

// Hours is the forecast of a stretch from the hour it was made, as lists with
// an entry for each hour.
type Hours struct {
	Road      []float64 `json:"road"` // °C
	Low       []float64 `json:"low"`  // likely between Low and High
	High      []float64 `json:"high"`
	Condition []string  `json:"condition"`
	Unsalted  []string  `json:"unsalted,omitempty"` // what it would be without salt, where that is worse
	Grip      []float64 `json:"grip"`
	Ice       []float64 `json:"ice"` // how likely something frozen is on it, 0 to 1
	Air       []float64 `json:"air"`
	Dew       []float64 `json:"dew,omitempty"`  // dew point
	Wind      []float64 `json:"wind,omitempty"` // m/s
	Precip    []float64 `json:"precip"`         // mm/h of water
	Snow      []float64 `json:"snow"`           // share of it
	Reason    []string  `json:"reason,omitempty"`
}

// Stretch is a piece of a road with its forecast.
type Stretch struct {
	From     float64      `json:"from"` // m from the beginning of the road
	To       float64      `json:"to"`
	Line     [][2]float64 `json:"line"` // latitude, longitude
	Bridge   bool         `json:"bridge,omitempty"`
	Concrete bool         `json:"concrete,omitempty"`
	Sky      float64      `json:"sky"`              // share of it that is open
	Height   *float64     `json:"height,omitempty"` // m above the sea, if known
	Km       float64      `json:"km"`               // to the nearest station, or -1
	// On is what lies on it at the first hour.
	On roadcast.Surface `json:"on,omitzero"`
	Hours
}

// SureKm is how near a station must be for a forecast to count as well
// founded. On Minnesota's roads the average error grew from 1.6 °C within
// 15 km of a station to 2.1 °C beyond 30 km.
const SureKm = 30

// Unsure tells that the forecast rests on no station near by.
func (s Stretch) Unsure() bool { return s.Km < 0 || s.Km > SureKm }

// List turns a forecast into lists.
func List(all []roadcast.Hour) Hours {
	var h Hours
	bare := false
	for _, x := range all {
		h.Road, h.Low, h.High = append(h.Road, x.Road), append(h.Low, x.RoadRange[0]), append(h.High, x.RoadRange[1])
		h.Condition, h.Unsalted = append(h.Condition, x.Condition), append(h.Unsalted, x.Unsalted)
		h.Grip, h.Ice, h.Air = append(h.Grip, x.Grip), append(h.Ice, x.Ice), append(h.Air, x.Air)
		h.Dew, h.Wind = append(h.Dew, x.Dew), append(h.Wind, x.Wind)
		h.Precip, h.Snow, h.Reason = append(h.Precip, x.Precip), append(h.Snow, x.Snow), append(h.Reason, x.Reason)
		bare = bare || x.Unsalted != ""
	}
	if !bare {
		h.Unsalted = nil
	}
	return h
}

// Outlook sums up a road for alarms and lists.
type Outlook struct {
	Ice6h   float64 // the highest chance of ice within 6 hours
	IceKm   float64 // how much of it is likely to get slippery within 6 hours
	Where   string  // the first such part, such as "km 3.0 to 5.2"
	SaltKm  float64 // how much of it stays free of ice only with salt, within 6 hours
	Low     float64 // the lowest road temperature within 24 hours
	NowKm   float64 // how much of it is slippery now
	TotalKm float64
}

// Look sums up the forecast of a road. Ice counts from a chance of from on.
func Look(all []Stretch, from float64) Outlook {
	o := Outlook{Low: math.Inf(1)}
	begin, end := -1.0, -1.0
	for _, s := range all {
		km := (s.To - s.From) / 1000
		o.TotalKm += km
		now := roadcast.Slippery(s.Condition[0])
		if now {
			o.NowKm += km
		}
		ice, salt := 0.0, false
		for h := 1; h < len(s.Road); h++ {
			o.Low = min(o.Low, s.Road[h])
			if h <= 6 {
				ice = max(ice, s.Ice[h])
				salt = salt || s.Unsalted != nil && s.Unsalted[h] != ""
			}
		}
		o.Ice6h = max(o.Ice6h, ice)
		if now {
			continue // it is not still to come
		}
		if salt {
			o.SaltKm += km
		}
		if ice >= from {
			o.IceKm += km
			if begin < 0 {
				begin, end = s.From, s.To
			} else if end == s.From {
				end = s.To
			}
		}
	}
	if begin >= 0 {
		o.Where = fmt.Sprintf("km %.1f to %.1f", begin/1000, end/1000)
	}
	return o
}
