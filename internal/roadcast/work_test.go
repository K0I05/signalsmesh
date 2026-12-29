package roadcast

import (
	"testing"
	"time"
)

// snowfall is 6 hours of snow, 1 mm of water in each, on a cold road.
func snowfall(road float64) (out []Sky) {
	for h := range 25 {
		x := Sky{Road: road, Air: road - 1, Dew: road - 2, Wind: 3, Snow: 1}
		if h >= 2 && h < 8 {
			x.Precip = 1
		}
		out = append(out, x)
	}
	return out
}

func TestLay(t *testing.T) {
	r := Road{Lat: 47, Lon: -66, Traffic: 1}
	at := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	do := func(road float64, plow, salt float64, hours ...int) []Lying {
		var w []Work
		for _, h := range hours {
			w = append(w, Work{At: at.Add(time.Duration(h) * time.Hour), Plow: plow, Salt: salt})
		}
		return r.Lay(Lying{}, at, snowfall(road), w)
	}
	frozen := func(x Lying) float64 { return x.Snow + x.Ice + x.Frost }
	none := do(-3, 0, 0)
	plow := do(-3, 1, 0, 3, 5, 7, 8)
	salt := do(-3, 1, 14, 2, 4, 6, 8)
	cold := do(-18, 1, 14, 2, 4, 6, 8)
	for _, h := range []int{6, 9, 12} {
		t.Logf("%d h: none %.2f plow %.2f salt %.2f cold %.2f %+v", h, frozen(none[h]), frozen(plow[h]), frozen(salt[h]), frozen(cold[h]), salt[h])
	}
	if !(frozen(none[8]) > 2 && frozen(plow[9]) < frozen(none[9])/2 && frozen(salt[9]) < frozen(plow[9]) && frozen(cold[9]) > frozen(salt[9])) {
		t.Error("wrong order")
	}
	if Slippery(salt[10].Condition()) || !Slippery(plow[10].Condition()) {
		t.Error(salt[10].Condition(), plow[10].Condition())
	}
	// Salt on a dry road waits for the snow, but not for ever.
	before := do(-3, 0, 14, 0)
	if before[1].Spare <= 0.5 || before[3].Snow >= none[3].Snow {
		t.Errorf("%+v, none %+v", before[:4], none[3])
	}
}

func BenchmarkLay(b *testing.B) {
	r := Road{Lat: 47, Lon: -66, Traffic: 1}
	for b.Loop() {
		r.Lay(Lying{}, time.Unix(0, 0), snowfall(-3), nil)
	}
}
