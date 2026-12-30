package twin

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// all is a source with all its relations at hand.
type all []Edge

func (a all) EdgesOf(_ context.Context, ids []string, _ time.Time) ([]Edge, error) {
	return slices.DeleteFunc(slices.Clone(a), func(e Edge) bool { return !slices.Contains(ids, e.From) && !slices.Contains(ids, e.To) }), nil
}

// rel reads "switch feeds:power pump; ...".
func rel(s string) (out all) {
	for i, line := range strings.Split(s, ";") {
		f := strings.Fields(line)
		kind, medium, _ := strings.Cut(f[1], ":")
		out = append(out, Edge{ID: fmt.Sprint(i), From: f[0], To: f[2], Kind: kind, Medium: medium})
	}
	return out
}

const arena = `building contains pad; switch feeds:power chiller; switch feeds:power pump; switch feeds:power air;
	chiller feeds:cooling pump; pump feeds:cooling pad; pad serves skating; air feeds:air rooms; sensor measures pad; thermostat controls chiller`

func hits(t *testing.T, edges all, id string, reading bool) string {
	t.Helper()
	g, err := Load(t.Context(), edges, []string{id}, time.Time{}, Down)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range g.Affects(id, reading) {
		s := h.ID
		if h.Partly {
			s += "?"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestAffects(t *testing.T) {
	for _, c := range []struct {
		edges, id string
		reading   bool
		want      string
	}{
		{arena, "pump", false, "pad skating"},
		{arena, "switch", false, "chiller pump air pad rooms skating"},
		{arena, "thermostat", false, "chiller pump pad skating"},
		{arena, "sensor", false, ""},
		{arena, "sensor", true, "pad skating"},
		{arena, "building", false, ""},
		{arena, "skating", true, ""},
		// A second pump still cools the pad; a feed of something else does not.
		{"p1 feeds:cooling pad; p2 feeds:cooling pad; pad serves skating", "p1", false, "pad? skating?"},
		{"p1 feeds:cooling pad; p2 feeds:power pad; pad serves skating", "p1", false, "pad skating"},
		{"p1 feeds pad; p2 feeds pad", "p1", false, "pad"},
		// Both pumps hang on one switchboard.
		{"s feeds:power p1; s feeds:power p2; p1 feeds:cooling pad; p2 feeds:cooling pad", "s", false, "p1 p2 pad"},
		// Loops end.
		{"a feeds:water b; b feeds:water c; c feeds:water a", "a", false, "b c"},
		{"a feeds:water b; b feeds:water a", "b", true, "a"},
	} {
		if got := hits(t, rel(c.edges), c.id, c.reading); got != c.want {
			t.Errorf("%s: got %q, want %q", c.id, got, c.want)
		}
	}
}

func TestLoadIsCut(t *testing.T) {
	var edges []Edge
	for i := range MaxNodes + 10 {
		edges = append(edges, Edge{ID: fmt.Sprint(i), From: "a", To: fmt.Sprint("b", i), Kind: Feeds})
	}
	g, err := Load(t.Context(), all(edges), []string{"a"}, time.Time{}, Down)
	if err != nil || !g.Cut || len(g.Nodes) != MaxNodes {
		t.Fatal(err, g.Cut, len(g.Nodes))
	}
}

func TestCauses(t *testing.T) {
	at := func(id string, minute, rank int) Alarm {
		on, _, _ := strings.Cut(id, "/")
		return Alarm{ID: id, On: on, Raised: time.Unix(0, 0).Add(time.Duration(minute) * time.Minute), Rank: rank, Silent: strings.HasSuffix(id, "/silent")}
	}
	for name, c := range map[string]struct {
		edges  string
		alarms []Alarm
		want   string
	}{
		"the pump explains the warm ice": {arena, []Alarm{at("pump", 0, 4), at("sensor", 20, 3)}, "sensor<pump"},
		"the furthest up explains all":   {arena, []Alarm{at("switch", 0, 4), at("pump", 1, 4), at("sensor", 20, 3), at("air", 1, 3)}, "air<switch pump<switch sensor<switch"},
		"a silent sensor is its own":     {arena, []Alarm{at("pump", 0, 4), at("sensor/silent", 20, 3)}, ""},
		"a sensor can point down":        {arena, []Alarm{at("sensor", 0, 3), at("skating", 5, 2)}, "skating<sensor"},
		"what came long after does not":  {arena, []Alarm{at("sensor", 0, 3), at("pump", 16, 4)}, ""},
		"a little after does":            {arena, []Alarm{at("sensor", 0, 3), at("pump", 14, 4)}, "sensor<pump"},
		"information explains nothing":   {arena, []Alarm{at("pump", 0, 0), at("sensor", 5, 3)}, ""},
		"the worse one is likelier":      {arena, []Alarm{at("pump/a", 0, 1), at("pump/b", 1, 4), at("sensor", 5, 3)}, "sensor<pump/b"},
		"the building is not a cause":    {arena, []Alarm{at("building", 0, 4), at("sensor", 5, 3)}, ""},
		"two about one thing":            {arena + "; other measures pad", []Alarm{at("other", 0, 3), at("sensor", 5, 3)}, ""},
		"the first of a loop":            {"a feeds b; b feeds c; c feeds a", []Alarm{at("b", 0, 3), at("a", 1, 3), at("c", 2, 3)}, "a<b c<b"},
		"step by step in time":           {"a feeds b; b feeds c", []Alarm{at("c", 0, 3), at("b", 10, 3), at("a", 20, 3)}, "b<a c<a"},
	} {
		edges := rel(c.edges)
		var on []string
		for _, a := range c.alarms {
			on = append(on, a.On)
		}
		g, err := Load(t.Context(), edges, on, time.Time{}, Up)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for of, by := range g.Causes(c.alarms) {
			got = append(got, of+"<"+by)
		}
		slices.Sort(got)
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: got %q, want %q", name, s, c.want)
		}
	}
}

func TestSuggest(t *testing.T) {
	a := func(id, name string, labels ...string) Thing { return thing(id, name, true, labels) }
	d := func(id, name string, labels ...string) Thing { return thing(id, name, false, labels) }
	things := []Thing{
		a("town", "Town hall", "kind=building"),
		a("north", "North", "kind=building"),
		a("t2", "Floor 2", "kind=floor", "building=town-hall"),
		a("n2", "Floor two", "kind=floor", "floor=2", "building=north"),
		a("room", "Council room", "kind=room", "floor=2", "building=town-hall"),
		d("ahu", "AHU 1", "floor=2", "building=north"),
		d("ahu2", "AHU 1 2"),
		d("temp", "AHU-1 supply temperature"),
		d("pump", "Pump", "feeds=council room"),
		d("co2", "CO2", "room=council-room", "floor=2", "building=town hall"),
		d("door", "Town hall door"),
		d("lost", "Meter", "room=attic"),
		{ID: "field", Name: "Field", Asset: true, Station: "temp", Valve: "pump", Probe: "co2"},
		{ID: "else", Name: "AHU 1 fan", Workspace: "other"},
	}
	list := func(placed map[string]bool, skip func(from, to, kind string) bool) string {
		var got []string
		for _, s := range Suggest(things, placed, skip) {
			if s.Why == "" {
				t.Error("no reason for", s)
			}
			got = append(got, s.From+" "+s.Kind+" "+s.To)
		}
		slices.Sort(got)
		return strings.Join(got, "; ")
	}
	none := func(string, string, string) bool { return false }
	if got, want := list(nil, none), "co2 measures field; n2 contains ahu; north contains n2; pump feeds field; pump feeds room; room contains co2; t2 contains room; temp measures ahu; temp measures field; town contains door; town contains t2"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got, want := list(map[string]bool{"ahu": true, "co2": true, "door": true, "n2": true, "t2": true}, func(_, to, kind string) bool { return to == "room" || to == "field" || kind == Measures }), ""; got != want {
		t.Errorf("got %s", got)
	}
}

func thing(id, name string, asset bool, labels []string) Thing {
	t := Thing{ID: id, Name: name, Asset: asset, Labels: map[string]string{}}
	for _, l := range labels {
		k, v, _ := strings.Cut(l, "=")
		t.Labels[k] = v
	}
	return t
}
