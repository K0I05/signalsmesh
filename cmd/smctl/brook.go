package main

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// A brook that gets onto a road in heavy rain, and an underpass that stays
// just dry.
const (
	brookSign  = "Mill Road sign"
	brookHangs = 3.5 // m, the sensor over the bed
	brookRoad  = 2.0
	brookCalm  = 0.55
)

var brookThings = []townThing{
	townDevice("Mill Brook level", "water-level", "site", "mill-road"), townDevice("Mill Brook rain gauge", "rain-gauge", "site", "mill-road"),
	townDevice(brookSign, "message-sign", "site", "mill-road"), townDevice("Station Street level", "water-level", "site", "station-street"),
	{name: "Mill Brook culvert", labels: map[string]string{"kind": "flood-point", "site": "mill-road"}},
	{name: "Mill Road", labels: map[string]string{"kind": "road-segment", "site": "mill-road"}},
	{name: "Station Street underpass", labels: map[string]string{"kind": "flood-point", "site": "station-street"}},
	townPlace("School bus 12", "service"),
}

var brookRelations = [][4]string{
	{"Mill Brook level", "measures", "Mill Brook culvert"}, {"Station Street level", "measures", "Station Street underpass"},
	{"Mill Brook culvert", "serves", "Mill Road"}, {"Mill Road", "serves", "School bus 12"},
}

var brookPast = []string{"Mill Brook level", "Mill Brook rain gauge", "Station Street level"}

type storm struct {
	from time.Time
	peak float64 // of the brook, m
}

type brookPlay struct {
	storms []storm // the one that is played first
	sign   simSign
}

func newBrook(now, from time.Time) *brookPlay {
	b := &brookPlay{storms: []storm{{from, 2.4}}}
	for _, x := range []struct{ days, peak float64 }{{8.3, 1.72}, {22.6, 2.18}, {40.1, 1.61}, {76.8, 2.55}} {
		b.storms = append(b.storms, storm{now.Add(-time.Duration(x.days * 24 * float64(time.Hour))), x.peak})
	}
	return b
}

// swell is how far the water is on its way from calm to the peak of a storm,
// minutes after its rain began.
func swell(m float64) float64 {
	switch {
	case m < 10:
		return 0
	case m < 70:
		return (1 - math.Cos((m-10)/60*math.Pi)) / 2
	}
	return math.Exp(-(m - 70) / 75)
}

func (b *brookPlay) height(t time.Time) (h, rain float64) {
	h = brookCalm
	for _, s := range b.storms {
		m := t.Sub(s.from).Minutes()
		h = max(h, brookCalm+(s.peak-brookCalm)*swell(m))
		if m > 0 && m < 80 {
			rain += 13 * s.peak * math.Sin(m/80*math.Pi)
		}
	}
	return h, rain
}

// step is the time between readings long ago: short in and before a storm.
func (b *brookPlay) step(name string, t time.Time) time.Duration {
	if slices.Contains(brookPast, name) {
		for _, s := range b.storms {
			if m := t.Sub(s.from); m > -12*time.Hour && m < 8*time.Hour {
				return 5 * time.Minute
			}
		}
	}
	return 30 * time.Minute
}

func (b *brookPlay) at(t time.Time) map[string]map[string]any {
	h, rain := b.height(t)
	wave := 0.006 * math.Sin(float64(t.Unix())/47)
	round := func(v float64, p float64) float64 { return math.Round(v*p) / p }
	return map[string]map[string]any{
		"Mill Brook level":      {"distance": round((brookHangs-h-wave)*100, 10), "battery": 91},
		"Mill Brook rain gauge": {"rain_rate": round(rain, 10), "battery": 88},
		"Station Street level":  {"level": round(0.08+(h-brookCalm)*0.16+wave/3, 1000), "battery": 95},
		brookSign:               b.sign.at(t),
	}
}

// simSign is a message sign.
type simSign struct {
	shown string
	until time.Time
}

func (b *simSign) at(t time.Time) map[string]any {
	if !t.Before(b.until) {
		return map[string]any{"message": "", "minutes_left": 0.0}
	}
	return map[string]any{"message": b.shown, "minutes_left": math.Ceil(b.until.Sub(t).Minutes())}
}

// show puts a message on the sign, or takes it down.
func (b *simSign) show(stream string, value json.RawMessage, t time.Time) error {
	var m struct {
		Text    string
		Minutes float64
	}
	if stream != "message" {
		return errors.New("the sign only takes a message")
	}
	if json.Unmarshal(value, &m) != nil && json.Unmarshal(value, &m.Text) != nil {
		return errors.New("this is no message")
	}
	if m.Minutes <= 0 {
		m.Minutes = 60
	}
	b.shown, b.until = strings.TrimSpace(m.Text), t.Add(time.Duration(m.Minutes*float64(time.Minute)))
	if b.shown == "" {
		b.until = time.Time{}
	}
	return nil
}

// brookSetups are the settings of the places, on the map near the arena if
// that is.
func brookSetups(ids map[string]string, place map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{
		"Mill Brook culvert": {"flood": map[string]any{"enabled": true, "device": ids["Mill Brook level"], "stream": "distance", "reads": "distance", "unit": "cm",
			"zero": brookHangs, "road": brookRoad, "watch": 1.5, "lead": 30, "rain": map[string]any{"device": ids["Mill Brook rain gauge"], "stream": "rain_rate", "counts": "rate"}}},
		"Station Street underpass": {"flood": map[string]any{"enabled": true, "device": ids["Station Street level"], "stream": "level", "unit": "m", "road": 0.6, "watch": 0.45, "lead": 30}},
	}
	lat, ok1 := place["latitude"].(float64)
	lon, ok2 := place["longitude"].(float64)
	if ok1 && ok2 {
		at := func(name string, north, east float64) {
			if out[name] == nil {
				out[name] = map[string]any{}
			}
			out[name]["latitude"], out[name]["longitude"] = lat+north, lon+east
		}
		at("Mill Brook culvert", 0.012, 0.018)
		at("Station Street underpass", -0.006, 0.009)
		at(brookSign, 0.0105, 0.011)
		out["Mill Road"] = map[string]any{"path": [][2]float64{{lat + 0.009, lon + 0.006}, {lat + 0.0105, lon + 0.011}, {lat + 0.012, lon + 0.018}, {lat + 0.0125, lon + 0.025}}}
	}
	return out
}
