package twin

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Thing is a device or asset as suggestions see it.
type Thing struct {
	ID, Name, Workspace string
	Asset               bool
	Labels              map[string]string
	Station             string // of a field, the device that measures it
	Valve, Probe        string // and those that water it and measure its soil
}

// Suggestion is a relation that labels or names hint at. A person decides.
type Suggestion struct {
	From, To, Kind, Medium, Why string
}

// places are labels that say where something is, the narrowest first.
var places = []string{"room", "zone", "floor", "building", "site", "campus", "district", "city"}

// says are labels that name the other end: feeds=ice-pad, fed-by=chiller.
var says = []struct {
	label, kind string
	back        bool // the one with the label is where it goes to
}{
	{Contains, Contains, false}, {"in", Contains, true},
	{Feeds, Feeds, false}, {"fed_by", Feeds, true},
	{Measures, Measures, false}, {"measured_by", Measures, true},
	{Controls, Controls, false}, {"controlled_by", Controls, true},
	{Serves, Serves, false}, {"served_by", Serves, true},
}

// slug makes "Brine pump 1" and brine-pump-1 the same.
func slug(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
}

// Suggest looks for relations between things of the same workspace. It leaves
// out those that skip knows, and tells no place for what has one.
func Suggest(things []Thing, placed map[string]bool, skip func(from, to, kind string) bool) []Suggestion {
	named := map[string][]*Thing{} // by workspace and slug of the name
	byID := map[string]*Thing{}
	kinds := map[string][]*Thing{} // assets that are places, by workspace and kind
	for i := range things {
		t := &things[i]
		byID[t.ID] = t
		named[t.Workspace+"/"+slug(t.Name)] = append(named[t.Workspace+"/"+slug(t.Name)], t)
		if k := t.Labels["kind"]; t.Asset && slices.Contains(places, k) {
			kinds[t.Workspace+"/"+k] = append(kinds[t.Workspace+"/"+k], t)
		}
	}
	var out []Suggestion
	seen := map[[3]string]bool{}
	medium := ""
	add := func(from, to *Thing, kind, why string) bool {
		k := [3]string{from.ID, to.ID, kind}
		if from == to || seen[k] {
			return false
		}
		seen[k] = true
		if !skip(from.ID, to.ID, kind) {
			out = append(out, Suggestion{From: from.ID, To: to.ID, Kind: kind, Medium: medium, Why: why})
		}
		return true
	}
	for i := range things {
		t := &things[i]
		hasPlace := placed[t.ID]
		for _, s := range says {
			v := t.Labels[s.label]
			if v == "" {
				v = t.Labels[strings.ReplaceAll(s.label, "_", "-")]
			}
			for _, name := range strings.Split(v, ",") {
				// Two of that name could be either.
				if to := named[t.Workspace+"/"+slug(name)]; slug(name) != "" && len(to) == 1 {
					from, to := t, to[0]
					if s.back {
						from, to = to, from
					}
					if s.kind == Contains && placed[to.ID] {
						continue
					}
					if add(from, to, s.kind, fmt.Sprintf("%s has the label %s=%s", t.Name, s.label, strings.TrimSpace(v))) && s.kind == Contains && to == t {
						hasPlace = true
					}
				}
			}
		}
		if s := byID[t.Station]; s != nil {
			add(s, t, Measures, fmt.Sprintf("it is the weather station of %s", t.Name))
		}
		if s := byID[t.Valve]; s != nil {
			medium = "water"
			add(s, t, Feeds, fmt.Sprintf("it waters %s", t.Name))
			medium = ""
		}
		if s := byID[t.Probe]; s != nil {
			add(s, t, Measures, fmt.Sprintf("it is the soil probe of %s", t.Name))
		}
		if !hasPlace {
			if p, key := place(t, kinds); p != nil {
				hasPlace = true
				add(p, t, Contains, fmt.Sprintf("%s has the label %s=%s", t.Name, key, t.Labels[key]))
			}
		}
		if t.Asset {
			continue
		}
		// "AHU 1 supply temperature" is likely about "AHU 1".
		if a := prefix(t, named); a != nil && !strings.EqualFold(a.Name, t.Name) {
			why := fmt.Sprintf("its name begins with %s", a.Name)
			if a.Asset && slices.Contains(places, a.Labels["kind"]) {
				if !hasPlace {
					add(a, t, Contains, why)
				}
			} else if a.Labels["kind"] != "event" {
				add(t, a, Measures, why)
			}
		}
	}
	return out
}

// place returns the narrowest place that the labels of a thing name.
func place(t *Thing, kinds map[string][]*Thing) (*Thing, string) {
	from := 0
	if t.Asset {
		from = slices.Index(places, t.Labels["kind"]) + 1 // a floor is in no room
	}
	for i := from; i < len(places); i++ {
		key := places[i]
		v := t.Labels[key]
		if v == "" {
			continue
		}
		var hit *Thing
		n := 0
		for _, p := range kinds[t.Workspace+"/"+key] {
			if p == t || !(slug(p.Name) == slug(v) || slug(p.Name) == slug(key+" "+v) || slug(p.Labels[key]) == slug(v)) {
				continue
			}
			// Floor 2 of another building is another floor.
			if slices.ContainsFunc(places[i+1:], func(k string) bool {
				a, b := p.Labels[k], t.Labels[k]
				return a != "" && b != "" && slug(a) != slug(b)
			}) {
				continue
			}
			hit = p
			n++
		}
		if n == 1 {
			return hit, key
		}
	}
	return nil, ""
}

// prefix returns the thing whose name the name of t begins with, the longest.
func prefix(t *Thing, named map[string][]*Thing) *Thing {
	words := strings.Split(slug(t.Name), "-")
	for n := len(words) - 1; n > 0; n-- {
		rest := strings.Join(words[n:], "")
		if strings.Trim(rest, "0123456789") == "" {
			continue // Chiller 2 is not a part of Chiller
		}
		name := strings.Join(words[:n], "-")
		if a := named[t.Workspace+"/"+name]; len(name) >= 3 && len(a) == 1 && a[0] != t {
			return a[0]
		}
	}
	return nil
}
