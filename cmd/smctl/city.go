package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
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

// cmdCitySim sets up a small town, which is an ice arena so far, and plays it.
func cmdCitySim(c *client, args []string, stdout io.Writer) error {
	fs := newFlags("city-sim")
	at := fs.String("at", "", "where the arena is: latitude,longitude (left out: not on the map)")
	stopIn := fs.Duration("stop-in", 3*time.Minute, "time until the brine pump stops")
	stopFor := fs.Duration("stop-for", 20*time.Minute, "how long it stands still")
	every := fs.Duration("every", 10*time.Second, "time between readings")
	count := fs.Int("count", 0, "stop after this many readings (0: run until Ctrl-C)")
	slug, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if slug == "" {
		return errors.New("city-sim needs a workspace slug")
	}
	var place map[string]any
	if *at != "" {
		a, b, _ := strings.Cut(*at, ",")
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
		if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			return errors.New("--at is latitude,longitude")
		}
		place = map[string]any{"latitude": lat, "longitude": lon}
	}
	if *stopIn < 0 || *stopFor < 0 || *every < time.Second {
		return errors.New("--stop-in and --stop-for cannot be negative, and --every is 1s or more")
	}
	ws, err := c.workspaceID(slug)
	if err != nil {
		return err
	}
	send := func(method, path, auth string, in, out any) error {
		body, err := json.Marshal(in)
		if err != nil {
			return err
		}
		b, err := c.call(method, path, auth, bytes.NewReader(body), "application/json")
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	// The town of an earlier run is used again.
	ids := map[string]string{}
	for _, list := range []string{"/api/v1/devices?label=town%3Dsimulated", "/api/v1/assets?label=town%3Dsimulated"} {
		var have struct {
			Items []struct{ ID, Name, OwnerWorkspace string }
		}
		if err := c.getJSON(list, &have); err != nil {
			return err
		}
		for _, x := range have.Items {
			if x.OwnerWorkspace == ws {
				ids[x.Name] = x.ID
			}
		}
	}
	fresh := len(ids) == 0
	tokens := map[string]string{}
	for _, t := range arenaThings {
		t.labels["town"] = "simulated"
		in := map[string]any{"workspaceId": ws, "name": t.name, "labels": t.labels}
		switch id := ids[t.name]; {
		case t.device && id != "":
			var got struct{ Token string }
			if err = send("POST", "/api/v1/devices/"+id+"/token", "", struct{}{}, &got); err == nil {
				tokens[t.name] = got.Token
			}
		case t.device:
			var made struct {
				Device struct{ ID string }
				Token  string
			}
			err = send("POST", "/api/v1/devices", "", in, &made)
			ids[t.name], tokens[t.name] = made.Device.ID, made.Token
		case id == "":
			var made struct{ ID string }
			err = send("POST", "/api/v1/assets", "", in, &made)
			ids[t.name] = made.ID
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	if place != nil {
		if err := send("PUT", "/api/v1/resources/"+ids["Lakeside Arena"]+"/attributes/server", "", place, nil); err != nil {
			return err
		}
	}
	if fresh { // later runs leave them as they were set up since
		for _, r := range arenaRelations {
			if err := send("POST", "/api/v1/relations", "", map[string]any{"from": ids[r[0]], "kind": r[1], "to": ids[r[2]], "medium": r[3]}, nil); err != nil {
				return fmt.Errorf("%s %s %s: %w", r[0], r[1], r[2], err)
			}
		}
	}

	now := time.Now()
	play := arenaPlay{from: now.Add(*stopIn), to: now.Add(*stopIn + *stopFor)}
	sample := func(name string, t time.Time) map[string]any {
		return map[string]any{"ts": t.UnixMilli(), "values": play.at(t)[name]}
	}
	for name, token := range tokens {
		var batch []any
		for t := now.Add(-6 * time.Hour).Truncate(5 * time.Minute); t.Before(now); t = t.Add(5 * time.Minute) {
			batch = append(batch, sample(name, t))
		}
		if err := send("POST", "/api/v1/ingest", "Device "+token, batch, nil); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	fmt.Fprintf(stdout, "The arena is set up: open Relationships in %s.\nIts alarms come with the starter pack ice-arena.\nThe brine pump stops at %s and runs again at %s.\n",
		c.cfg.Server, play.from.Format("15:04:05"), play.to.Format("15:04:05"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for n := 1; ; n++ {
		t := time.Now()
		for name, token := range tokens {
			if err := send("POST", "/api/v1/ingest", "Device "+token, sample(name, t), nil); err != nil {
				fmt.Fprintln(stdout, "not sent:", err) // the server may be back soon
				break
			}
		}
		if *count > 0 && n >= *count {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
