package overview

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/warning"
)

var now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type world struct{ *store.Glance }

func newWorld() world {
	return world{&store.Glance{Seen: map[string]time.Time{}, Positions: map[string]map[string]store.Point{}, Notes: map[string]map[string]store.Attribute{},
		Templates: map[string]model.SystemDesign{}, Types: map[string]string{}, States: map[string]map[string]store.Point{}, Parents: map[string]string{"site": "top"}}}
}

// add makes a device or asset; ago is when it last sent, negative for never.
func (w world) add(kind model.Kind, id, ws string, labels map[string]string, ago time.Duration, lat, lon float64) {
	w.Resources = append(w.Resources, model.Resource{ID: id, Kind: kind, OwnerWorkspace: ws, Name: id, Labels: labels})
	if ago >= 0 {
		w.Seen[id] = now.Add(-ago)
	}
	if lat != 0 {
		w.Positions[id] = map[string]store.Point{"lat": {TS: now, Value: lat}, "lng": {TS: now, Value: lon}}
	}
}

var wind = model.SystemDesign{Type: "Wind", Parts: []model.SystemPart{
	{Key: "rule", Name: "Rule", Labels: map[string]string{"kind": "rule"}}, {Key: "signs", Name: "Signs", Labels: map[string]string{"kind": "sign"}}, {Key: "rest", Name: "Rest"}},
	State: &model.SystemState{Parts: []string{"rule"}, Stream: "state", Rules: []model.StateRule{
		{Op: "eq", Value: "high", Level: "warning", Label: "High wind"}, {Op: "eq", Value: "none", Level: "fault", Label: "No data"}}}}

func (w world) system(id, ws, site string) {
	d := wind
	w.Systems = append(w.Systems, model.System{Resource: model.Resource{ID: id, OwnerWorkspace: ws, Name: id, Labels: map[string]string{}}, Spec: model.SystemSpec{Design: &d, Site: map[string]string{"site": site}}})
}

func everything(ws ...string) Rights {
	r := Rights{Scope: map[string]bool{}, Full: map[string]bool{}}
	for _, w := range ws {
		r.Scope[w], r.Full[w] = true, true
	}
	return r
}

func TestSystemState(t *testing.T) {
	w := newWorld()
	w.add("device", "r1", "top", map[string]string{"site": "a", "kind": "rule"}, 0, 45, -63)
	w.add("device", "s10", "site", map[string]string{"site": "a", "kind": "sign"}, 0, 45.1, -63.1)
	w.add("device", "s2", "top", map[string]string{"site": "a", "kind": "sign", "quiet_after": "10m"}, 20*time.Minute, 0, 0)
	w.add("device", "cam", "top", map[string]string{"site": "a"}, -1, 0, 0)
	w.add("device", "foreign", "other", map[string]string{"site": "a", "kind": "sign"}, 0, 0, 0)
	w.system("A", "top", "a")
	at := func(v any, ago time.Duration) *System {
		w.States["r1"] = map[string]store.Point{"state": {TS: now.Add(-ago), Value: v}}
		return Build(w.Glance, now).System("A")
	}
	y := at("clear", 0)
	parts := ""
	for _, p := range y.Parts {
		for _, it := range p {
			parts += it.ID + " "
		}
		parts += "/ "
	}
	if parts != "r1 / s2 s10 / cam / " {
		t.Error("parts:", parts)
	}
	if y.Label != "Normal" || y.Status != Attention || y.Silent != 1 {
		t.Errorf("a silent sign: %v %v %v", y.Label, y.Status, y.Silent)
	}
	if y.at == nil || y.at.Lat != 45.05 {
		t.Errorf("place: %v", y.at)
	}
	if y = at("high", time.Minute); y.Status != Urgent || y.Label != "High wind" {
		t.Errorf("warning: %v %v", y.Status, y.Label)
	}
	if y = at("none", 0); y.Status != Attention || y.Level != "fault" {
		t.Errorf("fault: %v %v", y.Status, y.Level)
	}
	if y = at("high", time.Hour); y.Level != LevelUnknown || y.Status != Attention {
		t.Errorf("an old state says nothing: %v %v", y.Level, y.Status)
	}
	w.Alarms = []store.OpenAlarm{{ResourceID: "s10", Severity: "major", Rule: "Broken", RaisedAt: now.Add(-time.Hour)}, {ResourceID: "foreign", Severity: "critical", RaisedAt: now}}
	at("clear", 0)
	needs := Build(w.Glance, now).See(everything("top", "site")).Needs()
	if len(needs) != 1 || needs[0].Status != Urgent || needs[0].Alarms != 1 || needs[0].Silent != 1 || needs[0].Alarm != "Broken" {
		t.Errorf("one line for the system: %+v", needs)
	}
	w.Systems[0].Spec.Site, w.Systems[0].Spec.Whole = nil, true
	if n := len(Build(w.Glance, now).System("A").Members()); n != 4 {
		t.Errorf("everything in the workspace: %d", n)
	}
	// Without the systems, the devices speak for themselves.
	needs = Build(w.Glance, now).See(everything("site")).Needs()
	if len(needs) != 1 || needs[0].ID != "s10" {
		t.Errorf("a workspace inside: %+v", needs)
	}
}

func TestStateRules(t *testing.T) {
	for _, c := range []struct {
		op    string
		value any
		got   any
		want  bool
	}{{"eq", 2.0, 2.0, true}, {"gte", 1.0, 2.0, true}, {"lt", 1.0, 2.0, false}, {"eq", true, 1.0, true}, {"eq", "a", "a", true}, {"ne", "a", "b", true}, {"ne", 1.0, "b", true}, {"gt", 1.0, "b", false}, {"lte", 1.0, "b", false}} {
		if got := (model.StateRule{Op: c.op, Value: c.value}).Fits(c.got); got != c.want {
			t.Errorf("%v %s %v: %v", c.got, c.op, c.value, got)
		}
	}
}

func TestQuietAfter(t *testing.T) {
	for v, want := range map[string]time.Duration{"": time.Hour, "10m": 10 * time.Minute, "1.5 h": 90 * time.Minute, "2d": 48 * time.Hour, "0m": time.Hour, "soon": time.Hour} {
		if got := QuietAfter(map[string]string{"quiet_after": v}); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

func TestPlaces(t *testing.T) {
	w := newWorld()
	w.add("device", "a", "top", nil, 0, 0, 0)
	w.add("asset", "road", "top", nil, -1, 0, 0)
	w.add("device", "bad", "top", nil, 0, 95, 0.1)
	note := func(id, scope, key, v string) {
		if w.Notes[id] == nil {
			w.Notes[id] = map[string]store.Attribute{}
		}
		w.Notes[id][scope+"/"+key] = store.Attribute{Value: json.RawMessage(v)}
	}
	note("a", "server", "latitude", "1")
	note("a", "client", "latitude", "2")
	note("a", "server", "longitude", "3")
	note("road", "server", "path", "[[1,2],[3,4],[5,6]]")
	x := Build(w.Glance, now)
	if p := x.Item("a").at; p == nil || *p != (Place{1, 3}) {
		t.Errorf("attributes: %v", p)
	}
	if r := x.Item("road"); len(r.path) != 3 || *r.at != (Place{3, 4}) {
		t.Errorf("path: %v %v", r.path, r.at)
	}
	if x.Item("bad").at != nil {
		t.Error("nothing is at 95 degrees north")
	}
	totals := x.See(everything("top")).Totals()
	if totals.Placed != 2 || totals.Unplaced.Devices != 1 || *totals.Box != (Box{1, 2, 5, 6}) {
		t.Errorf("%+v", totals)
	}
}

// What is shared shows no more than the share allows.
func TestSharedView(t *testing.T) {
	w := newWorld()
	w.add("device", "d", "theirs", map[string]string{"site": "a", "kind": "sign"}, 2*time.Hour, 45, -63)
	w.add("device", "secret", "theirs", map[string]string{"site": "a", "kind": "sign"}, 0, 46, -63)
	w.Alarms = []store.OpenAlarm{{ResourceID: "d", Severity: "critical", RaisedAt: now, Rule: "Theirs"}}
	w.system("A", "theirs", "a")
	x := Build(w.Glance, now)
	r := everything("top")
	r.Shared = map[string]bool{"theirs": true}
	may := map[string]bool{}
	r.See = func(r model.Resource) bool { return may["see "+r.ID] }
	r.Read = func(r model.Resource, stream string, _ time.Time) bool { return may["read "+r.ID+" "+stream] }
	if v := x.See(r); len(v.Items)+len(v.Systems) != 0 {
		t.Fatal("nothing was shared")
	}
	may["see d"], may["see A"] = true, true
	v := x.See(r)
	if len(v.Items) != 1 || v.Items[0].Status != Hidden || v.Items[0].at != nil || !v.Items[0].Seen.IsZero() || len(v.Items[0].Alarms) != 0 {
		t.Errorf("view only: %+v", v.Items)
	}
	if len(v.Systems) != 1 || v.Systems[0].Told || v.Systems[0].Status != Hidden || len(v.Map(Box{-90, -180, 90, 180}, 3).Markers) != 0 {
		t.Errorf("view only: %+v", v.Systems)
	}
	may["read d "], may["read d lat"], may["read A "] = true, true, true
	v = x.See(r)
	if v.Items[0].Status != Quiet || v.Items[0].at != nil {
		t.Errorf("no longitude, no place: %+v", v.Items[0])
	}
	may["read d lng"] = true
	v = x.See(r)
	if v.Items[0].at == nil || v.Systems[0].Status != Urgent {
		t.Errorf("shared data: %+v", v)
	}
	b, _ := json.Marshal(v.Needs())
	if strings.Contains(string(b), "Theirs") || strings.Contains(string(b), "secret") {
		t.Errorf("tells too much: %s", b)
	}
}

func TestFilter(t *testing.T) {
	w := newWorld()
	w.Types["t1"] = "Sign"
	w.add("device", "s1", "top", map[string]string{"site": "a", "kind": "sign"}, 0, 45, -63)
	w.add("device", "c1", "top", map[string]string{"site": "a", "region": "west"}, -1, 45, -63)
	w.add("device", "s2", "top", map[string]string{"site": "b", "kind": "sign"}, 0, 46, -64)
	id := "t1"
	w.Resources[0].DeviceTypeID, w.Resources[2].DeviceTypeID = &id, &id
	w.system("A", "top", "a")
	w.system("B", "top", "b")
	v := Build(w.Glance, now).See(everything("top"))
	got := func(f Filter) string {
		var out []string
		o := v.Only(f)
		for _, y := range o.Systems {
			out = append(out, y.ID)
		}
		for _, it := range o.Items {
			out = append(out, it.ID)
		}
		return strings.Join(out, " ")
	}
	for want, f := range map[string]Filter{
		"A B s1 c1 s2": {},
		"A s1 c1":      {Labels: map[string]string{"site": "a"}},
		"s1 s2":        {DeviceType: "Sign"},
		"c1":           {Statuses: []Status{None}},
		"B s2":         {SystemType: "Wind", Labels: map[string]string{"site": "b"}},
		"s2":           {Text: "S2"},
	} {
		if g := got(f); g != want {
			t.Errorf("%+v: %q, want %q", f, g, want)
		}
	}
	f := v.Facets()
	if len(f.Labels) != 1 || f.Labels[0].Key != "site" || !reflect.DeepEqual(f.DeviceTypes, []Count{{"Sign", 2}}) || !reflect.DeepEqual(f.SystemTypes, []Count{{"Wind", 2}}) {
		t.Errorf("%+v", f)
	}
}

func TestMap(t *testing.T) {
	w := newWorld()
	for i := range 400 {
		w.add("device", fmt.Sprintf("d%03d", i), "top", nil, 0, 44+float64(i%20)*0.05, -64+float64(i/20)*0.05)
	}
	w.add("device", "x", "top", nil, 2*time.Hour, 60, 10)
	w.add("device", "same1", "top", nil, 0, 61, 11)
	w.add("device", "same2", "top", nil, 0, 61, 11)
	w.add("device", "s1", "top", map[string]string{"site": "a", "kind": "sign"}, 0, -30, 30)
	w.add("device", "s2", "top", map[string]string{"site": "a", "kind": "sign"}, 0, -30.01, 30.01)
	w.system("A", "top", "a")
	v := Build(w.Glance, now).See(everything("top"))
	world := Box{-90, -180, 90, 180}
	count := func(m Map) (n int) {
		for _, k := range m.Markers {
			n += max(1, k.Count)
			sum := 0
			for _, c := range k.Statuses {
				sum += c
			}
			if sum != k.Count {
				t.Errorf("group of %d has %d statuses", k.Count, sum)
			}
		}
		return n
	}
	far := v.Map(world, 2)
	if len(far.Markers) > 8 || count(far) != 404 { // all but the two signs, and the system
		t.Errorf("far: %d markers for %d", len(far.Markers), count(far))
	}
	near := v.Map(world, 16)
	if count(near) != 406 {
		t.Errorf("near: %d", count(near))
	}
	for _, m := range near.Markers {
		if m.Count == 2 && (len(m.Items) != 2 || m.Items[0].ID != "same1") {
			t.Errorf("getting closer does not part them, so they are listed: %+v", m)
		}
	}
	// Groups stay as they are when the map moves.
	groups := map[string]bool{}
	for _, m := range v.Map(world, 7).Markers {
		groups[fmt.Sprint(m.Lat, m.Lon, m.Count)] = true
	}
	for _, m := range v.Map(Box{44.2, -63.9, 44.9, -63.1}, 7).Markers {
		if !groups[fmt.Sprint(m.Lat, m.Lon, m.Count)] {
			t.Errorf("another group: %+v", m)
		}
	}
	if m := v.Only(Filter{Statuses: []Status{OK}}).Map(Box{-31, 29, -29, 31}, 8); len(m.Markers) != 1 || m.Markers[0].Kind != "system" {
		t.Errorf("the system stands for its signs: %+v", m)
	}
}

func TestNatural(t *testing.T) {
	if Natural("Sign 2", "Sign 10") >= 0 || Natural("a", "B") >= 0 || Natural("x", "x") != 0 || Natural("km 007", "km 8") >= 0 {
		t.Error("wrong order")
	}
}

func BenchmarkMap(b *testing.B) {
	w := newWorld()
	for i := range 12000 {
		w.add("device", fmt.Sprint("d", i), "top", map[string]string{"site": fmt.Sprint(i / 24)}, 0, 40+float64(i%200)*0.05, -100+float64(i/200)*0.1)
	}
	for i := range 500 {
		w.system(fmt.Sprint("y", i), "top", fmt.Sprint(i))
	}
	x := Build(w.Glance, now)
	r := everything("top")
	b.Run("build", func(b *testing.B) {
		for b.Loop() {
			Build(w.Glance, now)
		}
	})
	b.Run("map", func(b *testing.B) {
		for b.Loop() {
			x.See(r).Map(Box{-90, -180, 90, 180}, 6)
		}
	})
	b.Run("needs", func(b *testing.B) {
		for b.Loop() {
			v := x.See(r)
			v.Totals()
			v.Facets()
			v.Needs()
		}
	})
}

// A position that someone set counts before the one a device reports.
func TestPlace(t *testing.T) {
	point := func(lat, lon float64) map[string]store.Point {
		return map[string]store.Point{"latitude": {TS: now, Value: lat}, "longitude": {TS: now, Value: lon}}
	}
	note := func(scope string, lat, lon any) map[string]store.Attribute {
		a, _ := json.Marshal(lat)
		o, _ := json.Marshal(lon)
		return map[string]store.Attribute{scope + "/latitude": {Value: a}, scope + "/longitude": {Value: o}}
	}
	for name, c := range map[string]struct {
		streams map[string]store.Point
		notes   map[string]store.Attribute
		want    *Place
	}{
		"reported":              {point(45, -75), nil, &Place{45, -75}},
		"set":                   {point(45, -75), note("server", 44, -63), &Place{44, -63}},
		"sent to the device":    {point(45, -75), note("shared", 44, -63), &Place{44, -63}},
		"said by the device":    {point(45, -75), note("client", 44, -63), &Place{45, -75}},
		"only said":             {nil, note("client", 44, -63), &Place{44, -63}},
		"set to nonsense":       {point(45, -75), note("server", 244, "x"), &Place{45, -75}},
		"half set":              {point(45, -75), note("server", 44, nil), &Place{45, -75}},
		"nothing":               {nil, nil, nil},
		"reported in one value": {map[string]store.Point{"latitude": {Value: 45.0}}, nil, nil},
	} {
		if got := PlaceOf(c.streams, c.notes); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// A share of only the position streams shows where the device says it is, not
// what the owner noted.
func TestPlaceShared(t *testing.T) {
	w := newWorld()
	w.add("device", "d", "other", nil, 0, 45, -75)
	w.Notes["d"] = map[string]store.Attribute{"server/lat": {Value: json.RawMessage("44")}, "server/lng": {Value: json.RawMessage("-63")}}
	r := everything("top")
	r.Shared = map[string]bool{"other": true}
	r.See = func(model.Resource) bool { return true }
	r.Read = func(_ model.Resource, stream string, _ time.Time) bool { return stream == "lat" || stream == "lng" }
	x := Build(w.Glance, now)
	if got := x.See(r).Items[0].at; got == nil || *got != (Place{45, -75}) {
		t.Error("shared streams:", got)
	}
	if got := x.See(everything("other")).Items[0].at; got == nil || *got != (Place{44, -63}) {
		t.Error("owner:", got)
	}
}

// The road that a warning is for shows its state, to those who may know it.
func TestFollows(t *testing.T) {
	w := newWorld()
	w.add("device", "r1", "top", map[string]string{"site": "a", "kind": "rule"}, 0, 45, -63)
	w.add("asset", "road", "site", map[string]string{"site": "a", "kind": "road"}, -1, 0, 0)
	w.add("asset", "hut", "top", map[string]string{"site": "a", "kind": "hut"}, -1, 0, 0)
	w.system("A", "top", "a")
	d := *w.Systems[0].Spec.Design
	d.Parts = append([]model.SystemPart{{Key: "road", Name: "Road", Labels: map[string]string{"kind": "road"}, Follows: true}}, d.Parts...)
	w.Systems[0].Spec.Design = &d
	road := func(value string, r Rights) (Status, string) {
		w.States["r1"] = map[string]store.Point{"state": {TS: now, Value: value}}
		x := Build(w.Glance, now)
		if s, _ := x.Item("hut").ItemFor(everything("top")); s.Status != OK {
			t.Error("the hut follows too:", s.Status)
		}
		s, ok := x.Item("road").ItemFor(r)
		if !ok {
			t.Fatal("the road is hidden")
		}
		return s.Status, s.Label
	}
	if s, l := road("high", everything("top", "site")); s != Urgent || l != "High wind" {
		t.Error("high wind:", s, l)
	}
	if s, l := road("clear", everything("top", "site")); s != OK || l != "Normal" {
		t.Error("calm:", s, l)
	}
	if s, l := road("high", everything("site")); s != OK || l != "" {
		t.Error("someone who may not see the system:", s, l)
	}
}

func TestWarningTellsState(t *testing.T) {
	w := newWorld()
	w.add("device", "r1", "top", map[string]string{"site": "a", "kind": "rule"}, 0, 45, -63)
	w.add("asset", "road", "top", map[string]string{"site": "a", "kind": "road"}, -1, 0, 0)
	d := wind
	d.State, d.Parts = nil, append([]model.SystemPart{{Key: "road", Name: "Road", Labels: map[string]string{"kind": "road"}, Follows: true}}, wind.Parts...)
	d.Warning = &warning.Spec{Levels: []warning.Level{{Name: "Icy", Severity: warning.Advisory}, {Name: "Closed", Severity: warning.Warning}}}
	w.system("A", "top", "a")
	w.Systems[0].Spec.Design = &d
	at := func(level, missing float64, ago time.Duration) *System {
		p := now.Add(-ago)
		w.States["A"] = map[string]store.Point{warning.StreamLevel: {TS: p, Value: level}, warning.StreamMissing: {TS: p, Value: missing}}
		return Build(w.Glance, now).System("A")
	}
	if y := at(2, 0, 0); y.Level != "" || y.Status != OK {
		t.Errorf("switched off: %v %v", y.Level, y.Status)
	}
	w.Systems[0].Spec.WarningMode = model.WarningOn
	for _, c := range []struct {
		level, missing float64
		ago            time.Duration
		want, label    string
		status         Status
	}{{0, 0, 0, "normal", "Normal", OK}, {1, 0, 0, "advisory", "Icy", Attention}, {2, 1, 0, "warning", "Closed", Urgent},
		{0, 1, 0, "fault", "A reading is missing", Attention}, {2, 0, time.Hour, LevelUnknown, "No recent data", Attention}} {
		y := at(c.level, c.missing, c.ago)
		if y.Level != c.want || y.Label != c.label || y.Status != c.status || len(y.Parts[0][0].follows) != 1 {
			t.Errorf("%+v: %v %v %v", c, y.Level, y.Label, y.Status)
		}
	}
}
