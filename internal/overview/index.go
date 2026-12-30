// Package overview tells how all devices, assets and systems are doing at a
// glance: what is on the map, grouped for its scale, and what needs someone.
//
// An Index is made from what the store knows, now and then, for the whole
// install. A View is what one person may see of it.
package overview

import (
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/warning"
)

// Status is how something is doing.
type Status string

// The statuses, the least urgent first.
const (
	Hidden    Status = "hidden"    // shared without what would tell
	OK        Status = "ok"        // sends data, no alarm
	None      Status = "none"      // never sent anything
	Quiet     Status = "quiet"     // sent nothing for longer than usual
	Attention Status = "attention" // someone should look
	Urgent    Status = "urgent"    // at once
)

// Statuses lists them in that order.
var Statuses = []Status{Hidden, OK, None, Quiet, Attention, Urgent}

func (s Status) rank() int { return slices.Index(Statuses, s) }

// worse returns the more urgent of two.
func worse(a, b Status) Status {
	if b.rank() > a.rank() {
		return b
	}
	return a
}

// positions are the streams or attributes that say where something is.
var positions = [][2]string{{"latitude", "longitude"}, {"lat", "lon"}, {"lat", "lng"}}

// PositionStreams and PositionNotes are what an Index needs to place things.
var (
	PositionStreams = []string{"latitude", "longitude", "lat", "lon", "lng"}
	PositionNotes   = append(slices.Clone(PositionStreams), model.PathAttribute, model.AreaAttribute, vehicle.SetupKey)
)

// setScopes are the scopes of attributes that people set, the one that counts
// most first. What a device says about itself is in the client scope.
var setScopes = []string{store.ScopeServer, store.ScopeShared}

// Place is a point on the map.
type Place struct{ Lat, Lon float64 }

// Item is a device or an asset.
type Item struct {
	model.Resource
	Type    string // name of its device type
	Seen    time.Time
	Quiet   bool // sent nothing for longer than usual
	Status  Status
	Alarms  []store.OpenAlarm
	Systems []*System
	// Of the state of a system it tells.
	Level, Label string

	at      *Place // where it is on the map
	path    []Place
	area    bool     // path goes around it
	sent    *Place   // where it says it is, in streams
	streams []string // those
	sentAt  time.Time
	stateIn string    // the stream that Level was read from
	follows []*System // whose state it shows, see model.SystemPart.Follows
}

// System is a system with its equipment.
type System struct {
	model.System
	Design model.SystemDesign
	Parts  [][]*Item // like Design.Parts
	// Level is the state, empty if nothing tells it. Label says it in words.
	Level, Label string
	StateAt      time.Time
	Status       Status
	Alarms       int // open, of its equipment
	Unacked      int
	Silent       int       // devices that went quiet
	Since        time.Time // since when something is wrong, if that is known

	all    []*Item
	labels map[string]string // its own, and those all its equipment has
	at     *Place
	box    *Box // around its equipment
}

// Index is how everything is doing at one moment.
type Index struct {
	At      time.Time
	Items   []*Item // by ID
	Systems []*System
	byID    map[string]*Item
	sysByID map[string]*System
}

// Item returns a device or asset, nil if there is none.
func (x *Index) Item(id string) *Item { return x.byID[id] }

// System returns a system, nil if there is none.
func (x *Index) System(id string) *System { return x.sysByID[id] }

// Members returns all equipment of the system, each once.
func (y *System) Members() []*Item { return y.all }

// Place returns where the system is, nil if nothing tells.
func (y *System) Place() *Place { return y.at }

// Build makes an index.
func Build(g *store.Glance, now time.Time) *Index {
	x := &Index{At: now, byID: map[string]*Item{}, sysByID: map[string]*System{}}
	alarms := map[string][]store.OpenAlarm{}
	for _, a := range g.Alarms {
		alarms[a.ResourceID] = append(alarms[a.ResourceID], a)
	}
	for _, r := range g.Resources {
		it := &Item{Resource: r, Seen: g.Seen[r.ID], Alarms: alarms[r.ID]}
		if r.DeviceTypeID != nil {
			it.Type = g.Types[*r.DeviceTypeID]
		}
		it.Status = statusOf(it, now)
		it.place(g.Positions[r.ID], g.Notes[r.ID])
		x.Items = append(x.Items, it)
		x.byID[r.ID] = it
	}
	sites := newSites(x.Items)
	for _, s := range g.Systems {
		y := &System{System: s, Design: g.DesignOf(s)}
		y.collect(x, sites, g.Parents)
		y.tell(g.States, now)
		y.locate()
		x.Systems = append(x.Systems, y)
		x.sysByID[y.ID] = y
	}
	return x
}

func statusOf(it *Item, now time.Time) Status {
	s := OK
	if it.Kind == model.KindDevice {
		switch {
		case it.Seen.IsZero():
			s = None
		case now.Sub(it.Seen) > QuietAfter(it.Labels):
			s, it.Quiet = Quiet, true
		}
	}
	for _, a := range it.Alarms {
		s = worse(s, ofSeverity(a.Severity))
	}
	return s
}

func ofSeverity(severity string) Status {
	if severity == "critical" || severity == "major" {
		return Urgent
	}
	return Attention
}

var quietLabel = regexp.MustCompile(`^\s*(\d+(?:\.\d+)?)\s*([smhd])\s*$`)

// QuietAfter is how long a device may be silent: an hour, or what its label
// quiet_after says, like 10m, 26h or 2d. The app has the same rule.
func QuietAfter(labels map[string]string) time.Duration {
	if m := quietLabel.FindStringSubmatch(labels["quiet_after"]); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		if d := n * float64(unit); d > 0 && d < math.MaxInt64 {
			return time.Duration(d)
		}
	}
	return time.Hour
}

// place reads where it is. A position that people set counts before the one a
// device reports, which may be wrong.
func (it *Item) place(streams map[string]store.Point, notes map[string]store.Attribute) {
	for _, scope := range append(slices.Clone(setScopes), store.ScopeClient) {
		if a, ok := notes[scope+"/"+model.PathAttribute]; ok && it.path == nil {
			it.path = line(a.Value)
		}
	}
	for _, scope := range setScopes {
		if a, ok := notes[scope+"/"+model.AreaAttribute]; ok && it.path == nil {
			if ring, err := farm.ParseArea(a.Value); err == nil {
				it.path, it.area = line(a.Value), true
				lat, lon := farm.Middle(ring)
				it.at = &Place{lat, lon}
				return
			}
		}
	}
	if it.path != nil {
		middle := it.path[len(it.path)/2]
		it.at = &middle
		return
	}
	for _, p := range positions {
		lat, ok1 := streams[p[0]].Value.(float64)
		lon, ok2 := streams[p[1]].Value.(float64)
		if ok1 && ok2 && model.OnEarth(lat, lon) {
			it.sent, it.streams, it.sentAt = &Place{lat, lon}, p[:], streams[p[0]].TS
			break
		}
	}
	// But a vehicle is where it says it is, not where someone once put it.
	if _, ok := notes[store.ScopeServer+"/"+vehicle.SetupKey]; ok && it.sent != nil {
		it.at = it.sent
		return
	}
	for _, scope := range setScopes {
		if it.at = noted(notes, scope); it.at != nil {
			return
		}
	}
	if it.at = it.sent; it.at == nil {
		it.at = noted(notes, store.ScopeClient)
	}
}

// PlaceOf returns where something with these streams and attributes, by
// "scope/key", is on a map. It is nil if nothing tells.
func PlaceOf(streams map[string]store.Point, notes map[string]store.Attribute) *Place {
	var it Item
	it.place(streams, notes)
	return it.at
}

// LineOf returns the line that something with these attributes is drawn as, or
// nil if it has none.
func LineOf(notes map[string]store.Attribute) []Place {
	var it Item
	it.place(nil, notes)
	if it.area {
		return nil
	}
	return it.path
}

// noted reads a position from the attributes of one scope.
func noted(notes map[string]store.Attribute, scope string) *Place {
	for _, p := range positions {
		var lat, lon *float64
		if json.Unmarshal(notes[scope+"/"+p[0]].Value, &lat) == nil && json.Unmarshal(notes[scope+"/"+p[1]].Value, &lon) == nil &&
			lat != nil && lon != nil && model.OnEarth(*lat, *lon) {
			return &Place{*lat, *lon}
		}
	}
	return nil
}

// line reads the corners of a line, nil if it is none.
func line(v json.RawMessage) []Place {
	var corners [][]float64
	if json.Unmarshal(v, &corners) != nil || len(corners) < 2 {
		return nil
	}
	out := make([]Place, len(corners))
	for i, c := range corners {
		if len(c) != 2 || !model.OnEarth(c[0], c[1]) {
			return nil
		}
		out[i] = Place{c[0], c[1]}
	}
	return out
}

// sites finds what has a label without looking at everything each time.
type sites struct {
	items []*Item
	by    map[string]map[string][]*Item
}

func newSites(items []*Item) *sites { return &sites{items: items, by: map[string]map[string][]*Item{}} }

func (s *sites) with(labels map[string]string) []*Item {
	var least []*Item
	first := true
	for k, v := range labels {
		if s.by[k] == nil {
			s.by[k] = map[string][]*Item{}
			for _, it := range s.items {
				if v, ok := it.Labels[k]; ok {
					s.by[k][v] = append(s.by[k][v], it)
				}
			}
		}
		if l := s.by[k][v]; first || len(l) < len(least) {
			least, first = l, false
		}
	}
	var out []*Item
	for _, it := range least {
		if has(it.Labels, labels) {
			out = append(out, it)
		}
	}
	return out
}

func has(labels, want map[string]string) bool {
	for k, v := range want {
		if got, ok := labels[k]; !ok || got != v {
			return false
		}
	}
	return true
}

// collect finds the equipment of the system. All of it is in the workspace of
// the system or in one inside it.
func (y *System) collect(x *Index, s *sites, parents map[string]string) {
	parent := func(id string) (string, bool) { p, ok := parents[id]; return p, ok }
	owned := map[string]bool{}
	mine := func(ws string) bool {
		ok, known := owned[ws]
		if !known {
			ok = slices.Contains(access.Ancestors(ws, parent), y.OwnerWorkspace)
			owned[ws] = ok
		}
		return ok
	}
	var here []*Item
	if len(y.Spec.Site) > 0 {
		here = s.with(y.Spec.Site)
	} else if y.Spec.Whole {
		for _, it := range x.Items {
			if mine(it.OwnerWorkspace) {
				here = append(here, it)
			}
		}
	}
	y.Parts = make([][]*Item, len(y.Design.Parts))
	in := map[*Item]bool{}
	add := func(part int, it *Item) {
		if it != nil && mine(it.OwnerWorkspace) && !slices.Contains(y.Parts[part], it) {
			y.Parts[part] = append(y.Parts[part], it)
			if !in[it] {
				in[it] = true
				y.all = append(y.all, it)
				it.Systems = append(it.Systems, y)
			}
		}
	}
	rest := []int{}
	for i, p := range y.Design.Parts {
		for _, id := range y.Spec.Members[p.Key] {
			add(i, x.byID[id])
		}
		if len(p.Labels) == 0 {
			rest = append(rest, i)
			continue
		}
		for _, it := range here {
			if has(it.Labels, p.Labels) {
				add(i, it)
			}
		}
	}
	for _, i := range rest {
		for _, it := range here {
			if !in[it] {
				add(i, it)
			}
		}
	}
	for i := range y.Parts {
		slices.SortStableFunc(y.Parts[i], func(a, b *Item) int { return Natural(a.Name, b.Name) })
	}
	y.labels = map[string]string{}
	if len(y.all) > 0 {
		for k, v := range y.all[0].Labels {
			if !slices.ContainsFunc(y.all, func(it *Item) bool { return it.Labels[k] != v }) {
				y.labels[k] = v
			}
		}
	}
	for k, v := range y.Spec.Site {
		y.labels[k] = v
	}
	for k, v := range y.Labels {
		y.labels[k] = v
	}
}

// tell works out the state and the status.
func (y *System) tell(states map[string]map[string]store.Point, now time.Time) {
	y.Status = None
	if len(y.all) > 0 && !slices.ContainsFunc(y.all, func(it *Item) bool { return it.Kind == model.KindDevice }) {
		y.Status = OK
	}
	since := func(t time.Time) {
		if y.Since.IsZero() || t.Before(y.Since) {
			y.Since = t
		}
	}
	for _, it := range y.all {
		if it.Kind == model.KindDevice && it.Status != None && y.Status == None {
			y.Status = OK
		}
		if it.Quiet {
			y.Silent++
			since(it.Seen)
		}
		for _, a := range it.Alarms {
			y.Alarms++
			if !a.Acked {
				y.Unacked++
			}
			y.Status = worse(y.Status, ofSeverity(a.Severity))
			since(a.RaisedAt)
		}
	}
	if y.Silent > 0 {
		y.Status = worse(y.Status, Attention)
	}
	if spec := y.Spec.WarningOf(y.Design); spec != nil && y.Spec.WarningMode != model.WarningOff {
		y.warned(spec, states[y.ID], now)
		y.lead()
		return
	}
	st := y.Design.State
	if st == nil {
		return
	}
	var telling []*Item
	for i, p := range y.Design.Parts {
		if slices.Contains(st.Parts, p.Key) {
			telling = append(telling, y.Parts[i]...)
		}
	}
	worst, stale := -1, false
	for _, it := range telling {
		p, ok := states[it.ID][st.Stream]
		if !ok || p.Value == nil {
			continue
		}
		if now.Sub(p.TS) > st.Age() {
			stale = true
			continue
		}
		level, label := model.LevelNormal, "Normal"
		if i := slices.IndexFunc(st.Rules, func(r model.StateRule) bool { return r.Fits(p.Value) }); i >= 0 {
			level, label = st.Rules[i].Level, st.Rules[i].Label
		}
		rank := slices.Index(model.StateLevels, level)
		if old := slices.Index(model.StateLevels, it.Level); rank > old {
			it.Level, it.Label, it.stateIn = level, label, st.Stream
			if it.Kind == model.KindAsset {
				it.Status = worse(it.Status, ofLevel(level))
			}
		}
		if rank > worst {
			worst = rank
			y.Level, y.Label, y.StateAt = level, label, p.TS
		}
	}
	switch {
	case worst >= 0:
		y.Status = worse(worse(y.Status, OK), ofLevel(y.Level))
	case stale:
		y.Level, y.Label = LevelUnknown, "No recent data"
		y.Status = worse(y.Status, Attention)
	default:
		y.Level, y.Label = LevelUnknown, "No data yet"
	}
	y.lead()
}

// warningAge is after how long the level of a warning says nothing any more.
// It is written each minute.
const warningAge = 5 * time.Minute

// warned takes the state from the system's own warning.
func (y *System) warned(spec *warning.Spec, latest map[string]store.Point, now time.Time) {
	p, ok := latest[warning.StreamLevel]
	n, isNumber := p.Value.(float64)
	switch {
	case !ok || !isNumber:
		y.Level, y.Label = LevelUnknown, "No data yet"
		return
	case now.Sub(p.TS) > warningAge:
		y.Level, y.Label, y.StateAt = LevelUnknown, "No recent data", p.TS
		y.Status = worse(y.Status, Attention)
		return
	}
	missing, _ := latest[warning.StreamMissing].Value.(float64)
	y.Level, y.Label, y.StateAt = model.LevelNormal, "Normal", p.TS
	if i := int(n); i >= 1 && i <= len(spec.Levels) {
		y.Level, y.Label = spec.Levels[i-1].Severity, spec.Levels[i-1].Name
	} else if missing > 0 {
		y.Level, y.Label = model.LevelFault, "A reading is missing"
	}
	if missing > 0 {
		y.Status = worse(y.Status, Attention)
	}
	if y.Spec.WarningMode == model.WarningWatch {
		y.Label += " (only watching)"
	}
	y.Status = worse(worse(y.Status, OK), ofLevel(y.Level))
}

// lead has the assets that show the state of the system follow it.
func (y *System) lead() {
	for i, p := range y.Design.Parts {
		if !p.Follows {
			continue
		}
		for _, it := range y.Parts[i] {
			if it.Kind == model.KindAsset {
				it.follows = append(it.follows, y)
			}
		}
	}
}

// LevelUnknown is the level of a system whose devices do not tell it.
const LevelUnknown = "unknown"

func ofLevel(level string) Status {
	switch level {
	case model.LevelWarning:
		return Urgent
	case model.LevelAdvisory, model.LevelFault:
		return Attention
	}
	return OK
}

// locate puts the system where it says it is, or in the middle of its
// equipment.
func (y *System) locate() {
	for _, it := range y.all {
		if it.path != nil {
			for _, p := range it.path {
				y.box = y.box.with(p)
			}
		} else if it.at != nil {
			y.box = y.box.with(*it.at)
		}
	}
	if p := y.Spec.Position; len(p) == 2 {
		y.at = &Place{p[0], p[1]}
	} else if y.box != nil {
		y.at = &Place{(y.box.South + y.box.North) / 2, (y.box.West + y.box.East) / 2}
	}
}

// Natural compares names so that "Sign 2" comes before "Sign 10".
func Natural(a, b string) int {
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			x, y := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if c := cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y)); c != 0 {
				return c
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// Box is a part of the map. Things across the date line are not kept together.
type Box struct{ South, West, North, East float64 }

func (b *Box) with(p Place) *Box {
	if b == nil {
		return &Box{p.Lat, p.Lon, p.Lat, p.Lon}
	}
	b.South, b.North = min(b.South, p.Lat), max(b.North, p.Lat)
	b.West, b.East = min(b.West, p.Lon), max(b.East, p.Lon)
	return b
}

func (b Box) holds(p Place) bool {
	return p.Lat >= b.South && p.Lat <= b.North && p.Lon >= b.West && p.Lon <= b.East
}

// meets reports whether two boxes have something in common.
func (b Box) meets(o Box) bool {
	return b.South <= o.North && o.South <= b.North && b.West <= o.East && o.West <= b.East
}

// MarshalJSON writes [south, west, north, east].
func (b Box) MarshalJSON() ([]byte, error) {
	return json.Marshal([4]float64{b.South, b.West, b.North, b.East})
}
