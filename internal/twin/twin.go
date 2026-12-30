// Package twin knows how devices and assets hang together, and works out from
// it what trouble with one of them affects and which alarm explains others.
package twin

import (
	"context"
	"slices"
	"time"
)

// Kinds of relation. Trouble goes the way of the arrow along feeds, controls
// and serves.
const (
	Contains = "contains" // a building its floors, a room its devices
	Feeds    = "feeds"    // a pump an ice pad, a switchboard a pump
	Measures = "measures" // a sensor a room
	Controls = "controls" // a controller a valve
	Serves   = "serves"   // an ice pad tonight's public skating
)

// Kinds lists them in the order that people see.
var Kinds = []string{Contains, Feeds, Measures, Controls, Serves}

// Media is what can flow along feeds.
var Media = []string{"power", "water", "air", "cooling", "heat", "gas", "fuel", "data"}

// Edge is a relation from one device or asset to another.
type Edge struct {
	ID, From, To, Kind, Medium string
}

func (e Edge) carries() bool { return e.Kind == Feeds || e.Kind == Controls || e.Kind == Serves }

// Graph is the part of the relations that a question is about.
type Graph struct {
	out, in map[string][]Edge
	seen    map[string]bool // edges that are in it
	Nodes   []string        // that were looked at, the nearest first
	Cut     bool            // there is more, which was left out
}

// NewGraph makes a graph of edges.
func NewGraph(edges ...Edge) *Graph {
	g := &Graph{out: map[string][]Edge{}, in: map[string][]Edge{}, seen: map[string]bool{}}
	g.add(edges)
	return g
}

func (g *Graph) add(edges []Edge) {
	for _, e := range edges {
		if g.seen[e.ID] {
			continue
		}
		g.seen[e.ID] = true
		g.out[e.From] = append(g.out[e.From], e)
		g.in[e.To] = append(g.in[e.To], e)
	}
}

// Any reports whether there is a relation at all.
func (g *Graph) Any() bool { return len(g.seen) > 0 }

// Source gives the relations that hold at a time and touch any of some things.
type Source interface {
	EdgesOf(ctx context.Context, ids []string, at time.Time) ([]Edge, error)
}

// Way is where to look from a thing.
type Way int

// Ways to look.
const (
	Down Way = iota // what trouble with it reaches
	Up              // where trouble with it can come from, and the sensors there
)

// MaxNodes is how many things one question may reach.
const MaxNodes = 5000

// Load reads what can be reached from some things. Each is looked at once, so
// loops do no harm.
func Load(ctx context.Context, src Source, start []string, at time.Time, way Way) (*Graph, error) {
	g := NewGraph()
	known := map[string]bool{}
	var next []string
	reach := func(id string) {
		if known[id] {
			return
		}
		if len(g.Nodes) >= MaxNodes {
			g.Cut = true
			return
		}
		known[id] = true
		g.Nodes = append(g.Nodes, id)
		next = append(next, id)
	}
	first := map[string]bool{}
	for _, id := range start {
		first[id] = true
		reach(id)
	}
	for len(next) > 0 {
		now := next
		next = nil
		edges, err := src.EdgesOf(ctx, now, at)
		if err != nil {
			return nil, err
		}
		g.add(edges)
		for _, id := range now {
			for _, e := range g.out[id] {
				if e.carries() && way == Down || e.Kind == Measures && (way == Up || first[id]) {
					reach(e.To)
				}
			}
			for _, e := range g.in[id] {
				if way == Up && (e.carries() || e.Kind == Measures) {
					reach(e.From)
				}
			}
		}
	}
	return g, nil
}

// Hit is something that trouble reaches.
type Hit struct {
	ID    string
	Via   Edge // the relation along which it comes
	Depth int
	// Partly is set when another source of the same still feeds it, or the
	// things it depends on.
	Partly bool
}

// Affects returns what trouble with a thing reaches, the nearest first. With
// reading set, the trouble is what a sensor says, so that it is about the
// things that the sensor measures.
func (g *Graph) Affects(id string, reading bool) []Hit {
	at := map[string]int{id: -1}
	var hits []Hit
	reach := func(e Edge, depth int) {
		if _, ok := at[e.To]; !ok {
			at[e.To] = len(hits)
			hits = append(hits, Hit{ID: e.To, Via: e, Depth: depth, Partly: true})
		}
	}
	if reading {
		for _, e := range g.out[id] {
			if e.Kind == Measures {
				reach(e, 1)
			}
		}
	}
	for _, e := range g.out[id] {
		if e.carries() {
			reach(e, 1)
		}
	}
	for i := 0; i < len(hits); i++ {
		for _, e := range g.out[hits[i].ID] {
			if e.carries() {
				reach(e, hits[i].Depth+1)
			}
		}
	}
	// What has no other source loses all of it, and so on from there.
	full := []string{id}
	for len(full) > 0 {
		from := full[0]
		full = full[1:]
		for _, e := range g.out[from] {
			i, ok := at[e.To]
			if !ok || i < 0 || !hits[i].Partly || !(e.carries() && !g.backed(e, at) || reading && from == id && e.Kind == Measures) {
				continue
			}
			hits[i].Partly = false
			full = append(full, e.To)
		}
	}
	return hits
}

// backed reports whether something out of reach feeds the same to the same.
func (g *Graph) backed(e Edge, reached map[string]int) bool {
	return e.Kind == Feeds && e.Medium != "" && slices.ContainsFunc(g.in[e.To], func(o Edge) bool {
		_, hit := reached[o.From]
		return o.Kind == Feeds && o.Medium == e.Medium && !hit
	})
}

// Alarm is an open alarm on a device or asset.
type Alarm struct {
	ID, On string
	Raised time.Time
	Rank   int  // how severe it is; what has rank 0 explains nothing
	Silent bool // the device says nothing, which tells nothing about what it measures
}

// Late is how much later than its effect a cause may raise its alarm: rules
// wait before they raise one.
const Late = 15 * time.Minute

// subjects returns what an alarm is about.
func (g *Graph) subjects(a Alarm) []string {
	out := []string{a.On}
	if !a.Silent {
		for _, e := range g.out[a.On] {
			if e.Kind == Measures {
				out = append(out, e.To)
			}
		}
	}
	return out
}

// above returns how far away everything is that the subjects depend on.
func (g *Graph) above(subjects []string) map[string]int {
	dist := map[string]int{}
	for _, s := range subjects {
		dist[s] = 0
	}
	queue := slices.Clone(subjects)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, e := range g.in[id] {
			if _, ok := dist[e.From]; e.carries() && !ok {
				dist[e.From] = dist[id] + 1
				queue = append(queue, e.From)
			}
		}
	}
	return dist
}

// Causes returns, for each alarm that another one explains, that other one:
// the one furthest up, of those the most severe, the nearest, the oldest. It
// is a guess from how things hang together, so all alarms stay.
func (g *Graph) Causes(alarms []Alarm) map[string]string {
	n := len(alarms)
	subj := make([][]string, n)
	on := map[string][]int{} // the alarms about a thing
	for i, a := range alarms {
		subj[i] = g.subjects(a)
		for _, s := range subj[i] {
			on[s] = append(on[s], i)
		}
	}
	// up[i][j] is how far alarm j is above alarm i.
	up := make([]map[int]int, n)
	for i := range alarms {
		up[i] = map[int]int{}
		dist := g.above(subj[i])
		for id, d := range dist {
			if d == 0 {
				continue
			}
			for _, j := range on[id] {
				if have, ok := up[i][j]; j != i && (!ok || d < have) {
					up[i][j] = d
				}
			}
		}
		// Alarms about the same thing do not explain each other.
		for _, s := range subj[i] {
			for _, j := range on[s] {
				delete(up[i], j)
			}
		}
	}
	older := func(a, b Alarm) bool {
		return a.Raised.Before(b.Raised) || a.Raised.Equal(b.Raised) && a.ID < b.ID
	}
	explains := func(j, i int) bool {
		a, b := alarms[j], alarms[i]
		if _, ok := up[i][j]; !ok || a.Rank == 0 || a.Raised.After(b.Raised.Add(Late)) {
			return false
		}
		// In a loop each is above the other: the first one started it.
		_, loop := up[j][i]
		return !loop || older(a, b)
	}
	over := make([][]int, n)
	for i := range alarms {
		for j := range up[i] {
			if explains(j, i) {
				over[i] = append(over[i], j)
			}
		}
		slices.SortFunc(over[i], func(a, b int) int {
			x, y := alarms[a], alarms[b]
			switch {
			case x.Rank != y.Rank:
				return y.Rank - x.Rank
			case up[i][a] != up[i][b]:
				return up[i][a] - up[i][b]
			case older(x, y):
				return -1
			}
			return 1
		})
	}
	out := map[string]string{}
	for i := range alarms {
		// Each step goes up, and in a loop back in time, so this ends; the
		// limit is only there in case that is wrong.
		at := i
		for range n {
			if len(over[at]) == 0 {
				break
			}
			next := over[at][0]
			for _, j := range over[at] {
				if len(over[j]) == 0 {
					next = j
					break
				}
			}
			at = next
		}
		if at != i {
			out[alarms[i].ID] = alarms[at].ID
		}
	}
	return out
}
