package main

import (
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

// The office tower with its tenants. Each has a meter of its own; one moved
// out, and another one took its floors.
var towerThings = []townThing{
	townPlace("Harbour Tower", "building"),
	townDevice("Tower power meter", "energy-meter"), townDevice("Tower gas meter", "gas-meter"), townDevice("Tower ventilation", "air-handler"),
	townDevice("Floors 1 and 2 meter", "energy-meter", "grid", "north-america"), townDevice("Floors 3 to 5 meter", "energy-meter", "grid", "north-america"),
	townDevice("Floor 6 meter", "energy-meter", "grid", "north-america"), townDevice("Floors 7 and 8 meter", "energy-meter", "grid", "north-america"),
	townDevice("Floors 9 to 11 meter", "energy-meter", "grid", "north-america"),
}

// Those of the tenants, in the order of towerPlay.power.
var towerMeters = []string{"Floors 1 and 2 meter", "Floors 3 to 5 meter", "Floor 6 meter", "Floors 7 and 8 meter", "Floors 9 to 11 meter"}

var towerPast = append([]string{"Tower power meter", "Tower gas meter", "Tower ventilation"}, towerMeters...)

func towerRelations() (out [][4]string) {
	for _, name := range towerPast {
		out = append(out, [4]string{"Harbour Tower", "contains", name})
	}
	return out
}

type towerPlay struct {
	zone   *time.Location
	moved  time.Time // the first day of the tenant who is on floors 7 and 8 now
	left   time.Time // since when the studio leaves things on at night
	counts counters  // the tenants, the whole tower, and its gas
}

func newTower(now time.Time, zone *time.Location) *towerPlay {
	y, m, d := now.In(zone).Date()
	p := &towerPlay{zone: zone, moved: time.Date(y, m-1, 1, 0, 0, 0, 0, zone), left: time.Date(y, m, d-18, 0, 0, 0, 0, zone)}
	p.counts.rate = func(t time.Time) []float64 {
		all := p.power(t)
		sum := p.common(t)
		for _, v := range all {
			sum += v
		}
		return append(all, sum, p.gas(t)/hallGas)
	}
	return p
}

// busy goes from 0 to 1 as people come, and back as they leave: hours of the
// day, on working days.
func (p *towerPlay) busy(t time.Time, from, to float64) float64 {
	l := t.In(p.zone)
	if l.Weekday() == time.Saturday || l.Weekday() == time.Sunday {
		return 0
	}
	h := float64(l.Hour()) + float64(l.Minute())/60
	day := 1 + 0.06*math.Sin(float64(l.YearDay())*1.9) + 0.04*math.Sin(float64(l.YearDay())*0.7)
	return day * min(1, max(0, (h-from+0.5)/1.5)) * min(1, max(0, (to+0.5-h)/1.5))
}

// power is what each tenant uses, kW.
func (p *towerPlay) power(t time.Time) []float64 {
	studio := 1.8 + 12*p.busy(t, 9, 19)
	if !t.Before(p.left) {
		studio += 6.5 * (1 - min(1, p.busy(t, 9, 19)))
	}
	upper := 3.5 + 20*p.busy(t, 8, 17) // the insurance office
	if !t.Before(p.moved) {
		upper = 15 + 21*p.busy(t, 10, 20) // the games and their servers
	}
	return []float64{6 + 21*p.busy(t, 8, 18), 4.5 + 31*p.busy(t, 8, 20), studio, upper, 4 + 34*p.busy(t, 7, 17)}
}

// common is everything else, kW: lifts, corridors, pumps and ventilation.
func (p *towerPlay) common(t time.Time) float64 {
	kw := 22 + 26*p.busy(t, 7, 19)
	if p.on(t) {
		kw += 18 + 1.6*max(0, outside(t)-13)
	}
	return kw
}

func (p *towerPlay) on(t time.Time) bool {
	l := t.In(p.zone)
	return l.Weekday() != time.Saturday && l.Weekday() != time.Sunday && l.Hour() >= 6 && l.Hour() < 19
}

func (p *towerPlay) gas(t time.Time) float64 {
	inside := 16.0
	if p.on(t) {
		inside = 19
	}
	return 4.5 * max(0, inside-outside(t))
}

func (p *towerPlay) at(t time.Time) map[string]map[string]any {
	round := func(v, places float64) float64 { return math.Round(v*places) / places }
	c, power := p.counts.at(t), p.power(t)
	out := map[string]map[string]any{}
	whole := p.common(t)
	for i, name := range towerMeters {
		whole += power[i]
		out[name] = map[string]any{"energy_kwh": round(c[i], 100), "power_w": math.Round(power[i] * 1000), "voltage_v": round(120.6+0.8*math.Sin(float64(t.Unix())/500+float64(i)), 10)}
	}
	n := len(towerMeters)
	out["Tower power meter"] = map[string]any{"energy_kwh": round(c[n], 100), "power_w": math.Round(whole * 1000)}
	out["Tower gas meter"] = map[string]any{"volume": round(c[n+1], 1000)}
	fan := map[string]any{"running": 0, "power": 0.0}
	if p.on(t) {
		fan = map[string]any{"running": 1, "power": 18.0}
	}
	fan["return_co2"] = math.Round(430 + 380*breathing(t.In(p.zone), 7.5, 17.5) + 9*math.Sin(float64(t.Unix())/800))
	out["Tower ventilation"] = fan
	return out
}

func towerSetup(ids map[string]string, zone string) map[string]any {
	at := func(name, stream string) map[string]any { return map[string]any{"device": ids[name], "stream": stream} }
	fan, power, gas := at("Tower ventilation", "running"), at("Tower power meter", "energy_kwh"), at("Tower gas meter", "volume")
	fan["kind"], fan["power"], fan["unit"] = "ventilation", "power", "kW"
	power["fuel"], power["unit"], gas["fuel"], gas["unit"] = "electricity", "kWh", "gas", "m³"
	return map[string]any{"building": map[string]any{
		"enabled": true, "type": "office", "area": 10800, "region": "CA-NS", "tz": zone, "before": 60, "after": 30, "holidays": []string{},
		"hours":     []any{map[string]any{"days": []int{1, 2, 3, 4, 5}, "from": "07:00", "to": "19:00"}},
		"equipment": []any{fan}, "meters": []any{power, gas}, "outside": at("Outside temperature", "temperature"),
		"limit":   map[string]any{"perArea": 45, "price": 100}, // made up, too
		"tariffs": map[string]any{"electricity": map[string]any{"price": 0.16, "unit": "kWh"}, "gas": map[string]any{"price": 15, "unit": "GJ"}},
	}}
}

// tenants are made up, and so are their names.
func (p *towerPlay) tenants(ids map[string]string) []building.Tenant {
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	long := day(p.moved.AddDate(-3, 0, 0))
	one := func(name, place string, area float64, starts, ends string, meter int) building.Tenant {
		return building.Tenant{Name: name, Place: place, Area: area, Starts: starts, Ends: ends,
			Meters: []building.Meter{{Point: building.Point{Device: ids[towerMeters[meter]], Stream: "energy_kwh"}, Fuel: "electricity", Unit: "kWh"}}}
	}
	return []building.Tenant{
		one("Puffin Savings", "Floors 1 and 2", 1800, long, "", 0), one("Alder and Finch Law", "Floors 3 to 5", 2700, long, "", 1),
		one("Driftwood Studio", "Floor 6", 900, day(p.moved.AddDate(-1, 0, 0)), "", 2),
		one("Tidemark Insurance", "Floors 7 and 8", 1800, long, day(p.moved.AddDate(0, 0, -1)), 3), one("Gannet Games", "Floors 7 and 8", 1800, day(p.moved), "", 3),
		one("Breakwater Engineering", "Floors 9 to 11", 2700, long, "", 4),
	}
}
