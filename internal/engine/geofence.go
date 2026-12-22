package engine

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/K0I05/signalsmesh/internal/expr"
)

const (
	maxZones       = 20
	maxShapes      = 100
	maxShapePoints = 2000
)

// Suffixes of the streams a geofence writes for each zone.
const (
	zoneInside = ".inside" // 1 or 0
	zoneEvent  = ".event"  // "entered" or "left", written only on a change
)

// Shape is a polygon or a circle, in degrees.
type Shape struct {
	Polygon [][2]float64 `json:"polygon,omitempty"` // [lat, lon] corners
	Circle  *Circle      `json:"circle,omitempty"`
}

// Circle is an area around a point.
type Circle struct {
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Radius float64 `json:"radius"` // metres
}

func goodPoint(lat, lon float64) bool { return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 }

func (s Shape) validate() error {
	if (len(s.Polygon) == 0) == (s.Circle == nil) {
		return errors.New("a shape is either a polygon or a circle")
	}
	if c := s.Circle; c != nil {
		if !goodPoint(c.Lat, c.Lon) || !(c.Radius > 0) {
			return errors.New("a circle needs lat, lon and a radius in metres")
		}
		return nil
	}
	if len(s.Polygon) < 3 || len(s.Polygon) > maxShapePoints {
		return fmt.Errorf("a polygon needs 3 to %d corners", maxShapePoints)
	}
	for _, p := range s.Polygon {
		if !goodPoint(p[0], p[1]) {
			return fmt.Errorf("polygon corner [%g, %g] is not [lat, lon] in degrees", p[0], p[1])
		}
	}
	return nil
}

// Contains reports whether the point lies in the shape. Polygons are taken
// as flat, which is fine for sites and regions but not across the 180°
// meridian.
func (s Shape) Contains(lat, lon float64) bool {
	if s.Circle != nil {
		return expr.Distance(lat, lon, s.Circle.Lat, s.Circle.Lon) <= s.Circle.Radius
	}
	in := false
	for i, j := 0, len(s.Polygon)-1; i < len(s.Polygon); j, i = i, i+1 {
		a, b := s.Polygon[i], s.Polygon[j]
		if (a[0] > lat) != (b[0] > lat) && lon < (b[1]-a[1])*(lat-a[0])/(b[0]-a[0])+a[1] {
			in = !in
		}
	}
	return in
}

// ParseShapes reads an attribute holding one shape or a list of them.
func ParseShapes(raw json.RawMessage) ([]Shape, error) {
	var many []Shape
	if err := json.Unmarshal(raw, &many); err != nil {
		var one Shape
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, errors.New("not a shape: {\"polygon\": [[lat, lon], ...]} or {\"circle\": {\"lat\", \"lon\", \"radius\"}}")
		}
		many = []Shape{one}
	}
	if len(many) > maxShapes {
		return nil, fmt.Errorf("at most %d shapes", maxShapes)
	}
	for _, s := range many {
		if err := s.validate(); err != nil {
			return nil, err
		}
	}
	return many, nil
}

func (c *calculation) compileZones() error {
	s := &c.spec
	if s.Position == nil {
		s.Position = &Position{Lat: "latitude", Lon: "longitude"}
	}
	if !streamName.MatchString(s.Position.Lat) || !streamName.MatchString(s.Position.Lon) || s.Position.Lat == s.Position.Lon {
		return errors.New("position needs the lat and lon streams")
	}
	if len(s.Zones) == 0 || len(s.Zones) > maxZones {
		return fmt.Errorf("give 1 to %d zones", maxZones)
	}
	seen := map[string]bool{}
	for i := range s.Zones {
		z := &s.Zones[i]
		if !streamName.MatchString(z.Name + zoneInside) {
			return fmt.Errorf("zone %q: names use letters, digits, _ . - (max 57)", z.Name)
		}
		if seen[z.Name] {
			return fmt.Errorf("zone %q is given twice", z.Name)
		}
		seen[z.Name] = true
		if (len(z.Shapes) == 0) == (z.Attribute == "") {
			return fmt.Errorf("zone %q needs either shapes or an attribute", z.Name)
		}
		if len(z.Shapes) > maxShapes {
			return fmt.Errorf("zone %q: at most %d shapes", z.Name, maxShapes)
		}
		for _, sh := range z.Shapes {
			if err := sh.validate(); err != nil {
				return fmt.Errorf("zone %q: %w", z.Name, err)
			}
		}
		if z.Attribute == "" && z.From != nil {
			return fmt.Errorf("zone %q: from goes with attribute", z.Name)
		}
		if z.Attribute != "" && !streamName.MatchString(z.Attribute) {
			return fmt.Errorf("zone %q: bad attribute name", z.Name)
		}
		if err := z.From.validate(); err != nil {
			return fmt.Errorf("zone %q: %w", z.Name, err)
		}
	}
	return nil
}
