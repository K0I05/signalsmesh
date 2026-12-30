package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

const barnName = "Dairy barn 1"

func barnThings() []townThing {
	return []townThing{
		townPlace(barnName, "barn"), townPlace("Milking herd", "herd"),
		townDevice("Barn 1 panel", "barn-power"),
		townDevice("Barn 1 fan 1", "barn-fan"), townDevice("Barn 1 fan 2", "barn-fan"), townDevice("Barn 1 fan 3", "barn-fan"),
		townDevice("Barn 1 air", "barn-climate", "animals", "dairy"),
		townDevice("Barn 1 water", "barn-water"),
	}
}

var barnRelations = [][4]string{
	{barnName, "contains", "Barn 1 panel"}, {barnName, "contains", "Barn 1 fan 1"}, {barnName, "contains", "Barn 1 fan 2"}, {barnName, "contains", "Barn 1 fan 3"},
	{barnName, "contains", "Barn 1 air"}, {barnName, "contains", "Barn 1 water"},
	{"Barn 1 panel", "feeds", "Barn 1 fan 1", "power"}, {"Barn 1 panel", "feeds", "Barn 1 fan 2", "power"}, {"Barn 1 panel", "feeds", "Barn 1 fan 3", "power"},
	{"Barn 1 fan 1", "feeds", barnName, "air"}, {"Barn 1 fan 2", "feeds", barnName, "air"}, {"Barn 1 fan 3", "feeds", barnName, "air"},
	{"Barn 1 air", "measures", barnName}, {"Barn 1 water", "measures", "Milking herd"},
	{barnName, "serves", "Milking herd"},
}

// barnPlay is a hot day in a made-up barn with three fans, of which the
// second stands still for a while although the controller asks for it.
type barnPlay struct{ from, to time.Time }

const barnMinutes = 5.0 // until the air has made two thirds of its way to where it goes

// stuffy says how far the air is on its way to that of a barn with a fan
// less, from 0 to 1.
func (b barnPlay) stuffy(t time.Time) float64 {
	toward := func(until time.Time) float64 { return 1 - math.Exp(-until.Sub(b.from).Minutes()/barnMinutes) }
	switch {
	case t.Before(b.from):
		return 0
	case t.Before(b.to):
		return toward(t)
	}
	return toward(b.to) * math.Exp(-t.Sub(b.to).Minutes()/barnMinutes)
}

// waterTotal is a counter in litres: some 6 m³ a day, most of it in the
// afternoon.
func waterTotal(t time.Time) float64 {
	h := float64(t.Unix()) / 3600
	return 250*(h-495000) - 120*24/(2*math.Pi)*math.Cos(2*math.Pi*(h-13)/24)
}

func (b barnPlay) at(t time.Time) map[string]map[string]any {
	sway := func(minutes, size float64) float64 {
		return size * math.Sin(2*math.Pi*float64(t.Unix())/60/minutes)
	}
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	x := b.stuffy(t)
	// The day has warmed up by the time that the fan stops.
	air := 26.4 - 0.7*min(6, max(0, b.from.Sub(t).Hours()))
	stands := !t.Before(b.from) && t.Before(b.to)
	fan := func(n int) map[string]any {
		if n == 2 && stands {
			return map[string]any{"wanted": 1, "running": 0, "power": 0}
		}
		return map[string]any{"wanted": 1, "running": 1, "power": round(1.5 + 0.1*float64(n%2))}
	}
	power := 9.5 + sway(37, 0.8)
	if stands {
		power -= 1.5
	}
	return map[string]map[string]any{
		"Barn 1 panel": {"voltage": round(120 + sway(53, 1.4)), "power": round(power), "energy": round(9.5 * (float64(t.Unix())/3600 - 495000))},
		"Barn 1 fan 1": fan(1), "Barn 1 fan 2": fan(2), "Barn 1 fan 3": fan(3),
		"Barn 1 air": {"temperature": round(air + 5.6*x + sway(23, 0.1)), "humidity": round(66 + 9*x + sway(41, 0.6)),
			"ammonia": round(6 + 8*x + sway(29, 0.5)), "co2": math.Round(1150 + 1500*x + sway(19, 40))},
		"Barn 1 water": {"water_total": math.Round(waterTotal(t))},
	}
}

// cmdBarnSim sets up a small dairy barn and plays it.
func cmdBarnSim(c *client, args []string, stdout io.Writer) error {
	fs := newFlags("barn-sim")
	at := fs.String("at", "", "where the barn is: latitude,longitude (left out: not on the map)")
	stopIn := fs.Duration("stop-in", 3*time.Minute, "time until a fan stops")
	stopFor := fs.Duration("stop-for", 25*time.Minute, "how long it stands still")
	every := fs.Duration("every", 10*time.Second, "time between readings")
	count := fs.Int("count", 0, "stop after this many readings (0: run until Ctrl-C)")
	slug, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if slug == "" {
		return errors.New("barn-sim needs a workspace slug")
	}
	place, err := parsePlace(*at)
	if err != nil {
		return err
	}
	if *stopIn < 0 || *stopFor < 0 || *every < time.Second {
		return errors.New("--stop-in and --stop-for cannot be negative, and --every is 1s or more")
	}
	now := time.Now()
	play := barnPlay{from: now.Add(*stopIn), to: now.Add(*stopIn + *stopFor)}
	return playPlace(c, slug, stage{mark: "barn", place: barnName, things: barnThings(), relations: barnRelations, play: play.at, history: 6 * time.Hour, step: 5 * time.Minute,
		// The litres of each hour of the days before, which the server would have worked out by now.
		past: map[string]func() []any{"Barn 1 water": func() []any {
			var out []any
			for t := now.Add(-100 * time.Hour).Truncate(time.Hour); t.Add(time.Hour).Before(now); t = t.Add(time.Hour) {
				out = append(out, map[string]any{"ts": t.UnixMilli(), "values": map[string]any{"water_1h": math.Round(waterTotal(t.Add(time.Hour)) - waterTotal(t))}})
			}
			return out
		}},
		say: fmt.Sprintf("The barn is set up: open the dashboard Barns in %s.\nIts alarms come with the starter pack livestock-barn.\nBarn 1 fan 2 stops at %s and runs again at %s.\n",
			c.cfg.Server, play.from.Format("15:04:05"), play.to.Format("15:04:05"))}, place, *every, *count, stdout)
}

// parsePlace reads latitude,longitude; nothing if s is empty.
func parsePlace(s string) (map[string]any, error) {
	if s == "" {
		return nil, nil
	}
	a, b, _ := strings.Cut(s, ",")
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil, errors.New("--at is latitude,longitude")
	}
	return map[string]any{"latitude": lat, "longitude": lon}, nil
}
