package wxalert

import (
	"encoding/json"
	"errors"
	"math"
)

// Shape is an area: polygons, each with its outline and then its holes, of
// points with longitude and latitude, as in GeoJSON.
type Shape [][][][2]float64

// Fine is how far, in degrees, the outline that is kept may be off, some 200 m.
const Fine = 0.002

// ParseShape reads a GeoJSON geometry and leaves out needless points.
func ParseShape(raw json.RawMessage) (Shape, error) {
	var g struct {
		Type        string            `json:"type"`
		Coordinates json.RawMessage   `json:"coordinates"`
		Geometries  []json.RawMessage `json:"geometries"`
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, err
	}
	var out Shape
	switch g.Type {
	case "Polygon":
		var p [][][2]float64
		if err := json.Unmarshal(g.Coordinates, &p); err != nil {
			return nil, err
		}
		out = Shape{p}
	case "MultiPolygon":
		if err := json.Unmarshal(g.Coordinates, &out); err != nil {
			return nil, err
		}
	case "GeometryCollection":
		for _, x := range g.Geometries {
			s, err := ParseShape(x)
			if err != nil {
				return nil, err
			}
			out = append(out, s...)
		}
	default:
		return nil, errors.New("not an area")
	}
	return out.Simplify(Fine), nil
}

// Simplify leaves out points that change the outline by less than off
// degrees, and parts that are smaller than that. The largest part stays.
func (s Shape) Simplify(off float64) Shape {
	var out Shape
	var largest [][][2]float64
	most := -1.0
	for _, p := range s {
		if len(p) == 0 || len(p[0]) < 4 {
			continue
		}
		b := Shape{p}.Box()
		size := max(b[2]-b[0], b[3]-b[1])
		if size > most {
			most, largest = size, p
		}
		if size < 2*off {
			continue
		}
		var q [][][2]float64
		for i, ring := range p {
			r := thin(ring, off)
			if len(r) < 4 {
				if i == 0 {
					r = ring
				} else {
					continue
				}
			}
			q = append(q, r)
		}
		out = append(out, q)
	}
	if len(out) == 0 && largest != nil {
		return Shape{largest}
	}
	return out
}

// thin is the method of Douglas and Peucker, for a closed ring.
func thin(ring [][2]float64, off float64) [][2]float64 {
	n := len(ring)
	keep := make([]bool, n)
	// The first point and the one farthest from it stay.
	far, most := 0, -1.0
	for i, p := range ring {
		if d := math.Hypot(p[0]-ring[0][0], p[1]-ring[0][1]); d > most {
			far, most = i, d
		}
	}
	keep[0], keep[far], keep[n-1] = true, true, true
	todo := [][2]int{{0, far}, {far, n - 1}}
	for len(todo) > 0 {
		a, b := todo[len(todo)-1][0], todo[len(todo)-1][1]
		todo = todo[:len(todo)-1]
		at, most := -1, off
		for i := a + 1; i < b; i++ {
			if d := toSegment(ring[i], ring[a], ring[b]); d > most {
				at, most = i, d
			}
		}
		if at >= 0 {
			keep[at] = true
			todo = append(todo, [2]int{a, at}, [2]int{at, b})
		}
	}
	var out [][2]float64
	for i, p := range ring {
		if keep[i] {
			out = append(out, [2]float64{math.Round(p[0]*1e4) / 1e4, math.Round(p[1]*1e4) / 1e4})
		}
	}
	return out
}

// toSegment is how far p is from the line between a and b.
func toSegment(p, a, b [2]float64) float64 {
	x, y := b[0]-a[0], b[1]-a[1]
	t := 0.0
	if l := x*x + y*y; l > 0 {
		t = min(1, max(0, ((p[0]-a[0])*x+(p[1]-a[1])*y)/l))
	}
	return math.Hypot(p[0]-a[0]-t*x, p[1]-a[1]-t*y)
}

// Box returns west, south, east and north.
func (s Shape) Box() [4]float64 {
	b := [4]float64{180, 90, -180, -90}
	for _, p := range s {
		for _, q := range p[:min(1, len(p))] {
			for _, x := range q {
				b[0], b[1], b[2], b[3] = min(b[0], x[0]), min(b[1], x[1]), max(b[2], x[0]), max(b[3], x[1])
			}
		}
	}
	return b
}

// Has reports whether a point lies inside.
func (s Shape) Has(p [2]float64) bool {
	for _, poly := range s {
		in := false
		for _, ring := range poly { // a hole turns it around again
			for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
				a, b := ring[i], ring[j]
				if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])+a[0] {
					in = !in
				}
			}
		}
		if in {
			return true
		}
	}
	return false
}

const kmPerDegree = 111.2

// Area is a shape made ready to be held against many places.
type Area struct {
	parts []Shape // of one polygon each
	boxes [][4]float64
}

// Area makes a shape ready.
func (s Shape) Area() Area {
	var a Area
	for _, p := range s {
		a.parts = append(a.parts, Shape{p})
		a.boxes = append(a.boxes, Shape{p}.Box())
	}
	return a
}

// Touches reports whether a place, a point or a line, lies in the area or at
// most within km from it.
func (a Area) Touches(line [][2]float64, within float64) bool {
	for i, s := range a.parts {
		if s.touches(a.boxes[i], line, within) {
			return true
		}
	}
	return false
}

func (s Shape) touches(b [4]float64, line [][2]float64, within float64) bool {
	if len(line) == 0 {
		return false
	}
	south, north, west, east := 90.0, -90.0, 180.0, -180.0
	for _, p := range line {
		south, north, west, east = min(south, p[1]), max(north, p[1]), min(west, p[0]), max(east, p[0])
	}
	// Degrees of longitude are shorter away from the equator.
	narrow := max(0.05, math.Cos((south+north)/2*math.Pi/180))
	more := within / kmPerDegree
	if b[0]-more/narrow > east || b[2]+more/narrow < west || b[1]-more > north || b[3]+more < south {
		return false
	}
	for _, p := range line {
		if s.Has(p) {
			return true
		}
	}
	flat := func(p [2]float64) [2]float64 { return [2]float64{p[0] * narrow, p[1]} }
	if len(line) == 1 {
		if within <= 0 {
			return false
		}
		line = [][2]float64{line[0], line[0]}
	}
	for _, poly := range s {
		for _, ring := range poly {
			for i := 1; i < len(ring); i++ {
				a, b := flat(ring[i-1]), flat(ring[i])
				for j := 1; j < len(line); j++ {
					c, d := flat(line[j-1]), flat(line[j])
					if cross(a, b, c, d) || more > 0 && min(toSegment(a, c, d), toSegment(b, c, d), toSegment(c, a, b), toSegment(d, a, b)) <= more {
						return true
					}
				}
			}
		}
	}
	return false
}

// cross reports whether two lines cross.
func cross(a, b, c, d [2]float64) bool {
	side := func(p, q, r [2]float64) float64 { return (q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0]) }
	return side(a, b, c)*side(a, b, d) < 0 && side(c, d, a)*side(c, d, b) < 0
}
