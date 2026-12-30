package building

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// MaxFloors is how many floors a building can have.
	MaxFloors = 60
	maxRooms  = 200 // on a floor
	maxCorner = 60
)

// Room is a part of a floor.
type Room struct {
	Name string `json:"name"`
	// Corners are where it is on the drawing, from 0 to 1 across and down.
	// Without them it is only in the list.
	Corners [][2]float64 `json:"corners,omitempty"`
	Inside  *Point       `json:"inside,omitempty"` // its temperature, °C
	// Low and High are between which it is comfortable.
	Low      *float64  `json:"low,omitempty"`
	High     *float64  `json:"high,omitempty"`
	Setpoint *Setpoint `json:"setpoint,omitempty"`
	// Air is its carbon dioxide, ppm. Without it, that of the device that
	// measures its temperature counts, if it sends co2.
	Air    *Point   `json:"air,omitempty"`
	AirMax *float64 `json:"airMax,omitempty"` // above it needs fresh air
}

// Setpoint is the temperature that a room is kept at, which people can ask
// to change.
type Setpoint struct {
	Point          // that says it, and is written to
	Min   float64  `json:"min"` // nobody can ask for less
	Max   float64  `json:"max"`
	Usual *float64 `json:"usual,omitempty"` // to which it goes back after a while; without it, what it was
}

// AirFrom is where its carbon dioxide comes from, or nil.
func (r Room) AirFrom() *Point {
	if r.Air == nil && r.Inside != nil {
		return &Point{r.Inside.Device, "co2"}
	}
	return r.Air
}

// Floor is one storey with its rooms.
type Floor struct {
	Name  string `json:"name"`
	Rooms []Room `json:"rooms"`
}

// Check looks for mistakes, and fills in what is usual.
func (f *Floor) Check() error {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" || len(f.Name) > 100 {
		return errors.New("a floor needs a name of at most 100 characters")
	}
	if len(f.Rooms) > maxRooms {
		return fmt.Errorf("at most %d rooms on a floor", maxRooms)
	}
	names := map[string]bool{}
	for i := range f.Rooms {
		r := &f.Rooms[i]
		r.Name = strings.TrimSpace(r.Name)
		bad := func(what string) error { return fmt.Errorf("%s: %s", r.Name, what) }
		between := func(v *float64, low, high float64) bool { return v == nil || *v >= low && *v <= high }
		switch {
		case r.Name == "" || len(r.Name) > 100:
			return errors.New("each room needs a name of at most 100 characters")
		case names[r.Name]:
			return bad("two rooms on a floor have this name")
		case len(r.Corners) != 0 && (len(r.Corners) < 3 || len(r.Corners) > maxCorner):
			return bad("a room has 3 to 60 corners")
		case slices.ContainsFunc(r.Corners, func(c [2]float64) bool { return !(c[0] >= 0 && c[0] <= 1 && c[1] >= 0 && c[1] <= 1) }):
			return bad("corners are from 0 to 1")
		case r.Inside != nil && !r.Inside.ok():
			return bad("its temperature needs a device and a stream")
		case !between(r.Low, -40, 60) || !between(r.High, -40, 60) || r.Low != nil && r.High != nil && *r.Low >= *r.High:
			return bad("the comfortable range goes from a lower to a higher temperature")
		}
		if r.Air != nil && !r.Air.ok() {
			return bad("its carbon dioxide needs a device and a stream")
		}
		if !between(r.AirMax, 500, 10000) {
			return bad("fresh air is needed above 500 to 10,000 ppm")
		}
		names[r.Name] = true
		if p := r.Setpoint; p != nil {
			switch {
			case !p.ok():
				return bad("its setpoint needs a device and a stream")
			case !(p.Min >= -40 && p.Max <= 60 && p.Min < p.Max):
				return bad("the setpoint needs a lowest and a highest value")
			case !between(p.Usual, p.Min, p.Max):
				return bad("the usual setpoint is between the lowest and the highest")
			}
		}
	}
	if f.Rooms == nil {
		f.Rooms = []Room{}
	}
	return nil
}
