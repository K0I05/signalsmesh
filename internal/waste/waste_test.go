package waste

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

var day = time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)

func at(d float64) time.Time { return day.Add(time.Duration(d * 24 * float64(time.Hour))) }

func setup(t *testing.T, raw string) Setup {
	t.Helper()
	s, err := ParseSetup(json.RawMessage(raw))
	if err != nil {
		t.Fatal(raw, err)
	}
	return s
}

func TestSetup(t *testing.T) {
	s := setup(t, `{"bins": {"waste": "park"}, "stream": "distance", "empty": 120, "full": 20}`)
	if s.Limit != 80 || *s.Ahead != 1 || s.Fill(120) != 0 || s.Fill(70) != 50 || s.Fill(5) != 100 || s.Fill(300) != 0 {
		t.Fatal(s, s.Fill(70))
	}
	if s := setup(t, `{"bins": {"waste": "park"}, "stream": "fill", "ahead": 0}`); s.Fill(42.04) != 42 || *s.Ahead != 0 {
		t.Fatal(s)
	}
	for _, bad := range []string{`{}`, `[]`, `{"bins": {"a": "b"}}`, `{"stream": "x"}`, `{"bins": {"a": "b"}, "stream": "x", "empty": 3}`,
		`{"bins": {"a": "b"}, "stream": "x", "empty": 3, "full": 3}`, `{"bins": {"a": "b"}, "stream": "x", "limit": 101}`, `{"bins": {"a": "b"}, "stream": "x", "ahead": 15}`,
		`{"bins": {"a": "b"}, "stream": "x", "start": [44]}`, `{"bins": {"a": "b"}, "stream": "x", "start": [144, 3]}`, `{"bins": {"a": "b"}, "stream": "x", "tz": "Moon"}`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// 10 points a day, emptied every 6 days at 60 %.
func TestFollow(t *testing.T) {
	var list []Reading
	for i := range 4 * 20 {
		list = append(list, Reading{at(float64(i) / 4), math.Mod(float64(i)/4, 6) * 10})
	}
	b := &Bin{}
	got := b.Follow(list) // the last reading is at day 19.75
	if len(got) != 3 || got[0].Before != 57.5 || got[0].Days != 0 || got[1].Days != 6 || !got[2].Time.Equal(at(18)) {
		t.Fatal(got)
	}
	pace, ok := b.Pace()
	if !ok || math.Abs(pace-10) > 0.5 {
		t.Fatal(pace)
	}
	if full, ok := b.At(80); !ok || math.Abs(full.Sub(at(26)).Hours()) > 12 {
		t.Fatal(full)
	}
	s := setup(t, `{"bins": {"a": "b"}, "stream": "x"}`)
	if Needs(b, s, 1, at(20)) || !Needs(b, s, 7, at(20)) {
		t.Fatal("days ahead")
	}
	// In pieces it comes to the same.
	c := &Bin{}
	var again []Emptied
	for i := range list {
		again = append(again, c.Follow(list[max(0, i-3):i+1])...)
	}
	if !slices.Equal(again, got) || c.Fill != b.Fill || c.Rise != b.Rise {
		t.Fatal(again, c)
	}
}

func TestDoubt(t *testing.T) {
	b := &Bin{}
	// A bag below the sensor, and an echo from the side of the bin.
	if got := b.Follow([]Reading{{at(0), 40}, {at(1), 95}, {at(2), 45}, {at(3), 0}, {at(4), 48}}); len(got) != 0 || b.Fill != 48 || b.Doubt != nil {
		t.Fatal(got, b)
	}
	// A lot at once, that stays.
	if got := b.Follow([]Reading{{at(5), 90}, {at(6), 92}}); len(got) != 0 || b.Fill != 92 {
		t.Fatal(got, b)
	}
	// Full for days: that does not make it slower.
	b.Follow([]Reading{{at(7), 97}, {at(8), 97}, {at(20), 98}})
	pace, _ := b.Pace()
	if b.Topped == nil || !b.Topped.Equal(at(7)) || math.Abs(pace-58.0/7) > 0.01 {
		t.Fatal(b, pace)
	}
	// Emptied only after two readings that say so.
	if got := b.Follow([]Reading{{at(21), 5}}); len(got) != 0 {
		t.Fatal(got)
	}
	if got := b.Follow([]Reading{{at(22), 9}}); len(got) != 1 || got[0].Before != 98 || !got[0].Time.Equal(at(21)) || b.Fill != 9 || !b.Emptied {
		t.Fatal(got, b)
	}
	// Nothing known, and one that never gets fuller.
	if (*Bin)(nil).Known(at(1)) || b.Known(at(25)) {
		t.Fatal("known")
	}
	c := &Bin{}
	c.Follow([]Reading{{at(0), 10}, {at(5), 10}})
	if _, ok := c.At(80); ok {
		t.Fatal("no pace")
	}
}

func TestJudge(t *testing.T) {
	s := setup(t, `{"bins": {"a": "b"}, "stream": "x"}`)
	bins := map[string]*Bin{}
	for id, f := range map[string][2]float64{"brim": {60, 98}, "due": {60, 82}, "soon": {60, 75}, "half": {40, 45}} {
		bins[id] = &Bin{}
		bins[id].Follow([]Reading{{at(0), f[0]}, {at(1), (f[0] + f[1]) / 2}, {at(2), f[1]}})
	}
	x := Judge(bins, []string{"brim", "due", "soon", "half", "gone"}, s, at(2))
	if x.Bins != 5 || x.Full != 1 || x.Due != 2 || x.Soon != 3 || x.Silent != 1 || x.Average != 75 {
		t.Fatal(x)
	}
	if Judge(bins, []string{"gone"}, s, at(2)) != nil {
		t.Fatal("nothing known")
	}
}

func TestRound(t *testing.T) {
	// On a circle the shortest round is the circle.
	const n = 24
	var all []Place
	for i := range n {
		a := 2 * math.Pi * float64(i) / n
		all = append(all, Place{44 + 0.01*math.Sin(a), -63 + 0.01*math.Cos(a)/math.Cos(44*math.Pi/180)})
	}
	mixed := slices.Clone(all)
	r := rand.New(rand.NewPCG(1, 2))
	r.Shuffle(n, func(i, j int) { mixed[i], mixed[j] = mixed[j], mixed[i] })
	order, length := Round(nil, mixed)
	want := 0.0
	for i := range all {
		want += Metres(all[i], all[(i+1)%n])
	}
	if len(order) != n || math.Abs(length-want) > 1 {
		t.Fatal(length, want)
	}
	seen := map[int]bool{}
	for _, i := range order {
		seen[i] = true
	}
	if len(seen) != n {
		t.Fatal(order)
	}
	start := Place{44, -63}
	if order, length := Round(&start, all[:1]); len(order) != 1 || math.Abs(length-2*Metres(start, all[0])) > 2 {
		t.Fatal(order, length)
	}
	if order, _ := Round(&start, nil); order != nil {
		t.Fatal(order)
	}
	many := make([]Place, 2000)
	for i := range many {
		many[i] = Place{44 + r.Float64()/10, -63 + r.Float64()/10}
	}
	began := time.Now()
	if order, _ := Round(&start, many); len(order) != 2000 || time.Since(began) > 3*time.Second {
		t.Fatal(time.Since(began))
	}
	t.Log("2000 bins in", time.Since(began))
}
