package ntcip

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The first edition of version 1 had one more object at the front of a
// station's identity, a number of its own, and its place elsewhere. The type
// of the object tells which edition it is.
const (
	essIdentity  = ess + ".2.1"
	essPlace     = ess + ".2.2" // latitude, longitude, vehicle speed, bearing, odometer
	essOldPlace  = ess + ".3"
	essElevation = ess + ".2.3.1.0"
	modules      = devices + ".6.1.3.1" // moduleTableEntry of NTCIP 1201
	moduleCount  = devices + ".6.1.2.0"
)

// firstEdition goes by the second object: the category in the first edition,
// and the description, which is text, in the later one.
func firstEdition(v values) bool {
	_, ok := v.num(essIdentity + ".2.0")
	return ok
}

func stationCategory(v values) int64 {
	if n, ok := v.num(essIdentity + ".2.0"); ok {
		return n
	}
	n, _ := v.num(essIdentity + ".1.0")
	return n
}

func placeOf(v values) string {
	if firstEdition(v) {
		return essOldPlace
	}
	return essPlace
}

func mobileObjects(v values) (out []string) {
	for i := 1; i <= 5; i++ {
		out = append(out, fmt.Sprintf("%s.%d.0", placeOf(v), i))
	}
	return out
}

// putMobile stores where a station on a truck is and how it moves.
func putMobile(identity, v values, out map[string]any) {
	at := placeOf(identity)
	if lat, long, ok := position(v, at); ok {
		out["latitude"], out["longitude"] = lat, long
	}
	reading{conv: scale(1, 255)}.put(v, []string{at + ".3.0"}, "vehicle_speed", out)
	if n, ok := v.num(at + ".4.0"); ok && n > 0 && n < 361 { // 0 is for standing still
		out["vehicle_bearing"] = float64(n)
	}
	if n, ok := v.num(at + ".5.0"); ok {
		out["odometer"] = float64(n) / 1000
	}
}

// position is in millionths of a degree.
func position(v values, at string) (lat, long float64, ok bool) {
	a, ok1 := v.num(at + ".1.0")
	b, ok2 := v.num(at + ".2.0")
	if !ok1 || !ok2 || a < -90e6 || a > 90e6 || b < -180e6 || b > 180e6 || a == 0 && b == 0 {
		return 0, 0, false
	}
	return float64(a) / 1e6, float64(b) / 1e6, true
}

// WeatherInfo is what a station says about itself.
type WeatherInfo struct {
	Description string     `json:"description"`
	Category    string     `json:"category"`
	Elevation   *int64     `json:"elevation,omitempty"` // m above the sea
	Road        []RoadInfo `json:"road"`
	Subsurface  []RoadInfo `json:"subsurface"`
	Equipment   []string   `json:"equipment"` // make, model and version of each part
	Sprayer     bool       `json:"sprayer"`
}

// RoadInfo is a sensor in or below the road.
type RoadInfo struct {
	Location string `json:"location"`
	Surface  string `json:"surface"`         // what it lies in
	Depth    *int64 `json:"depth,omitempty"` // cm below the surface
}

var (
	categories     = names("other", "permanent", "transportable", "mobile")
	pavementTypes  = names("other", "unknown", "asphalt", "open graded asphalt", "concrete", "steel bridge", "concrete bridge", "asphalt overlay bridge", "timber bridge")
	subsurfaceType = names("other", "unknown", "concrete", "asphalt", "open graded asphalt", "gravel", "clay", "loam", "sand", "permafrost", "various aggregates", "air")
)

const mostModules = 20

// WeatherAttributes describes the station, as the attribute station, with
// latitude and longitude for maps if it stays in one place. It gives nothing
// when it did so in the last hour.
func (c *Client) WeatherAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.stationAt) < recheck {
		return nil, nil
	}
	v, err := c.get(essIdentity+".1.0", essIdentity+".2.0", pavementCount, subCount, moduleCount, essElevation, sprayMode3, sprayMode2)
	if err != nil {
		return nil, err
	}
	text := func(v values, oid string) string { b, _ := v.bytes(oid); return strings.TrimSpace(decodeText(b)) }
	count := func(oid string, most int64) int { n, _ := v.num(oid); return int(min(max(n, 0), most)) }
	about, at := essIdentity+".2.0", placeOf(v)
	if firstEdition(v) {
		about = essIdentity + ".3.0"
	}
	ask := []string{about, at + ".1.0", at + ".2.0"}
	pavement, sub, parts := count(pavementCount, mostSensors), count(subCount, mostSensors), count(moduleCount, mostModules)
	for i := 1; i <= pavement; i++ {
		ask = append(ask, rowOf(essPavement, 2, i), rowOf(essPavement, 3, i))
	}
	for i := 1; i <= sub; i++ {
		ask = append(ask, rowOf(essSub, 2, i), rowOf(essSub, 3, i), rowOf(essSub, 4, i))
	}
	for i := 1; i <= parts; i++ {
		ask = append(ask, rowOf(modules, 3, i), rowOf(modules, 4, i), rowOf(modules, 5, i))
	}
	w, err := c.get(ask...)
	if err != nil {
		return nil, err
	}
	info := WeatherInfo{Description: text(w, about), Category: categories(stationCategory(v)), Road: []RoadInfo{}, Subsurface: []RoadInfo{}, Equipment: []string{}}
	if n, ok := v.num(essElevation); ok && n < 8001 {
		info.Elevation = &n
	}
	_, new := v.num(sprayMode3)
	_, old := v.num(sprayMode2)
	info.Sprayer = new || old
	for i := 1; i <= pavement; i++ {
		n, _ := w.num(rowOf(essPavement, 3, i))
		info.Road = append(info.Road, RoadInfo{Location: text(w, rowOf(essPavement, 2, i)), Surface: pavementTypes(n)})
	}
	for i := 1; i <= sub; i++ {
		n, _ := w.num(rowOf(essSub, 3, i))
		r := RoadInfo{Location: text(w, rowOf(essSub, 2, i)), Surface: subsurfaceType(n)}
		if d, ok := w.num(rowOf(essSub, 4, i)); ok && d < 1001 {
			r.Depth = &d
		}
		info.Subsurface = append(info.Subsurface, r)
	}
	for i := 1; i <= parts; i++ {
		var words []string
		for column := 3; column <= 5; column++ {
			if s := text(w, rowOf(modules, column, i)); s != "" {
				words = append(words, s)
			}
		}
		if len(words) > 0 {
			info.Equipment = append(info.Equipment, strings.Join(words, " "))
		}
	}
	out := map[string]any{"station": info}
	if lat, long, ok := position(w, at); ok && stationCategory(v) != 4 {
		out["latitude"], out["longitude"] = lat, long
	}
	c.stationAt = time.Now()
	return out, nil
}

// SetSprayerMode switches the station's road sprayer to off, manual or
// automatic.
func (c *Client) SetSprayerMode(mode string) error {
	n := 0
	for i := 1; i <= 3; i++ {
		if sprayerModes(int64(i)) == mode {
			n = i
		}
	}
	if n == 0 {
		return errors.New("the mode must be off, manual or automatic")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at, _, _, err := c.sprayer()
	if err != nil {
		return err
	}
	return c.set(at, n)
}

// Spray makes the sprayer treat the road once.
func (c *Client) Spray() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, command, mode, err := c.sprayer()
	if err != nil {
		return err
	}
	if mode == 1 {
		return errors.New("the sprayer is switched off: set it to manual or automatic first")
	}
	if err := c.set(command, 3); err != nil {
		return err
	}
	v, err := c.get(sprayError)
	if err != nil {
		return err
	}
	if n, ok := v.num(sprayError); ok && sprayerErrors(n) != "" {
		return fmt.Errorf("the sprayer was told to spray but reports: %s", sprayerErrors(n))
	}
	return nil
}

// sprayer finds the objects for its mode and command: version 2 of the
// standard has others than those after it.
func (c *Client) sprayer() (at, command string, mode int64, err error) {
	v, err := c.get(sprayMode3, sprayMode2)
	if err != nil {
		return "", "", 0, err
	}
	if n, ok := v.num(sprayMode3); ok {
		return sprayMode3, sprayCommand3, n, nil
	}
	if n, ok := v.num(sprayMode2); ok {
		return sprayMode2, sprayCommand2, n, nil
	}
	return "", "", 0, errors.New("this station has no road sprayer")
}
