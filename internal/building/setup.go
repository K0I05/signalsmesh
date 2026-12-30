package building

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// SetupKey is the server attribute that makes an asset a building.
const SetupKey = "building"

const (
	maxParts      = 100 // equipment, and as many meters
	maxExceptions = 300
)

// Types are the kinds of building that people compare.
var Types = []struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}{
	{"arena", "Arena"}, {"office", "Office or town hall"}, {"library", "Library"}, {"community", "Community centre"}, {"pool", "Swimming pool"},
	{"museum", "Museum or theatre"}, {"school", "School"}, {"fire", "Fire or police station"}, {"depot", "Garage or depot"}, {"other", "Other"},
}

// What equipment does.
const (
	Heating = "heating"
	Cooling = "cooling"
)

// Kinds of equipment.
var Kinds = []string{"ventilation", Heating, Cooling, "lighting", "other"}

// Point is a stream of a device.
type Point struct {
	Device string `json:"device"`
	Stream string `json:"stream"`
}

// Item is equipment that should rest while the building is closed.
type Item struct {
	Point          // says whether it runs: more than Over
	Over   float64 `json:"over,omitempty"`
	Kind   string  `json:"kind"`
	Fuel   string  `json:"fuel,omitempty"`
	Power  string  `json:"power,omitempty"`  // a stream of the same device with what it uses now
	Unit   string  `json:"unit,omitempty"`   // of it, kW or W
	Rating float64 `json:"rating,omitempty"` // kW that it uses while it runs, if nothing measures that
}

// Meter counts what the building uses.
type Meter struct {
	Point
	Fuel string `json:"fuel"`
	Now  bool   `json:"now,omitempty"` // it sends power, in kW or W, and not a count that goes up
	Unit string `json:"unit"`
}

// Tariff is what a fuel costs. Fees that do not depend on use are left out.
type Tariff struct {
	Price  *float64 `json:"price,omitempty"` // of one Unit
	Unit   string   `json:"unit,omitempty"`
	Carbon *float64 `json:"carbon,omitempty"` // kg CO₂e per kWh, instead of the usual
}

// Setup is what the server needs to know about a building.
type Setup struct {
	Enabled    bool              `json:"enabled"`
	Type       string            `json:"type"`
	Area       float64           `json:"area,omitempty"` // of all floors, m²
	Region     string            `json:"region,omitempty"`
	TZ         string            `json:"tz"`
	Hours      []Hours           `json:"hours"`
	Holidays   []string          `json:"holidays,omitempty"`
	Exceptions []Exception       `json:"exceptions,omitempty"`
	Before     int               `json:"before"` // minutes that equipment may run before opening
	After      int               `json:"after"`  // and after closing
	Equipment  []Item            `json:"equipment,omitempty"`
	Room       *Point            `json:"room,omitempty"`   // a temperature inside, °C
	HeatTo     *float64          `json:"heatTo,omitempty"` // to which it may be heated while closed
	CoolTo     *float64          `json:"coolTo,omitempty"`
	Outside    *Point            `json:"outside,omitempty"` // the temperature outside, °C
	Meters     []Meter           `json:"meters,omitempty"`
	Tariffs    map[string]Tariff `json:"tariffs,omitempty"`
	Currency   string            `json:"currency,omitempty"`
	Limit      *Limit            `json:"limit,omitempty"`
	// Alone lets whoever asks for another setpoint approve it too, if they
	// may send commands.
	Alone bool `json:"alone,omitempty"`
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{Before: 60, After: 30}
	bad := func(format string, a ...any) (Setup, error) { return s, fmt.Errorf(SetupKey+": "+format, a...) }
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return bad("%w", err)
		}
	}
	if s.Type == "" {
		s.Type = "other"
	}
	if s.TZ == "" {
		s.TZ = "UTC"
	}
	if s.Currency == "" {
		s.Currency = "CAD"
	}
	if _, err := time.LoadLocation(s.TZ); err != nil || s.TZ == "Local" {
		return bad("tz is not a time zone, like America/Halifax")
	}
	known := false
	for _, t := range Types {
		known = known || t.ID == s.Type
	}
	within := func(v *float64, low, high float64) bool { return v == nil || *v >= low && *v <= high }
	switch {
	case !known:
		return bad("type is not one that we know; use other")
	case !(s.Area >= 0 && s.Area <= 5e6):
		return bad("area is in m², up to 5,000,000")
	case !slices.ContainsFunc(Regions, func(r Region) bool { return r.ID == s.Region }):
		return bad("region is not one that we know, like CA-NS; leave it out for elsewhere")
	case s.Before < 0 || s.Before > 12*60 || s.After < 0 || s.After > 12*60:
		return bad("before and after are 0 to 720 minutes")
	case len(s.Hours) > 50 || len(s.Exceptions) > maxExceptions:
		return bad("at most 50 lines of hours and %d exceptions", maxExceptions)
	case len(s.Equipment) > maxParts || len(s.Meters) > maxParts:
		return bad("at most %d pieces of equipment and as many meters", maxParts)
	case !within(s.HeatTo, 0, 30) || !within(s.CoolTo, 10, 45):
		return bad("heatTo is 0 to 30 °C and coolTo 10 to 45 °C")
	case s.Limit != nil && !(s.Limit.PerArea > 0 && s.Limit.PerArea <= 1e4 && s.Limit.Price >= 0 && s.Limit.Price <= 1e6):
		return bad("a limit is more than 0 and at most 10,000 kg CO₂e per m², and its price 0 or more")
	case len(s.Currency) != 3:
		return bad("currency has three letters, like CAD")
	}
	for _, h := range s.Hours {
		if len(h.Days) == 0 || slices.ContainsFunc(h.Days, func(d int) bool { return d < 1 || d > 7 }) {
			return bad("days of the hours are 1 (Monday) to 7 (Sunday)")
		}
		if err := checkTimes(h.From, h.To); err != nil {
			return bad("%w", err)
		}
	}
	for _, h := range s.Holidays {
		if _, ok := holiday(h); !ok {
			return bad("%q is not a holiday that we know; add it as an exception", h)
		}
	}
	for i := range s.Exceptions {
		x := &s.Exceptions[i]
		if x.To == "" {
			x.To = x.From
		}
		a, err1 := time.Parse(time.DateOnly, x.From)
		b, err2 := time.Parse(time.DateOnly, x.To)
		if err1 != nil || err2 != nil || b.Before(a) {
			return bad("an exception goes from one day to the same or a later one, like 2026-12-24")
		}
		if (x.Open == "") != (x.Till == "") {
			return bad("an exception has both times, or none when it is closed")
		}
		if x.Open != "" {
			if err := checkTimes(x.Open, x.Till); err != nil {
				return bad("%w", err)
			}
		}
		if len(x.Note) > 200 {
			return bad("a note is too long")
		}
	}
	seen := map[Point]bool{}
	for i := range s.Equipment {
		x := &s.Equipment[i]
		if x.Fuel == "" {
			x.Fuel = "electricity"
		}
		if x.Power != "" && x.Unit == "" {
			x.Unit = "kW"
		}
		_, ok := fuel(x.Fuel)
		switch {
		case !x.ok() || seen[x.Point]:
			return bad("each piece of equipment needs its own device and stream")
		case !slices.Contains(Kinds, x.Kind):
			return bad("kind of equipment is ventilation, heating, cooling, lighting or other")
		case !ok:
			return bad("%q is not a kind of energy that we know", x.Fuel)
		case x.Power != "" && x.Unit != "kW" && x.Unit != "W" || len(x.Power) > 200:
			return bad("the power of equipment is in kW or W")
		case !(x.Rating >= 0 && x.Rating <= 1e5) || math.IsNaN(x.Over) || math.IsInf(x.Over, 0):
			return bad("the rating of equipment is 0 to 100,000 kW")
		}
		seen[x.Point] = true
	}
	clear(seen)
	for i := range s.Meters {
		x := &s.Meters[i]
		if err := x.check(); err != nil {
			return bad("%w", err)
		}
		if seen[x.Point] {
			return bad("each meter needs its own device and stream")
		}
		seen[x.Point] = true
	}
	for id, t := range s.Tariffs {
		f, ok := fuel(id)
		if !ok {
			return bad("%q is not a kind of energy that we know", id)
		}
		if t.Unit == "" {
			t.Unit = f.Units[0].ID
			s.Tariffs[id] = t
		}
		if _, ok := f.unit(t.Unit); !ok {
			return bad("%s is not sold in %q", f.Name, t.Unit)
		}
		if !within(t.Price, 0, 1e6) || !within(t.Carbon, 0, 10) {
			return bad("a price is 0 or more, and carbon 0 to 10 kg per kWh")
		}
	}
	for _, p := range []*Point{s.Room, s.Outside} {
		if p != nil && !p.ok() {
			return bad("a temperature needs a device and a stream")
		}
	}
	if s.Room == nil && (s.HeatTo != nil || s.CoolTo != nil) {
		return bad("heatTo and coolTo need a room whose temperature is measured")
	}
	return s, nil
}

// check looks for mistakes in a meter, and fills in the usual unit.
func (m *Meter) check() error {
	f, ok := fuel(m.Fuel)
	if !ok {
		return fmt.Errorf("%q is not a kind of energy that we know", m.Fuel)
	}
	if m.Unit == "" {
		if m.Unit = f.Units[0].ID; m.Now {
			m.Unit = "kW"
		}
	}
	if _, ok := f.unit(m.Unit); m.Now && m.Unit != "kW" && m.Unit != "W" || !m.Now && !ok {
		return fmt.Errorf("%s is not counted in %q", f.Name, m.Unit)
	}
	if !m.ok() {
		return errors.New("each meter needs its own device and stream")
	}
	return nil
}

func (p Point) ok() bool {
	return p.Device != "" && p.Stream != "" && len(p.Device) <= 100 && len(p.Stream) <= 200
}

func checkTimes(from, to string) error {
	a, err := clock(from)
	if err != nil {
		return err
	}
	if _, err = clock(to); err != nil {
		return err
	}
	if a == 24*60 || from == to {
		return errors.New("opening hours begin before they end; 00:00 to 24:00 is all day")
	}
	return nil
}

// Zone is the time zone of the building.
func (s Setup) Zone() *time.Location {
	if z, err := time.LoadLocation(s.TZ); err == nil {
		return z
	}
	return time.UTC
}

// Devices are all that the setup names.
func (s Setup) Devices() []string {
	var out []string
	for _, x := range s.Equipment {
		out = append(out, x.Device)
	}
	for _, x := range s.Meters {
		out = append(out, x.Device)
	}
	for _, p := range []*Point{s.Room, s.Outside} {
		if p != nil {
			out = append(out, p.Device)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
