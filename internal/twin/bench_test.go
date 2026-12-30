package twin

import (
	"fmt"
	"testing"
	"time"
)

// A switchboard goes out and 1000 things below it raise an alarm each.
func BenchmarkCauses(b *testing.B) {
	var edges []Edge
	alarms := []Alarm{{ID: "s", On: "s", Rank: 4}}
	for i := range 999 {
		from, id := "s", fmt.Sprint("d", i)
		if i >= 30 {
			from = fmt.Sprint("d", i/30)
		}
		edges = append(edges, Edge{ID: id, From: from, To: id, Kind: Feeds})
		alarms = append(alarms, Alarm{ID: id, On: id, Rank: 3, Raised: time.Unix(int64(i), 0)})
	}
	g := NewGraph(edges...)
	for b.Loop() {
		if len(g.Causes(alarms)) != 999 {
			b.Fatal("not all explained")
		}
	}
}
