package overview

import (
	"cmp"
	"math"
	"slices"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Marker is a point of the map: one thing, or a group of things that would
// lie on top of each other at that scale.
type Marker struct {
	Kind   string  `json:"kind"` // system, device or asset; for a group system or device
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Status Status  `json:"status"` // of a group the worst
	// Of one thing.
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Type  string `json:"type,omitempty"`
	Level string `json:"level,omitempty"`
	Label string `json:"label,omitempty"`
	// Of a group. Items has all of them when getting closer does not part
	// them.
	Count    int            `json:"count,omitempty"`
	Statuses map[Status]int `json:"statuses,omitempty"`
	Bounds   *Box           `json:"bounds,omitempty"`
	Items    []Marker       `json:"items,omitempty"`
}

// Line is an asset with a course, such as a stretch of road.
type Line struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Status Status       `json:"status"`
	Level  string       `json:"level,omitempty"`
	Label  string       `json:"label,omitempty"`
	Points [][2]float64 `json:"points"`
	Area   bool         `json:"area,omitempty"` // the points go around it
}

// Map is a part of the map.
type Map struct {
	Markers []Marker `json:"markers"`
	Lines   []Line   `json:"lines"`
	More    bool     `json:"more,omitempty"` // there was too much for one answer
}

const (
	tile       = 256
	apart      = 46.0  // pixels between groups
	apartFew   = 26.0  // when there is not much on the map
	few        = 150   // is not much
	foldUnder  = 120.0 // a system smaller than this stands for its equipment
	closest    = 18    // the scale at which people see what is where
	maxMarkers = 2000
	maxLines   = 500
	maxInPlace = 100
)

// pixel is a place in the pixels of a scale.
type pixel struct{ x, y float64 }

func (p Place) at(zoom int) pixel {
	size := tile * math.Exp2(float64(zoom))
	lat := max(-85.05, min(85.05, p.Lat)) * math.Pi / 180
	return pixel{(p.Lon + 180) / 360 * size, (1 - math.Asinh(math.Tan(lat))/math.Pi) / 2 * size}
}

// span is the longer side of a box in pixels.
func (b Box) span(zoom int) float64 {
	a, z := Place{b.North, b.West}.at(zoom), Place{b.South, b.East}.at(zoom)
	return max(z.x-a.x, z.y-a.y)
}

// Map draws a part of the map. The groups depend on the scale, not on the
// part, so they stay as they are when someone moves the map.
func (v *View) Map(part Box, zoom int) Map {
	zoom = max(0, min(22, zoom))
	m := Map{Markers: []Marker{}, Lines: []Line{}}
	folded := map[*System]bool{}
	var systems, devices []Marker
	for _, y := range v.Systems {
		if !y.Told || y.at == nil {
			continue
		}
		folded[y.System] = zoom < closest-1 && (y.box == nil || y.box.span(zoom) <= foldUnder)
		systems = append(systems, Marker{Kind: "system", Lat: y.at.Lat, Lon: y.at.Lon, Status: y.Status, ID: y.ID, Name: y.Name, Type: y.Design.Type, Level: y.Level, Label: y.Label})
	}
	for _, it := range v.Items {
		if it.at == nil {
			continue
		}
		if it.path != nil {
			if box := around(it.path); box.span(zoom) >= 6 {
				if box.meets(part) {
					m.Lines = append(m.Lines, Line{ID: it.ID, Name: it.Name, Status: it.Status, Level: it.Level, Label: it.Label, Points: thin(it.path, zoom), Area: it.area})
				}
				continue
			}
		}
		if slices.ContainsFunc(it.Systems, func(y *System) bool { return folded[y] }) {
			continue
		}
		devices = append(devices, Marker{Kind: string(it.Kind), Lat: it.at.Lat, Lon: it.at.Lon, Status: it.Status, ID: it.ID, Name: it.Name, Type: it.Type, Level: it.Level, Label: it.Label})
	}
	gap := apart
	if len(devices)+len(systems) <= few {
		gap = apartFew
	}
	// Some room around the part, so that a group at its edge does not go
	// away before it is out of sight.
	room := part
	dLat, dLon := (part.North-part.South)*0.1, (part.East-part.West)*0.1
	room.South, room.North, room.West, room.East = room.South-dLat, room.North+dLat, room.West-dLon, room.East+dLon
	for _, list := range [][]Marker{systems, devices} {
		for _, g := range group(list, zoom, gap) {
			if room.holds(Place{g.Lat, g.Lon}) {
				m.Markers = append(m.Markers, g)
			}
		}
	}
	worst := func(a, b Status) int { return cmp.Compare(b.rank(), a.rank()) }
	if len(m.Markers) > maxMarkers {
		slices.SortStableFunc(m.Markers, func(a, b Marker) int { return worst(a.Status, b.Status) })
		m.Markers, m.More = m.Markers[:maxMarkers], true
	}
	if len(m.Lines) > maxLines {
		slices.SortStableFunc(m.Lines, func(a, b Line) int { return worst(a.Status, b.Status) })
		m.Lines, m.More = m.Lines[:maxLines], true
	}
	return m
}

func around(path []Place) Box {
	var b *Box
	for _, p := range path {
		b = b.with(p)
	}
	return *b
}

// thin leaves out corners that nobody can tell apart at a scale.
func thin(path []Place, zoom int) [][2]float64 {
	var out [][2]float64
	var last pixel
	for i, p := range path {
		at := p.at(zoom)
		if i == 0 || i == len(path)-1 || math.Abs(at.x-last.x)+math.Abs(at.y-last.y) >= 3 {
			out = append(out, [2]float64{p.Lat, p.Lon})
			last = at
		}
	}
	return out
}

// group joins markers that are less than gap pixels from the first of a
// group. The order of the list decides, so the same list gives the same
// groups.
func group(list []Marker, zoom int, gap float64) []Marker {
	type cell struct{ x, y int }
	type bunch struct {
		at       pixel
		lat, lon float64 // sums
		in       []int
	}
	var all []*bunch
	grid := map[cell][]*bunch{}
	for i, m := range list {
		at := Place{m.Lat, m.Lon}.at(zoom)
		c := cell{int(math.Floor(at.x / gap)), int(math.Floor(at.y / gap))}
		var best *bunch
		near := gap * gap
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				for _, b := range grid[cell{c.x + dx, c.y + dy}] {
					if d := (b.at.x-at.x)*(b.at.x-at.x) + (b.at.y-at.y)*(b.at.y-at.y); d < near {
						best, near = b, d
					}
				}
			}
		}
		if best == nil {
			best = &bunch{at: at}
			all = append(all, best)
			grid[c] = append(grid[c], best)
		}
		best.lat, best.lon, best.in = best.lat+m.Lat, best.lon+m.Lon, append(best.in, i)
	}
	out := make([]Marker, 0, len(all))
	for _, b := range all {
		n := len(b.in)
		if n == 1 {
			out = append(out, list[b.in[0]])
			continue
		}
		kind := list[b.in[0]].Kind
		if kind == string(model.KindAsset) {
			kind = string(model.KindDevice)
		}
		g := Marker{Kind: kind, Lat: b.lat / float64(n), Lon: b.lon / float64(n), Status: Hidden, Count: n, Statuses: map[Status]int{}}
		for _, i := range b.in {
			g.Status = worse(g.Status, list[i].Status)
			g.Statuses[list[i].Status]++
			g.Bounds = g.Bounds.with(Place{list[i].Lat, list[i].Lon})
		}
		if g.Bounds.span(closest) < gap {
			for _, i := range b.in[:min(n, maxInPlace)] {
				g.Items = append(g.Items, list[i])
			}
			slices.SortStableFunc(g.Items, func(a, b Marker) int {
				return cmp.Or(cmp.Compare(b.Status.rank(), a.Status.rank()), Natural(a.Name, b.Name))
			})
		}
		out = append(out, g)
	}
	return out
}
