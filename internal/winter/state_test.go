package winter

import (
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

func TestWorks(t *testing.T) {
	at := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	kg := 220.0
	in := Input{Setup: Setup{Lanes: 2}, At: at, Pieces: []Piece{{RoadID: "a", To: 1000}, {RoadID: "a", From: 1000, To: 2000}, {RoadID: "b", To: 1000}}}
	works := in.Works([]vehicle.Pass{
		{Road: "a", Start: at, End: at.Add(10 * time.Minute), Metres: 1100, Plowed: []vehicle.Range{{0, 1100}}, Treated: []vehicle.Range{{0, 1100}}, Kg: &kg, Material: "salt"},
	}, []Act{{At: at.Add(time.Hour), Plow: true, Whole: true}, {At: at.Add(2 * time.Hour), Material: "salt", Rate: 60, Parts: []Part{{Road: "b", To: 1000}}}})
	if len(works) != 3 {
		t.Fatal(works)
	}
	// The truck served all of the first piece and a tenth of the second.
	if a := works[0]; len(a) != 2 || a[0].Plow != 0.5 || a[0].Salt <= 0 || a[1].Plow != 1 || a[1].Salt != 0 {
		t.Errorf("%+v", a)
	}
	if a := works[1]; len(a) != 1 || !a[0].At.Equal(at.Add(time.Hour)) {
		t.Errorf("%+v", a)
	}
	if b := works[2]; len(b) != 2 || b[0].Salt != 0 || b[1].Salt <= 0 || b[1].Plow != 0 {
		t.Errorf("%+v", b)
	}
}

func TestCarryOn(t *testing.T) {
	at := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	setup := usual(t, "")
	was := route(setup, func(int) roadcast.Sky { return roadcast.Sky{Road: -3, Air: -4, Dew: -5, Wind: 2, Precip: 1, Snow: 1} })
	now := route(setup, func(int) roadcast.Sky { return roadcast.Sky{Road: -3, Air: -4, Dew: -5, Wind: 2} })
	was.At, now.At = at, at.Add(2*time.Hour)
	state := was.Remember()

	left := now
	left.Pieces = append([]Piece(nil), now.Pieces...)
	left.CarryOn(state, make([][]roadcast.Work, len(left.Pieces)))
	if s := left.Pieces[0].On.Surface; s.Snow+s.Ice < 1.5 {
		t.Errorf("two hours of snow left %+v", s)
	}
	plowed := now
	plowed.Pieces = append([]Piece(nil), now.Pieces...)
	works := make([][]roadcast.Work, len(plowed.Pieces))
	for i := range works {
		works[i] = []roadcast.Work{{At: at.Add(110 * time.Minute), Plow: 1}}
	}
	plowed.CarryOn(state, works)
	if a, b := plowed.Pieces[0].On.Surface.Snow, left.Pieces[0].On.Surface.Snow; a >= b/2 {
		t.Errorf("plowed %.2f, left %.2f", a, b)
	}
	// What is remembered from another day is of no use.
	old := now
	old.Pieces = append([]Piece(nil), now.Pieces...)
	old.At = at.Add(72 * time.Hour)
	old.CarryOn(state, make([][]roadcast.Work, len(old.Pieces)))
	if old.Pieces[0].On != now.Pieces[0].On {
		t.Errorf("%+v", old.Pieces[0].On)
	}
}

// Once a round is done, the next one waits, but not for ever.
func TestRest(t *testing.T) {
	in := route(usual(t, ""), func(int) roadcast.Sky { return roadcast.Sky{Road: -2, Air: -3, Dew: -4, Wind: 2, Precip: 0.8, Snow: 1} })
	first := func() time.Duration { return Make(in, 2).Options[0].Acts[0].At.Sub(in.At) }
	if d := first(); d != 0 {
		t.Fatal(d)
	}
	in.Done = in.Works(nil, []Act{{At: in.At.Add(-10 * time.Minute), Material: "salt", Rate: 50, Whole: true}})
	if d := first(); d != 2*time.Hour {
		t.Error(d)
	}
	// Part of the route does not count as a round, nor one of long ago.
	in.Done = in.Works(nil, []Act{{At: in.At.Add(-10 * time.Minute), Plow: true, Parts: []Part{{Road: "a", To: 10000}}}, {At: in.At.Add(-5 * time.Hour), Plow: true, Whole: true}})
	if d := first(); d != 0 {
		t.Error(d)
	}
}
