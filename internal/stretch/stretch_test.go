package stretch

import (
	"math"
	"testing"
)

func TestCut(t *testing.T) {
	line := []Point{{45, -64}, {45.01, -64}, {45.03, -64}} // 3336 m
	s, err := ParseSetup([]byte(`{"enabled": true, "parts": [{"from": 1000, "to": 1060, "bridge": true}, {"from": 3000, "to": 9000, "surface": "concrete", "skyView": 0.5}]}`))
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.Cut(line)
	if err != nil || len(all) != 5 {
		t.Fatal(len(all), err)
	}
	for i, p := range all {
		if i > 0 && all[i-1].To != p.From {
			t.Error("a gap before", i)
		}
		if p.Bridge != (i == 1) || p.Concrete != (i == 4) || (p.SkyView == 0.5) != (i == 4) {
			t.Error(i, p)
		}
		long := 0.0
		for j := 1; j < len(p.Line); j++ {
			long += 1000 * Km(p.Line[j-1], p.Line[j])
		}
		if math.Abs(long-(p.To-p.From)) > 0.1 {
			t.Error(i, "is", long, "not", p.To-p.From)
		}
	}
	if math.Abs(all[4].To-3336) > 2 || all[1].From != 1000 || all[1].To != 1060 {
		t.Error(all[1], all[4])
	}
	if len(all[2].Line) != 3 { // it has the bend at 1112 m in it
		t.Error(all[2].Line)
	}
	// A part that ends just before the road does goes on to its end.
	s = Setup{Parts: []Part{{From: 3000, To: 3330, Bridge: true}}}
	if all, _ = s.Cut(line); !all[len(all)-1].Bridge || all[len(all)-1].To < 3335 {
		t.Error(all[len(all)-1])
	}
	for _, bad := range [][]Point{nil, {{1, 1}}, {{1, 1}, {1, 1}}, {{1, 1}, {20, 1}}} {
		if _, err := s.Cut(bad); err == nil {
			t.Error(len(bad))
		}
	}
	for _, bad := range []string{`{"length": 10}`, `{"surface": "sand"}`, `{"parts": [{"from": 5, "to": 5}]}`, `{"salt": "maybe"}`, `{"on": true}`, `[]`} {
		if _, err := ParseSetup([]byte(bad)); err == nil {
			t.Error(bad)
		}
	}
}
