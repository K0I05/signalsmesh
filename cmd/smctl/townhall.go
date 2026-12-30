package main

import (
	"math"
	"slices"
	"sync"
	"time"
)

// The town hall, and the meters of both buildings. For three weeks its
// heating and ventilation have been running through the weekends.
var hallThings = []townThing{
	townPlace("Town hall", "building"), townPlace("Town hall plant room", "room"), townPlace("Offices", "room"),
	townDevice("Town hall boiler", "boiler"), townDevice("Town hall ventilation", "air-handler"),
	townDevice("Office temperature", "environment"),
	townDevice("Front desk thermostat", "thermostat"), townDevice("Council chamber thermostat", "thermostat"),
	townDevice("Clerk's office thermostat", "thermostat"), townDevice("Meeting room thermostat", "thermostat"),
	townDevice("Town hall power meter", "energy-meter", "grid", "north-america"), townDevice("Town hall gas meter", "gas-meter"),
	townDevice("Arena power meter", "energy-meter", "grid", "north-america"), townDevice("Outside temperature", "outside"),
}

var hallRelations = [][4]string{
	{"Town hall", "contains", "Town hall plant room"}, {"Town hall", "contains", "Offices"},
	{"Town hall plant room", "contains", "Town hall boiler"}, {"Town hall plant room", "contains", "Town hall ventilation"},
	{"Town hall plant room", "contains", "Town hall power meter"}, {"Town hall plant room", "contains", "Town hall gas meter"},
	{"Town hall", "contains", "Front desk thermostat"}, {"Town hall", "contains", "Council chamber thermostat"},
	{"Town hall", "contains", "Clerk's office thermostat"}, {"Town hall", "contains", "Meeting room thermostat"},
	{"Offices", "contains", "Office temperature"}, {"Plant room", "contains", "Arena power meter"},
	{"Town hall boiler", "feeds", "Offices", "heat"}, {"Town hall ventilation", "feeds", "Offices", "air"},
	{"Office temperature", "measures", "Offices"},
}

// Those of which weeks are sent, so that there is something to compare.
var hallPast = []string{"Air handler", "Arena power meter", "Town hall boiler", "Town hall ventilation", "Office temperature", "Town hall power meter", "Town hall gas meter", "Outside temperature"}

const (
	hallWarm, hallCool = 21.0, 16.0 // °C while its heating is on, and to which it falls
	hallLeak           = 2.4        // kW for each degree
	hallGas            = 38.26 / 3.6
)

// hallPlay is the town hall over time.
type hallPlay struct {
	zone  *time.Location
	broke time.Time // since when it runs through the weekends
	// The counters of the three meters: kWh, kWh and m³.
	counts counters
}

func newHall(now time.Time, zone *time.Location) *hallPlay {
	y, m, d := now.In(zone).AddDate(0, 0, -21).Date()
	p := &hallPlay{zone: zone, broke: time.Date(y, m, d, 0, 0, 0, 0, zone)}
	p.counts.rate = func(t time.Time) []float64 { return []float64{p.hallPower(t), p.arenaPower(t), p.boiler(t) / hallGas} }
	return p
}

// outside is the air outside, °C, in a town on the Atlantic coast.
func outside(t time.Time) float64 {
	h := float64(t.Unix()) / 3600
	year := 7.5 - 11.5*math.Cos(2*math.Pi*(h/24-24)/365.25)
	return year + 2.5*math.Sin(h/24*1.13) + 2*math.Sin(h/24*0.47+1) - 2.5*math.Cos(2*math.Pi*(h-7)/24)
}

// on says whether the heating and the ventilation are switched on: from 7:30
// to 17:00 from Monday to Friday, also on holidays, and since it broke all
// through Saturday and Sunday.
func (p *hallPlay) on(t time.Time) bool {
	l := t.In(p.zone)
	if w := l.Weekday(); w == time.Saturday || w == time.Sunday {
		return !t.Before(p.broke)
	}
	at := l.Hour()*60 + l.Minute()
	return at >= 7*60+30 && at < 17*60
}

// room is the air in the offices. It cools down slowly and warms up in two
// hours.
func (p *hallPlay) room(t time.Time) float64 {
	on := p.on(t)
	back := 0.0
	for back < 72 && p.on(t.Add(-time.Duration(back*float64(time.Hour)))) == on {
		back += 0.25
	}
	cool := func(hours float64) float64 {
		return max(hallCool, hallCool-2+(hallWarm-hallCool+2)*math.Exp(-hours/11))
	}
	if !on {
		return cool(back)
	}
	return hallWarm - (hallWarm-hallCool)*math.Exp(-back/0.7)*0.8
}

// boiler is what it burns, kW.
func (p *hallPlay) boiler(t time.Time) float64 {
	leak := func(inside float64) float64 { return hallLeak * max(0, inside-outside(t)) }
	switch room := p.room(t); {
	case p.on(t):
		return leak(hallWarm)*1.25 + 20*math.Max(0, hallWarm-0.2-room)/5
	case room <= hallCool+0.01:
		return leak(hallCool)
	}
	return 0
}

func (p *hallPlay) office(t time.Time) bool {
	l := t.In(p.zone)
	return l.Weekday() != time.Saturday && l.Weekday() != time.Sunday && l.Hour() >= 8 && l.Hour() < 17
}

func (p *hallPlay) hallPower(t time.Time) float64 {
	kw := 3.2
	if p.office(t) {
		kw += 13
	}
	if p.on(t) {
		kw += 5.5
	}
	return kw
}

func (p *hallPlay) arenaPower(t time.Time) float64 {
	kw := 88 + 14.8 + 6.2 + 6 + 0.6*outside(t)
	if h := t.In(p.zone).Hour(); h >= 6 && h < 23 {
		kw += 32
	}
	return kw
}

// counters add up what some meters count: rate is that of each in an hour.
type counters struct {
	rate func(time.Time) []float64

	mu   sync.Mutex
	sums [][]float64 // the counters every quarter of an hour
}

var countersFrom = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func (c *counters) at(t time.Time) []float64 {
	const step = 15 * time.Minute
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sums) == 0 {
		c.sums = append(c.sums, make([]float64, len(c.rate(countersFrom))))
	}
	n := max(0, int(t.Sub(countersFrom)/step))
	add := func(to []float64, from time.Time, hours float64) []float64 {
		to = slices.Clone(to)
		for i, v := range c.rate(from) {
			to[i] += v * hours
		}
		return to
	}
	for len(c.sums) <= n {
		last := len(c.sums) - 1
		c.sums = append(c.sums, add(c.sums[last], countersFrom.Add(time.Duration(last)*step), step.Hours()))
	}
	start := countersFrom.Add(time.Duration(n) * step)
	return add(c.sums[n], start, max(0, t.Sub(start).Hours()))
}

func (p *hallPlay) at(t time.Time) map[string]map[string]any {
	round := func(v float64, places float64) float64 { return math.Round(v*places) / places }
	sway := func(minutes, size float64) float64 {
		return size * math.Sin(2*math.Pi*float64(t.Unix())/60/minutes)
	}
	one := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	c, on, burn := p.counts.at(t), p.on(t), p.boiler(t)
	fan := 0.0
	if on {
		fan = 5.5 + sway(29, 0.2)
	}
	return map[string]map[string]any{
		"Town hall boiler": {"running": one(burn > 0), "input": round(burn, 10)},
		// It heats the air and cools it again, which nobody would notice.
		"Town hall ventilation": {"running": one(on), "wanted": one(on), "power": round(fan, 10), "heating_valve": one(on) * 46, "cooling_valve": one(on) * 18,
			"outside_air": round(outside(t), 10), "return_air": round(p.room(t), 10), "mixed_air": round(0.25*outside(t)+0.75*p.room(t), 10),
			"supply_temperature": round(18.3+sway(37, 0.4), 10), "supply_setpoint": 18, "return_co2": math.Round(430 + 330*breathing(t.In(p.zone), 8.5, 16.5) + sway(43, 9))},
		"Office temperature":    {"temperature": round(p.room(t)+sway(41, 0.1), 10)},
		"Town hall power meter": {"energy_kwh": round(c[0], 100), "power_w": math.Round(p.hallPower(t) * 1000), "voltage_v": round(120.4+sway(53, 0.9), 10)},
		"Arena power meter":     {"energy_kwh": round(c[1], 100), "power_w": math.Round(p.arenaPower(t) * 1000), "voltage_v": round(121.1+sway(47, 1.1), 10)},
		"Town hall gas meter":   {"volume": round(c[2], 1000)},
		"Outside temperature":   {"temperature": round(outside(t), 10)},
	}
}

// hallSetups are the settings of both buildings. The prices are made up.
func hallSetups(ids map[string]string, zone string) map[string]map[string]any {
	at := func(name, stream string) map[string]any { return map[string]any{"device": ids[name], "stream": stream} }
	with := func(m map[string]any, more ...any) map[string]any {
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	prices := map[string]any{"electricity": map[string]any{"price": 0.16, "unit": "kWh"}, "gas": map[string]any{"price": 15, "unit": "GJ"}}
	holidays := []string{"new-year", "february", "good-friday", "canada", "august", "labour", "reconciliation", "thanksgiving", "remembrance", "christmas", "boxing"}
	return map[string]map[string]any{
		"Lakeside Arena": {"building": map[string]any{
			"enabled": true, "type": "arena", "area": 3400, "region": "CA-NS", "tz": zone, "before": 60, "after": 30, "holidays": []string{"christmas"},
			"hours":     []any{map[string]any{"days": []int{1, 2, 3, 4, 5}, "from": "06:00", "to": "23:00"}, map[string]any{"days": []int{6, 7}, "from": "07:00", "to": "22:00"}},
			"equipment": []any{with(at("Air handler", "running"), "kind", "ventilation", "power", "power", "unit", "kW")},
			"meters":    []any{with(at("Arena power meter", "energy_kwh"), "fuel", "electricity", "unit", "kWh")},
			"outside":   at("Outside temperature", "temperature"), "tariffs": prices,
		}},
		"Town hall": {"building": map[string]any{
			"enabled": true, "type": "office", "area": 2400, "region": "CA-NS", "tz": zone, "before": 60, "after": 30, "holidays": holidays,
			"hours": []any{map[string]any{"days": []int{1, 2, 3, 4, 5}, "from": "08:30", "to": "16:30"}},
			"equipment": []any{with(at("Town hall boiler", "running"), "kind", "heating", "fuel", "gas", "power", "input", "unit", "kW"),
				with(at("Town hall ventilation", "running"), "kind", "ventilation", "power", "power", "unit", "kW")},
			"room": at("Office temperature", "temperature"), "heatTo": 16,
			"meters":  []any{with(at("Town hall power meter", "energy_kwh"), "fuel", "electricity", "unit", "kWh"), with(at("Town hall gas meter", "volume"), "fuel", "gas", "unit", "m³")},
			"outside": at("Outside temperature", "temperature"), "tariffs": prices,
		}},
	}
}
