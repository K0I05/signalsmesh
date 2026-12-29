package stretch

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	// RoadM is how long a road made from a file may be before it is divided.
	RoadM = 50000.0
	// roadPoints and roadParts keep it small enough for an attribute.
	roadPoints = 600
	roadParts  = 200
	// near is how far apart lines may end and begin to be joined, m.
	near = 3.0
	// straight is how far a line may move when points are left out, m.
	straight = 5.0
	// MostRoads is how many roads one file may make.
	MostRoads = 500
	mostLines = 200000
	// scrap is how short a line may be that touches none of the others with
	// its name. Such ends and links at junctions are left out, m.
	scrap = 500.0
)

// Road is a road from a file.
type Road struct {
	Name  string
	Line  []Point
	Parts []Part
	M     float64 // how long it is
}

// nameKeys are the properties that a name is taken from, the first that has
// one. The second line is the National Road Network of Canada.
var nameKeys = []string{"name", "ref", "road", "route",
	"rtnumber1", "rtename1en", "l_stname_c", "r_stname_c", "fullname"}

// Read makes roads from GeoJSON with lines in degrees. Lines with the same
// name that meet become one road. key is the property with the name; if it is
// empty, the usual ones are looked at. Lines without a name are counted.
func Read(b []byte, key string) (roads []Road, nameless int, err error) {
	var in struct {
		Type     string `json:"type"`
		Features []struct {
			Properties map[string]any `json:"properties"`
			Geometry   *struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if json.Unmarshal(b, &in) != nil || in.Type != "FeatureCollection" {
		return nil, 0, errors.New("the file is not a GeoJSON FeatureCollection")
	}
	by := map[string][]lineIn{}
	var names []string
	lines := 0
	for i, f := range in.Features {
		if f.Geometry == nil {
			continue
		}
		var all [][][]float64
		switch f.Geometry.Type {
		case "LineString":
			all = make([][][]float64, 1)
			err = json.Unmarshal(f.Geometry.Coordinates, &all[0])
		case "MultiLineString":
			err = json.Unmarshal(f.Geometry.Coordinates, &all)
		default:
			continue
		}
		if err != nil {
			return nil, 0, fmt.Errorf("feature %d: its coordinates cannot be read", i+1)
		}
		name := nameIn(f.Properties, key)
		if name == "" {
			nameless++
			continue
		}
		if by[name] == nil {
			names = append(names, name)
		}
		for _, l := range all {
			x := lineIn{bridge: isBridge(f.Properties), surface: surfaceIn(f.Properties)}
			for _, c := range l {
				if len(c) < 2 || !(math.Abs(c[0]) <= 180) || !(math.Abs(c[1]) <= 90) {
					return nil, 0, fmt.Errorf("feature %d: its coordinates are not longitude and latitude in degrees (EPSG:4326)", i+1)
				}
				if p := (Point{Lat: c[1], Lon: c[0]}); len(x.line) == 0 || p != x.line[len(x.line)-1] {
					x.line = append(x.line, p)
				}
			}
			if len(x.line) > 1 {
				by[name] = append(by[name], x)
				if lines++; lines > mostLines {
					return nil, 0, fmt.Errorf("the file has more than %d lines", mostLines)
				}
			}
		}
	}
	slices.Sort(names)
	for _, n := range names {
		// The longest first: it is the one people mean by the name. The parts
		// of a long one stay in their order.
		var whole [][]Road
		for _, c := range chains(by[n]) {
			whole = append(whole, roadsOf(c))
		}
		slices.SortStableFunc(whole, func(a, b []Road) int { return int(length(b) - length(a)) })
		var own []Road
		for i, w := range whole {
			if i == 0 || length(w) >= scrap {
				own = append(own, w...)
			}
		}
		for i := range own {
			own[i].Name = n
			if i > 0 {
				own[i].Name = fmt.Sprintf("%s (%d)", n, i+1)
			}
		}
		roads = append(roads, own...)
	}
	if len(roads) == 0 {
		if nameless > 0 {
			return nil, nameless, errors.New("no line has a name; say which property holds it")
		}
		return nil, 0, errors.New("the file has no lines")
	}
	return roads, nameless, nil
}

func length(all []Road) float64 {
	m := 0.0
	for _, r := range all {
		m += r.M
	}
	return m
}

func nameIn(p map[string]any, key string) string {
	keys := nameKeys
	if key != "" {
		keys = []string{strings.ToLower(key)}
	}
	for _, k := range keys {
		for have, v := range p {
			if strings.ToLower(have) != k {
				continue
			}
			s := ""
			switch v := v.(type) {
			case string:
				s = strings.Join(strings.Fields(v), " ")
			case float64:
				s = strconv.FormatFloat(v, 'f', -1, 64)
			}
			// What the National Road Network says where there is none.
			if s != "" && s != "None" && s != "Unknown" && s != "-1" {
				if _, err := strconv.Atoi(s); err == nil && k != "name" && key == "" {
					s = "Route " + s
				}
				if r := []rune(s); len(r) > 150 {
					s = string(r[:150])
				}
				return s
			}
		}
	}
	return ""
}

func isBridge(p map[string]any) bool {
	for k, v := range p {
		switch strings.ToLower(k) {
		case "bridge":
			switch v := v.(type) {
			case bool:
				return v
			case string:
				return v != "" && !strings.EqualFold(v, "no") && !strings.EqualFold(v, "false") && v != "0"
			case float64:
				return v != 0
			}
		case "structtype":
			s, _ := v.(string)
			return strings.Contains(strings.ToLower(s), "bridge")
		}
	}
	return false
}

func surfaceIn(p map[string]any) string {
	for k, v := range p {
		s, _ := v.(string)
		if strings.EqualFold(k, "surface") && strings.HasPrefix(strings.ToLower(s), "concrete") || strings.EqualFold(k, "pavsurf") && strings.EqualFold(s, "rigid") {
			return "concrete"
		}
	}
	return ""
}

type lineIn struct {
	line    []Point
	bridge  bool
	surface string
}

// chains joins lines that meet end to end. Where more than two meet, which
// is a junction, any two of them that are not taken yet go on.
func chains(all []lineIn) [][]lineIn {
	cell := func(p Point) [2]int { return [2]int{int(math.Round(p.Lat * 1e4)), int(math.Round(p.Lon * 1e4))} }
	ends := map[[2]int][]int{}
	for i, l := range all {
		a, b := cell(l.line[0]), cell(l.line[len(l.line)-1])
		ends[a] = append(ends[a], i)
		if b != a {
			ends[b] = append(ends[b], i)
		}
	}
	used := make([]bool, len(all))
	// next takes a line that goes on from p, turned to begin there.
	next := func(p Point) (lineIn, bool) {
		c := cell(p)
		for i := -1; i <= 1; i++ {
			for j := -1; j <= 1; j++ {
				for _, k := range ends[[2]int{c[0] + i, c[1] + j}] {
					l := all[k]
					switch {
					case used[k]:
						continue
					case Km(p, l.line[0])*1000 <= near:
					case Km(p, l.line[len(l.line)-1])*1000 <= near:
						l = turned(l)
					default:
						continue
					}
					used[k] = true
					return l, true
				}
			}
		}
		return lineIn{}, false
	}
	var out [][]lineIn
	for i, l := range all {
		if used[i] {
			continue
		}
		used[i] = true
		after := []lineIn{l}
		for {
			last := after[len(after)-1].line
			x, ok := next(last[len(last)-1])
			if !ok {
				break
			}
			after = append(after, x)
		}
		var before []lineIn
		for first := l.line[0]; ; {
			x, ok := next(first)
			if !ok {
				break
			}
			before = append(before, turned(x))
			first = x.line[len(x.line)-1]
		}
		slices.Reverse(before)
		out = append(out, append(before, after...))
	}
	return out
}

func turned(l lineIn) lineIn {
	l.line = slices.Clone(l.line)
	slices.Reverse(l.line)
	return l
}

// roadsOf makes one road of a chain, or several if it is long.
func roadsOf(chain []lineIn) []Road {
	var out []Road
	var r Road
	flush := func() {
		if len(r.Line) > 1 {
			for i, p := range r.Line {
				r.Line[i] = Point{math.Round(p.Lat*1e5) / 1e5, math.Round(p.Lon*1e5) / 1e5}
			}
			out = append(out, r)
		}
		r = Road{}
	}
	for _, l := range chain {
		line := thin(l.line)
		for len(line) > 1 {
			// As much of the line as still fits.
			n, m := 1, 0.0
			for ; n < len(line); n++ {
				d := 1000 * Km(line[n-1], line[n])
				if n > 1 && (r.M+m+d > RoadM || len(r.Line)+n >= roadPoints) {
					break
				}
				m += d
			}
			if len(r.Line) > 0 && (r.M+m > RoadM || len(r.Line)+n > roadPoints || len(r.Parts) >= roadParts) {
				flush()
				continue
			}
			if l.bridge || l.surface != "" {
				if k := len(r.Parts); k > 0 && r.Parts[k-1].To == math.Round(r.M) && r.Parts[k-1].Bridge == l.bridge && r.Parts[k-1].Surface == l.surface {
					r.Parts[k-1].To = math.Round(r.M + m)
				} else if math.Round(r.M+m) > math.Round(r.M) {
					r.Parts = append(r.Parts, Part{From: math.Round(r.M), To: math.Round(r.M + m), Bridge: l.bridge, Surface: l.surface})
				}
			}
			if len(r.Line) == 0 {
				r.Line = append(r.Line, line[0])
			}
			r.Line = append(r.Line, line[1:n]...)
			r.M += m
			if line = line[n-1:]; len(line) > 1 {
				flush()
			}
		}
	}
	flush()
	return out
}

// thin leaves out points that hardly change the line.
func thin(line []Point) []Point {
	keep := make([]bool, len(line))
	keep[0], keep[len(line)-1] = true, true
	todo := [][2]int{{0, len(line) - 1}}
	for len(todo) > 0 {
		a, b := todo[len(todo)-1][0], todo[len(todo)-1][1]
		todo = todo[:len(todo)-1]
		far, at := straight, -1
		for i := a + 1; i < b; i++ {
			if d := away(line[i], line[a], line[b]); d > far {
				far, at = d, i
			}
		}
		if at >= 0 {
			keep[at] = true
			todo = append(todo, [2]int{a, at}, [2]int{at, b})
		}
	}
	var out []Point
	for i, k := range keep {
		if k {
			out = append(out, line[i])
		}
	}
	return out
}

// away is how far p is from the straight line between a and b, in m.
func away(p, a, b Point) float64 {
	const degree = 111200.0
	c := math.Cos(a.Lat * math.Pi / 180)
	px, py := (p.Lon-a.Lon)*c*degree, (p.Lat-a.Lat)*degree
	bx, by := (b.Lon-a.Lon)*c*degree, (b.Lat-a.Lat)*degree
	t := 0.0
	if l := bx*bx + by*by; l > 0 {
		t = min(max((px*bx+py*by)/l, 0), 1)
	}
	return math.Hypot(px-t*bx, py-t*by)
}
