package stretch

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func feature(props string, line ...[2]float64) string {
	b, _ := json.Marshal(line)
	return fmt.Sprintf(`{"type": "Feature", "properties": %s, "geometry": {"type": "LineString", "coordinates": %s}}`, props, b)
}

func collection(all ...string) []byte {
	return []byte(`{"type": "FeatureCollection", "features": [` + strings.Join(all, ",") + `]}`)
}

func TestReadRoads(t *testing.T) {
	// A road in pieces, out of order, one of them backwards, with a bridge
	// in the middle, and a second road of the same name far away.
	b := collection(
		feature(`{"RTNUMBER1": "7", "STRUCTTYPE": "None"}`, [2]float64{-64, 45.02}, [2]float64{-64, 45.03}),
		feature(`{"RTNUMBER1": "7", "STRUCTTYPE": "None"}`, [2]float64{-64, 45}, [2]float64{-64, 45.005}, [2]float64{-64, 45.01}),
		feature(`{"RTNUMBER1": "7", "STRUCTTYPE": "Bridge moveable"}`, [2]float64{-64, 45.02}, [2]float64{-64, 45.01}),
		feature(`{"RTNUMBER1": "7"}`, [2]float64{-60, 45}, [2]float64{-60, 45.01}),
		feature(`{"RTNUMBER1": "7"}`, [2]float64{-59, 45}, [2]float64{-59, 45.002}), // a scrap
		feature(`{"RTNUMBER1": "None"}`, [2]float64{-61, 45}, [2]float64{-61, 45.01}),
	)
	roads, nameless, err := Read(b, "")
	if err != nil || nameless != 1 || len(roads) != 2 {
		t.Fatal(roads, nameless, err)
	}
	r := roads[0]
	if r.Name != "Route 7" || roads[1].Name != "Route 7 (2)" || len(r.Line) != 4 || math.Abs(r.M-3336) > 5 {
		t.Error(roads)
	}
	if len(r.Parts) != 1 || !r.Parts[0].Bridge || math.Abs(r.Parts[0].From-1112) > 2 || math.Abs(r.Parts[0].To-2224) > 2 {
		t.Error(r.Parts)
	}
	if _, err := (Setup{Parts: r.Parts}).Cut(r.Line); err != nil {
		t.Error(err)
	}
	if roads, _, err = Read(b, "structtype"); err != nil || roads[0].Name != "Bridge moveable" {
		t.Error(roads, err)
	}

	// A long, winding one is divided, and every piece fits in an attribute.
	var all []string
	for i := range 400 {
		var line [][2]float64
		for j := range 6 {
			k := float64(5*i + j)
			line = append(line, [2]float64{-64 + 0.002*math.Sin(k), 45 + 0.001*k})
		}
		all = append(all, feature(fmt.Sprintf(`{"name": "Long", "bridge": %v}`, i%3 == 0), line...))
	}
	roads, _, err = Read(collection(all...), "")
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range roads {
		if i > 0 && r.Line[0] != roads[i-1].Line[len(roads[i-1].Line)-1] {
			t.Error(r.Name, "does not go on from the one before")
		}
		b, _ := json.Marshal(r.Parts)
		if r.M > RoadM || len(r.Line) > roadPoints || len(r.Line)*22 > 16<<10 || len(b) > 14<<10 {
			t.Error(r.Name, r.M, len(r.Line), len(b))
		}
		if _, err := (Setup{Parts: r.Parts}).Cut(r.Line); err != nil {
			t.Error(r.Name, err)
		}
	}
	sum := 0.0
	for _, r := range roads {
		sum += r.M
	}
	whole := 0.0
	for k := range 2000 {
		at := func(k float64) Point { return Point{45 + 0.001*k, -64 + 0.002*math.Sin(k)} }
		whole += 1000 * Km(at(float64(k)), at(float64(k+1)))
	}
	if math.Abs(sum-whole) > 0.01*whole {
		t.Error("the parts are", sum, "m, not", whole)
	}

	for _, bad := range [][]byte{[]byte(`{}`), []byte(`x`), collection(), collection(feature(`{}`, [2]float64{1, 1}, [2]float64{1, 2})),
		collection(feature(`{"name": "x"}`, [2]float64{500000, 4900000}, [2]float64{500100, 4900000}))} {
		if _, _, err := Read(bad, ""); err == nil {
			t.Error(string(bad))
		}
	}
}
