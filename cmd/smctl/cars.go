package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"time"
)

// A street with a sensor in each space, and a parking lot with a gate that
// counts the cars.
const (
	carSpaces = 10 // on the street
	carLot    = 60
	carSign   = "Harbour lot sign"
	carGate   = "Harbour lot gate"
)

type carsPlay struct {
	zone    *time.Location
	start   time.Time // counters begin
	counted time.Time
	sign    simSign
}

func newCars(now time.Time, zone *time.Location) *carsPlay {
	t := now.In(zone)
	return &carsPlay{zone: zone, start: time.Date(2026, 1, 1, 0, 0, 0, 0, zone), counted: time.Date(t.Year(), t.Month(), t.Day()-55, 3, 0, 0, 0, zone)}
}

func carSpace(i int) string { return fmt.Sprintf("Church Street %d", i+1) }

func carThings() []townThing {
	out := []townThing{
		{name: "Church Street", labels: map[string]string{"kind": "parking"}},
		{name: "Harbour lot", labels: map[string]string{"kind": "parking", "guide": "harbour-lot"}},
		townDevice(carGate, "parking-gate"), townDevice(carSign, "message-sign", "guide", "harbour-lot"),
	}
	for i := range carSpaces {
		more := []string{"parking", "church-street"}
		if i < 2 {
			more = append(more, "space", []string{"accessible", "charging"}[i])
		}
		out = append(out, townDevice(carSpace(i), "parking-space", more...))
	}
	return out
}

func carRelations() [][4]string {
	out := [][4]string{{carGate, "measures", "Harbour lot"}, {"Harbour lot", "serves", "Town hall"}}
	for i := range carSpaces {
		out = append(out, [4]string{carSpace(i), "measures", "Church Street"})
	}
	return out
}

func carPast() []string {
	out := []string{carGate}
	for i := range carSpaces {
		out = append(out, carSpace(i))
	}
	return out
}

// demand is which share of the spaces is wanted.
func demand(t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
	hill := func(from, top, end, to float64) float64 {
		rise, fall := min(1, max(0, (h-from)/(top-from))), min(1, max(0, (to-h)/(to-end)))
		smooth := func(x float64) float64 { return x * x * (3 - 2*x) }
		return smooth(rise) * smooth(fall)
	}
	switch t.Weekday() {
	case time.Saturday:
		return 0.12 + 0.6*hill(9, 13, 14, 20)
	case time.Sunday:
		return 0.12 + 0.25*hill(10, 14, 15, 20)
	}
	return 0.12 + 0.9*hill(7, 11, 14, 20)
}

// space says whether one of the street is taken. Cars stay for 35 to 100
// minutes, but in the fourth space for four hours.
func (p *carsPlay) space(i int, t time.Time) bool {
	stay := time.Duration(35+(i*29)%66) * time.Minute
	if i == 3 {
		stay = 4 * time.Hour
	}
	n := int64(t.Sub(p.start) / stay)
	mid := p.start.Add(time.Duration(n)*stay + stay/2).In(p.zone)
	h := fnv.New32a()
	fmt.Fprint(h, i, "/", n)
	return float64(h.Sum32()%1000)/1000 < demand(mid)
}

// gate returns how many cars went in and out since the counters began.
func (p *carsPlay) gate(t time.Time) (in, out float64) {
	t = t.In(p.zone)
	midnight := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, p.zone)
	days := math.Round(midnight.Sub(p.start).Hours() / 24)
	x := min(1, max(0, (t.Sub(midnight).Hours()-6)/17))
	left := 420 * (days + x*x*(3-2*x))
	return math.Floor(left + carLot*min(1, demand(t))), math.Floor(left)
}

func (p *carsPlay) at(t time.Time) map[string]map[string]any {
	in, out := p.gate(t)
	all := map[string]map[string]any{carGate: {"cars_in": in, "cars_out": out}, carSign: p.sign.at(t)}
	for i := range carSpaces {
		v := 0.0
		if p.space(i, t) {
			v = 1
		}
		all[carSpace(i)] = map[string]any{"occupied": v, "battery": float64(97 - i)}
	}
	return all
}

func (p *carsPlay) setups(ids map[string]string, place map[string]any, tz string) map[string]map[string]any {
	in, out := p.gate(p.counted)
	gate := func(stream string, leaves bool) map[string]any {
		return map[string]any{"device": ids[carGate], "stream": stream, "out": leaves}
	}
	all := map[string]map[string]any{
		"Church Street": {"parking": map[string]any{"enabled": true, "spaces": carSpaces, "counts": "spaces", "sensors": map[string]any{"parking": "church-street"}, "stream": "occupied",
			"limit": 120, "from": "08:00", "to": "18:00", "days": []int{1, 2, 3, 4, 5, 6}, "tz": tz}},
		"Harbour lot": {"parking": map[string]any{"enabled": true, "spaces": carLot, "counts": "gates", "gates": []any{gate("cars_in", false), gate("cars_out", true)},
			"counted": map[string]any{"at": p.counted.UTC().Format(time.RFC3339), "taken": in - out}, "tz": tz}},
	}
	lat, ok1 := place["latitude"].(float64)
	lon, ok2 := place["longitude"].(float64)
	if ok1 && ok2 {
		all["Harbour lot"]["latitude"], all["Harbour lot"]["longitude"] = lat-0.0032, lon-0.004
		all[carSign] = map[string]any{"latitude": lat - 0.0022, "longitude": lon - 0.0052}
		at := func(i int) [2]float64 { return [2]float64{lat + 0.0012, lon - 0.0055 + 0.00012*float64(i)} }
		all["Church Street"]["path"] = [][2]float64{at(0), at(carSpaces - 1)}
		for i := range carSpaces {
			all[carSpace(i)] = map[string]any{"latitude": at(i)[0], "longitude": at(i)[1]}
		}
	}
	return all
}
