package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

// townThing is a device or asset of the simulated town.
type townThing struct {
	name   string
	device bool
	labels map[string]string
}

func townDevice(name, kind string, more ...string) townThing {
	t := townThing{name: name, device: true, labels: map[string]string{"kind": kind}}
	for i := 0; i+1 < len(more); i += 2 {
		t.labels[more[i]] = more[i+1]
	}
	return t
}

func townPlace(name, kind string) townThing {
	return townThing{name: name, labels: map[string]string{"kind": kind}}
}

// The arena. The temperature of the dressing rooms is left without a
// relationship, so that there is something to suggest.
var arenaThings = []townThing{
	townPlace("Lakeside Arena", "building"), townPlace("Plant room", "room"), townPlace("Rink hall", "room"), townPlace("Dressing rooms", "room"),
	townPlace("Ice pad", "ice"), townPlace("Public skating 19:00", "event"),
	townDevice("Switchboard", "switchboard"), townDevice("Plant controller", "controller"),
	townDevice("Chiller", "chiller", "plant", "refrigeration"), townDevice("Brine pump", "brine-pump", "plant", "refrigeration"),
	townDevice("Air handler", "air-handler"), townDevice("Ice sensor", "ice-sensor"),
	townDevice("Dressing room temperature", "environment", "room", "dressing-rooms"),
}

var arenaRelations = [][4]string{
	{"Lakeside Arena", "contains", "Plant room"}, {"Lakeside Arena", "contains", "Rink hall"}, {"Lakeside Arena", "contains", "Dressing rooms"},
	{"Plant room", "contains", "Switchboard"}, {"Plant room", "contains", "Plant controller"}, {"Plant room", "contains", "Chiller"},
	{"Plant room", "contains", "Brine pump"}, {"Plant room", "contains", "Air handler"},
	{"Rink hall", "contains", "Ice pad"}, {"Rink hall", "contains", "Ice sensor"},
	{"Switchboard", "feeds", "Air handler", "power"}, {"Switchboard", "feeds", "Chiller", "power"}, {"Switchboard", "feeds", "Brine pump", "power"},
	{"Air handler", "feeds", "Dressing rooms", "air"}, {"Chiller", "feeds", "Brine pump", "cooling"}, {"Brine pump", "feeds", "Ice pad", "cooling"},
	{"Plant controller", "controls", "Chiller"},
	{"Ice sensor", "measures", "Ice pad"}, {"Ice pad", "serves", "Public skating 19:00"},
}

// arenaPlay is the made-up arena over time. Its ice warms and freezes many
// times faster than real ice, so that nobody has to wait for it.
type arenaPlay struct{ from, to time.Time } // when the pump stands still

const (
	iceGoal    = -5.5
	icePerMin  = 0.6 // warmer in each minute without brine
	iceMost    = -0.4
	iceBackMin = 6.0 // minutes until the pump has made up for most of it
)

func (a arenaPlay) at(t time.Time) map[string]map[string]any {
	stopped := !t.Before(a.from) && t.Before(a.to)
	ice := iceGoal
	warm := func(until time.Time) float64 { return min(iceGoal+icePerMin*until.Sub(a.from).Minutes(), iceMost) }
	switch {
	case stopped:
		ice = warm(t)
	case !t.Before(a.to):
		ice += (warm(a.to) - iceGoal) * math.Exp(-t.Sub(a.to).Minutes()/iceBackMin)
	}
	sway := func(minutes, size float64) float64 {
		return size * math.Sin(2*math.Pi*float64(t.Unix())/60/minutes)
	}
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	running, flow, pump := 1, 41+sway(17, 0.8), 14.8+sway(17, 0.3)
	if stopped {
		running, flow, pump = 0, 0, 0
	}
	air, chiller := 6.2+sway(45, 0.6), 88+sway(31, 6)
	return map[string]map[string]any{
		"Switchboard":               {"voltage": round(120 + sway(53, 1.4)), "power": round(pump + air + chiller + 21)},
		"Plant controller":          {"running": 1},
		"Chiller":                   {"running": 1, "power": round(chiller), "brine_temperature": round(-9.4 + sway(31, 0.4))},
		"Brine pump":                {"running": running, "power": round(pump), "flow": round(flow)},
		"Air handler":               {"running": 1, "power": round(air), "supply_temperature": round(24 + sway(45, 1))},
		"Ice sensor":                {"ice_temperature": round(ice + sway(23, 0.2))},
		"Dressing room temperature": {"temperature": round(19.5 + sway(60, 0.7))},
	}
}

// cmdCitySim sets up a small town with an ice arena, a town hall, an office
// tower and a brook beside a road, places to park and waste bins, and plays it.
func cmdCitySim(c *client, args []string, stdout io.Writer) error {
	fs := newFlags("city-sim")
	at := fs.String("at", "", "where the arena is: latitude,longitude (left out: not on the map)")
	stopIn := fs.Duration("stop-in", 3*time.Minute, "time until the brine pump stops")
	stopFor := fs.Duration("stop-for", 20*time.Minute, "how long it stands still")
	tz := fs.String("tz", "America/Halifax", "time zone of the town, for its opening hours")
	every := fs.Duration("every", 10*time.Second, "time between readings")
	stormIn := fs.Duration("storm-in", 10*time.Minute, "time until heavy rain begins (-30m: it began half an hour ago)")
	count := fs.Int("count", 0, "stop after this many readings (0: run until Ctrl-C)")
	slug, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if slug == "" {
		return errors.New("city-sim needs a workspace slug")
	}
	place, err := parsePlace(*at)
	if err != nil {
		return err
	}
	if *stopIn < 0 || *stopFor < 0 || *every < time.Second {
		return errors.New("--stop-in and --stop-for cannot be negative, and --every is 1s or more")
	}
	zone, err := time.LoadLocation(*tz)
	if err != nil {
		return errors.New("--tz is a time zone, like America/Halifax")
	}
	now := time.Now()
	hall := newHall(now, zone)
	rooms := newRooms(now, zone)
	tower := newTower(now, zone)
	brook := newBrook(now, now.Add(*stormIn))
	cars, bins := newCars(now, zone), &binsPlay{zone: zone}
	play := arenaPlay{from: now.Add(*stopIn), to: now.Add(*stopIn + *stopFor)}
	return playPlace(c, slug, stage{mark: "town", place: "Lakeside Arena", things: slices.Concat(arenaThings, hallThings, towerThings, brookThings, carThings(), binThings()), relations: slices.Concat(arenaRelations, hallRelations, towerRelations(), brookRelations, carRelations()), history: 6 * time.Hour, step: 5 * time.Minute,
		play: func(t time.Time) map[string]map[string]any {
			all := play.at(t)
			maps.Copy(all, hall.at(t))
			maps.Copy(all, rooms.at(t))
			maps.Copy(all, tower.at(t))
			maps.Copy(all, brook.at(t))
			maps.Copy(all, cars.at(t))
			maps.Copy(all, bins.at(t))
			return all
		},
		old: slices.Concat(hallPast, towerPast, brookPast, carPast(), binPast()), oldDays: 100, oldStep: brook.step, setups: func(ids map[string]string) map[string]map[string]any {
			all := hallSetups(ids, *tz)
			all["Harbour Tower"] = towerSetup(ids, *tz)
			maps.Copy(all, brookSetups(ids, place))
			maps.Copy(all, cars.setups(ids, place, *tz))
			maps.Copy(all, bins.setups(place, *tz))
			return all
		},
		tenants: func(ids map[string]string) map[string][]building.Tenant {
			return map[string][]building.Tenant{"Harbour Tower": tower.tenants(ids)}
		},
		floors: hallFloors, takes: append(slices.Sorted(maps.Keys(hallRooms)), brookSign, carSign), set: func(name, stream string, value json.RawMessage, t time.Time) error {
			switch name {
			case brookSign:
				return brook.sign.show(stream, value, t)
			case carSign:
				return cars.sign.show(stream, value, t)
			}
			var v float64
			if err := json.Unmarshal(value, &v); err != nil {
				return errors.New("it only takes numbers to write")
			}
			return rooms.set(name, stream, v, t)
		},
		say: fmt.Sprintf("The arena, the town hall and the office tower are set up: open Buildings and Relationships in %s.\nTheir alarms come with the starter packs ice-arena, municipal-building and hvac-faults.\nIts rooms are on drawings: ask there for another temperature.\nThe tower has tenants: choose a workspace for one, and its people see their own energy.\nThe brine pump stops at %s and runs again at %s.\nHeavy rain begins at %s, and Mill Brook gets onto Mill Road about 50 minutes later: open Floods. The starter pack is flood-warning.\nChurch Street and the Harbour lot fill up on weekdays: open Parking. The starter pack is parking.\nThe bins on the waterfront fill up: open Waste bins. The starter pack is waste-bins.\n",
			c.cfg.Server, play.from.Format("15:04:05"), play.to.Format("15:04:05"), brook.storms[0].from.Format("15:04:05"))}, place, *every, *count, stdout)
}
