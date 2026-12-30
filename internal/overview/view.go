package overview

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Rights say what someone may see.
type Rights struct {
	Scope map[string]bool // workspaces that are looked at, all of which the person is in
	Full  map[string]bool // other workspaces the person is in
	// Shared has the workspaces that shared something with those in Scope or
	// with the person. Only what they own is asked about.
	Shared map[string]bool
	// See reports whether something is shared, and Read whether data of it
	// is: one stream if it is named, or else all of them, of that time.
	See  func(model.Resource) bool
	Read func(r model.Resource, stream string, at time.Time) bool
}

// At are the rights to what was at a time: what is shared from a later time on
// is left out.
func (r Rights) At(t time.Time) Rights {
	read := r.Read
	r.Read = func(res model.Resource, stream string, at time.Time) bool {
		if at.IsZero() || at.After(t) {
			at = t
		}
		return read(res, stream, at)
	}
	return r
}

// Filter narrows a view. Empty parts do not count.
type Filter struct {
	Labels     map[string]string
	DeviceType string // only devices of this type
	SystemType string // only systems of this type, and their equipment
	Statuses   []Status
	Text       string // in the name
}

func (f Filter) empty() bool {
	return len(f.Labels) == 0 && f.DeviceType == "" && f.SystemType == "" && len(f.Statuses) == 0 && f.Text == ""
}

// Shown is an item as someone sees it. What they may not know is left out.
type Shown struct {
	*Item
	Shared       bool
	Status       Status
	Seen         time.Time
	Alarms       []store.OpenAlarm
	Level, Label string
	at           *Place
	path         []Place
}

// ShownSystem is a system as someone sees it.
type ShownSystem struct {
	*System
	Shared bool
	Status Status
	Told   bool // whether its state, and where it is, may be known
}

// View is what someone sees.
type View struct {
	At      time.Time
	Items   []Shown
	Systems []ShownSystem
	shown   map[*System]bool
}

// See makes the view of someone.
func (x *Index) See(r Rights) *View {
	v := &View{At: x.At, shown: map[*System]bool{}}
	for _, it := range x.Items {
		if s, ok := it.see(r); ok {
			v.Items = append(v.Items, s)
		}
	}
	for _, y := range x.Systems {
		if s, ok := y.see(r); ok {
			v.Systems = append(v.Systems, s)
			v.shown[y] = true
		}
	}
	return v
}

// ItemFor returns an item as someone sees it, if they do.
func (it *Item) ItemFor(r Rights) (Shown, bool) {
	if r.Full[it.OwnerWorkspace] {
		return it.whole(r), true
	}
	return it.see(r)
}

// follow adds the state of the systems that it shows, as far as the person
// may know them.
func (s Shown) follow(r Rights) Shown {
	for _, y := range s.follows {
		if sy, ok := y.SystemFor(r); !ok || !sy.Told {
			continue
		}
		if slices.Index(model.StateLevels, y.Level) > slices.Index(model.StateLevels, s.Level) {
			s.Level, s.Label = y.Level, y.Label
			s.Status = worse(s.Status, ofLevel(y.Level))
		}
	}
	return s
}

func (it *Item) whole(r Rights) Shown {
	return Shown{Item: it, Status: it.Status, Seen: it.Seen, Alarms: it.Alarms, Level: it.Level, Label: it.Label, at: it.at, path: it.path}.follow(r)
}

func (it *Item) see(r Rights) (Shown, bool) {
	if r.Scope[it.OwnerWorkspace] {
		return it.whole(r), true
	}
	if !r.Shared[it.OwnerWorkspace] || !r.See(it.Resource) {
		return Shown{}, false
	}
	if r.Full[it.OwnerWorkspace] {
		s := it.whole(r)
		s.Shared = true
		return s, true
	}
	s := Shown{Item: it, Shared: true, Status: Hidden}
	if r.Read(it.Resource, "", it.Seen) {
		// The alarms of the owner are not shared with a device.
		s.Seen, s.Status = it.Seen, OK
		if it.Kind == model.KindDevice && it.Seen.IsZero() {
			s.Status = None
		} else if it.Quiet {
			s.Status = Quiet
		}
	}
	if it.stateIn != "" && r.Read(it.Resource, it.stateIn, it.Seen) {
		s.Level, s.Label = it.Level, it.Label
		if it.Kind == model.KindAsset {
			s.Status = worse(s.Status, ofLevel(it.Level))
		}
	}
	if it.at != it.sent && r.Read(it.Resource, "", time.Time{}) {
		s.at, s.path = it.at, it.path
	} else if it.sent != nil && r.Read(it.Resource, it.streams[0], it.sentAt) && r.Read(it.Resource, it.streams[1], it.sentAt) {
		s.at = it.sent
	}
	return s.follow(r), true
}

// SystemFor returns a system as someone sees it, if they do.
func (y *System) SystemFor(r Rights) (ShownSystem, bool) {
	if r.Full[y.OwnerWorkspace] {
		return ShownSystem{System: y, Status: y.Status, Told: true}, true
	}
	return y.see(r)
}

func (y *System) see(r Rights) (ShownSystem, bool) {
	if r.Scope[y.OwnerWorkspace] {
		return ShownSystem{System: y, Status: y.Status, Told: true}, true
	}
	if !r.Shared[y.OwnerWorkspace] || !r.See(y.Resource) {
		return ShownSystem{}, false
	}
	s := ShownSystem{System: y, Shared: true, Status: Hidden}
	if r.Full[y.OwnerWorkspace] || r.Read(y.Resource, "", time.Time{}) {
		s.Status, s.Told = y.Status, true
	}
	return s, true
}

// Only narrows the view.
func (v *View) Only(f Filter) *View {
	if f.empty() {
		return v
	}
	text := strings.ToLower(f.Text)
	named := func(name string) bool { return text == "" || strings.Contains(strings.ToLower(name), text) }
	fits := func(s Status) bool { return len(f.Statuses) == 0 || slices.Contains(f.Statuses, s) }
	out := &View{At: v.At, shown: map[*System]bool{}}
	ofType := map[*System]bool{}
	for _, y := range v.Systems {
		if f.DeviceType != "" || f.SystemType != "" && y.Design.Type != f.SystemType || !has(y.labels, f.Labels) {
			continue
		}
		ofType[y.System] = true
		if fits(y.Status) && named(y.Name) {
			out.Systems = append(out.Systems, y)
			out.shown[y.System] = true
		}
	}
	for _, it := range v.Items {
		if f.DeviceType != "" && it.Type != f.DeviceType || !fits(it.Status) || !named(it.Name) {
			continue
		}
		part := slices.ContainsFunc(it.Systems, func(y *System) bool { return ofType[y] })
		if f.SystemType != "" && !part || !has(it.Labels, f.Labels) && !(part && f.DeviceType == "") {
			continue
		}
		out.Items = append(out.Items, it)
	}
	return out
}

// Totals count what is in a view, by status.
type Totals struct {
	Systems  map[Status]int `json:"systems"`
	Devices  map[Status]int `json:"devices"`
	Assets   map[Status]int `json:"assets"`
	Unplaced struct {
		Systems int `json:"systems"`
		Devices int `json:"devices"`
	} `json:"unplaced"` // that nothing says where they are
	Placed int  `json:"placed"`
	Box    *Box `json:"bounds"`
}

// Totals counts.
func (v *View) Totals() Totals {
	t := Totals{Systems: map[Status]int{}, Devices: map[Status]int{}, Assets: map[Status]int{}}
	for _, y := range v.Systems {
		t.Systems[y.Status]++
		if !y.Told || y.at == nil {
			t.Unplaced.Systems++
		} else {
			t.Placed++
			t.Box = t.Box.with(*y.at)
		}
	}
	for _, it := range v.Items {
		if it.Kind == model.KindAsset {
			t.Assets[it.Status]++
		} else {
			t.Devices[it.Status]++
			if it.at == nil {
				t.Unplaced.Devices++
			}
		}
		if it.at != nil {
			t.Placed++
			t.Box = t.Box.with(*it.at)
			for _, p := range it.path {
				t.Box = t.Box.with(p)
			}
		}
	}
	return t
}

// Count is how many have a value.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// LabelValues are the values of a label.
type LabelValues struct {
	Key    string  `json:"key"`
	Values []Count `json:"values"`
}

// Facets are what a view can be narrowed by.
type Facets struct {
	Labels      []LabelValues `json:"labels"`
	DeviceTypes []Count       `json:"deviceTypes"`
	SystemTypes []Count       `json:"systemTypes"`
}

// Labels with more values than this are names or numbers, not groups.
const (
	maxValues = 200
	maxLabels = 15
)

// Facets lists them, the labels that most have first.
func (v *View) Facets() Facets {
	labels, types, systems := map[string]map[string]int{}, map[string]int{}, map[string]int{}
	count := func(of map[string]string) {
		for k, val := range of {
			if labels[k] == nil {
				labels[k] = map[string]int{}
			}
			labels[k][val]++
		}
	}
	for _, it := range v.Items {
		count(it.Labels)
		if it.Type != "" {
			types[it.Type]++
		}
	}
	for _, y := range v.Systems {
		count(y.Labels)
		systems[y.Design.Type]++
	}
	delete(systems, "")
	delete(labels, "quiet_after")
	f := Facets{Labels: []LabelValues{}, DeviceTypes: counts(types), SystemTypes: counts(systems)}
	total := map[string]int{}
	for k, values := range labels {
		if len(values) < 2 || len(values) > maxValues {
			continue
		}
		for _, n := range values {
			total[k] += n
		}
		if total[k] < 2*len(values) && len(values) > 20 {
			continue // nearly each its own
		}
		f.Labels = append(f.Labels, LabelValues{k, counts(values)})
	}
	slices.SortFunc(f.Labels, func(a, b LabelValues) int {
		return cmp.Or(cmp.Compare(total[b.Key], total[a.Key]), cmp.Compare(a.Key, b.Key))
	})
	if len(f.Labels) > maxLabels {
		f.Labels = f.Labels[:maxLabels]
	}
	return f
}

func counts(m map[string]int) []Count {
	out := []Count{}
	for _, k := range slices.SortedFunc(maps.Keys(m), Natural) {
		out = append(out, Count{k, m[k]})
	}
	return out
}

// Need is something that needs someone.
type Need struct {
	Kind        string     `json:"kind"` // system, device, asset, quiet or calibration (a number of them), approval or incident
	ID          string     `json:"id,omitempty"`
	Name        string     `json:"name"`
	WorkspaceID string     `json:"workspaceId"`
	Status      Status     `json:"status"`
	Type        string     `json:"type,omitempty"`
	Level       string     `json:"level,omitempty"`
	Label       string     `json:"label,omitempty"` // the state of a system
	Alarm       string     `json:"alarm,omitempty"` // the worst
	Alarms      int        `json:"alarms,omitempty"`
	Acked       bool       `json:"acked,omitempty"` // someone knows of all its alarms
	Silent      int        `json:"silent,omitempty"`
	Count       int        `json:"count,omitempty"`
	Since       *time.Time `json:"since,omitempty"`
	Lat         *float64   `json:"lat,omitempty"`
	Lon         *float64   `json:"lon,omitempty"`
}

func (n *Need) put(at *Place, since time.Time) {
	if at != nil {
		n.Lat, n.Lon = &at.Lat, &at.Lon
	}
	if !since.IsZero() {
		n.Since = &since
	}
}

// A workspace with more quiet devices than this has one line for them all.
const maxQuiet = 10

// Needs lists what needs someone, the most urgent first. A system stands for
// its equipment.
func (v *View) Needs() []Need {
	out := []Need{}
	for _, y := range v.Systems {
		if y.Status.rank() < Attention.rank() {
			continue
		}
		n := Need{Kind: "system", ID: y.ID, Name: y.Name, WorkspaceID: y.OwnerWorkspace, Status: y.Status, Type: y.Design.Type,
			Level: y.Level, Label: y.Label, Alarms: y.System.Alarms, Silent: y.Silent, Acked: y.System.Alarms > 0 && y.Unacked == 0 && y.Silent == 0}
		var alarms []store.OpenAlarm
		for _, it := range y.all {
			alarms = append(alarms, it.Alarms...)
		}
		if !y.Shared { // what rules watch for is the owner's business
			n.Alarm = worstAlarm(alarms)
		}
		n.put(y.at, y.Since)
		out = append(out, n)
	}
	quiet := map[string][]Need{}
	for _, it := range v.Items {
		if it.Status.rank() < Quiet.rank() || slices.ContainsFunc(it.Systems, func(y *System) bool { return v.shown[y] }) {
			continue
		}
		n := Need{Kind: string(it.Kind), ID: it.ID, Name: it.Name, WorkspaceID: it.OwnerWorkspace, Status: it.Status, Type: it.Type, Level: it.Level, Label: it.Label,
			Alarms: len(it.Alarms), Alarm: worstAlarm(it.Alarms), Acked: len(it.Alarms) > 0}
		since := it.Seen
		for i, a := range it.Alarms {
			n.Acked = n.Acked && a.Acked
			if i == 0 || a.RaisedAt.Before(since) {
				since = a.RaisedAt
			}
		}
		if it.Status == Quiet {
			n.Silent = 1
			n.put(it.at, it.Seen)
			quiet[it.OwnerWorkspace] = append(quiet[it.OwnerWorkspace], n)
			continue
		}
		n.put(it.at, since)
		out = append(out, n)
	}
	for ws, list := range quiet {
		if len(list) > maxQuiet {
			out = append(out, Need{Kind: "quiet", WorkspaceID: ws, Status: Quiet, Count: len(list)})
		} else {
			out = append(out, list...)
		}
	}
	SortNeeds(out)
	return out
}

// SortNeeds puts the most urgent first, and what nobody took up yet before
// the rest.
func SortNeeds(list []Need) {
	slices.SortStableFunc(list, func(a, b Need) int {
		later := func(n Need) int { return b2i(n.Acked) }
		at := func(n Need) int64 {
			if n.Since == nil {
				return math.MinInt64
			}
			return n.Since.UnixNano()
		}
		return cmp.Or(cmp.Compare(b.Status.rank(), a.Status.rank()), cmp.Compare(later(a), later(b)), cmp.Compare(at(b), at(a)), Natural(a.Name, b.Name))
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func worstAlarm(list []store.OpenAlarm) string {
	best, name := -1, ""
	for _, a := range list {
		if n := slices.Index(severities, a.Severity); n > best {
			best, name = n, a.Rule
		}
	}
	return name
}

var severities = []string{"info", "warning", "minor", "major", "critical"}
