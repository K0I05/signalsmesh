package engine

import (
	"testing"
	"time"
)

func TestLivestockBarnPack(t *testing.T) {
	f := newFixture(t, "engine_barn")
	f.pack("livestock-barn")
	air := func(name, animals string) string {
		return f.device(name, map[string]string{"kind": "barn-climate", "animals": animals})
	}
	cows, pigs, hens := air("cows", "dairy"), air("pigs", "pigs"), air("hens", "poultry")
	fan, simple := f.device("fan", map[string]string{"kind": "barn-fan"}), f.device("simple fan", map[string]string{"kind": "barn-fan"})
	power, water := f.device("panel", map[string]string{"kind": "barn-power"}), f.device("meter", map[string]string{"kind": "barn-water"})

	warm := map[string]any{"temperature": 26.0, "humidity": 60.0, "ammonia": 8.0, "co2": 1200.0}
	litres, perHour := 0.0, 250.0
	meter := func(time.Time) map[string]any { litres += perHour / 2; return map[string]any{"water_total": litres} }
	send := map[string]func(time.Time) map[string]any{cows: always(warm), pigs: always(warm), hens: always(warm), water: meter, power: always(map[string]any{"voltage": 121.0}),
		fan: always(map[string]any{"wanted": 0.0, "running": 0.0}), simple: always(map[string]any{"running": 1.0})}
	f.runFor(75*time.Hour, 30*time.Minute, send)
	f.near(cows, "thi", 74.2, 0.1)
	f.near(cows, "heat_level", 2, 0)
	f.near(pigs, "heat_level", 1, 0)
	f.near(water, "water_change", 0, 1)
	f.near(water, "water_24h", 6000, 1)
	for _, id := range []string{cows, pigs, hens, fan, simple, power, water} {
		f.open(id) // a fan that nobody asks for may stand still
	}

	hot := map[string]any{"temperature": 34.0, "humidity": 70.0, "ammonia": 27.0, "co2": 3500.0}
	send[cows], send[pigs], send[hens] = always(hot), always(hot), always(hot)
	send[fan], send[simple] = always(map[string]any{"wanted": 1.0, "running": 0.0}), always(map[string]any{"running": 0.0})
	send[power] = always(map[string]any{"voltage": 0.0})
	f.runFor(90*time.Minute, 5*time.Minute, send)
	f.near(cows, "thi", 87.4, 0.1)
	f.open(cows, "High heat stress of dairy cattle", "Too little fresh air (carbon dioxide)", "Ammonia is high", "Ammonia above the target for dairy cattle")
	f.open(pigs, "Emergency from heat for pigs", "Too little fresh air (carbon dioxide)", "Ammonia is high")
	f.open(hens, "Too hot for poultry", "Too little fresh air (carbon dioxide)", "Ammonia is high", "Ammonia above the target for poultry")
	f.open(fan, "Fan does not run")
	f.open(simple, "Fan does not run")
	f.open(power, "Barn has no power")

	// A pipe breaks: it is noticed within the hour, long before the use of the day shows it.
	before := perHour
	perHour = 550
	f.runFor(90*time.Minute, 5*time.Minute, map[string]func(time.Time) map[string]any{water: func(time.Time) map[string]any {
		litres += perHour / 12
		return map[string]any{"water_total": litres}
	}})
	f.near(water, "water_60min_limit", 1.6*before, 5)
	f.open(water, "Water runs much faster than usual, perhaps a leak")

	// The animals drink far less.
	perHour = 100
	send[cows], send[pigs], send[hens] = always(warm), always(warm), always(warm)
	f.runFor(24*time.Hour, 30*time.Minute, send)
	f.open(water, "Water use fell by a third")
	f.open(cows)
}
