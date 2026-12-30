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

	"github.com/K0I05/signalsmesh/internal/farm"
)

// farmWeather is made-up spring weather: warm days and clear, calm nights,
// the coldest of which is the next one.
type farmWeather struct {
	low time.Time // when the coldest night is at its coldest
	min float64   // and how cold it gets, °C
}

// How much warmer the nights before were, going back, and over again.
var farmNights = []float64{0, 2.4, 4.1, 1.3, 6.2, 7.5, 5.1, 3.2, 8.4, 9.1, 6.6, 4.8}

const farmDay = 24 * time.Hour

// night returns the low and the dew point of a night, 0 being the coldest.
func (w farmWeather) night(n int) (low, dew float64) {
	i := ((-n)%len(farmNights) + len(farmNights)) % len(farmNights)
	low = w.min + farmNights[i]
	return low, low - 2.5
}

func (w farmWeather) at(t time.Time) (air, dew, wind, cloud float64) {
	n := int(math.Floor(float64(t.Sub(w.low)) / float64(farmDay)))
	h := t.Sub(w.low.Add(time.Duration(n) * farmDay)).Hours() // since the last low
	before, d0 := w.night(n)
	after, d1 := w.night(n + 1)
	high := (before+after)/2 + 13
	const up = 10.0 // hours from the coldest to the warmest
	day := 0.0      // 0 at night to 1 in the afternoon
	if h < up {
		day = (1 - math.Cos(math.Pi*h/up)) / 2
		air = before + (high-before)*day
	} else {
		// It cools fast at first and slowly towards the morning.
		x := (h - up) / (24 - up)
		day = (1 + math.Cos(math.Pi*math.Pow(x, 0.75))) / 2
		air = after + (high-after)*day
	}
	return air, d0 + (d1-d0)*h/24, 0.6 + 3*day, 0.05 + 0.3*day
}

// farmField is a field of the simulated farm, with its corners in metres east
// and north of the station.
type farmField struct {
	name, crop, stage string
	low               float64
	corners           [][2]float64
}

var farmFields = []farmField{
	{"North block", "apple", "full-bloom", 1.5, [][2]float64{{-420, 90}, {-60, 130}, {-40, 420}, {-400, 390}}},
	{"River field", "strawberry", "bloom", 2.5, [][2]float64{{60, -380}, {430, -420}, {460, -130}, {90, -90}}},
	{"Hill vineyard", "grape", "", 0, [][2]float64{{70, 110}, {360, 100}, {380, 400}, {90, 430}}},
	{"Home field", "corn", "", 0.5, [][2]float64{{-440, -400}, {-50, -380}, {-60, -70}, {-430, -60}}},
}

// cmdFarmSim sets up a small farm and plays its weather station.
func cmdFarmSim(c *client, args []string, stdout io.Writer) error {
	fs := newFlags("farm-sim")
	at := fs.String("at", "", "where the weather station is: latitude,longitude")
	zone := fs.String("tz", "America/Halifax", "time zone of the farm")
	lowIn := fs.Duration("low-in", 0, "time until the coldest moment (0: the next 5 in the morning)")
	low := fs.Float64("low", -0.5, "how cold the station gets then, °C")
	days := fs.Int("days", 30, "days of weather to send first, up to 120")
	every := fs.Duration("every", time.Minute, "time between readings")
	count := fs.Int("count", 0, "stop after this many readings (0: run until Ctrl-C)")
	slug, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	a, b, _ := strings.Cut(*at, ",")
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if slug == "" || err1 != nil || err2 != nil || math.Abs(lat) > 80 || math.Abs(lon) > 179 {
		return errors.New("farm-sim needs a workspace slug and --at latitude,longitude")
	}
	loc, err := time.LoadLocation(*zone)
	if err != nil {
		return err
	}
	if *days < 1 || *days > 120 || *lowIn < 0 || *lowIn > farmDay || *every < time.Second || *low < -20 || *low > 10 {
		return errors.New("--days is 1 to 120, --low-in 0 to 24h, --every 1s or more and --low -20 to 10")
	}
	now := time.Now()
	w := farmWeather{low: now.Add(*lowIn), min: *low}
	if *lowIn == 0 {
		l := now.In(loc)
		w.low = time.Date(l.Year(), l.Month(), l.Day(), 5, 0, 0, 0, loc)
		if !w.low.After(now) {
			w.low = w.low.AddDate(0, 0, 1)
		}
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
	// The farm of an earlier run is used again.
	var have struct {
		Items []struct{ ID, Name, OwnerWorkspace string }
	}
	mine := map[string]string{}
	for _, list := range []string{"/api/v1/devices?label=farm%3Dsimulated", "/api/v1/assets?label=farm%3Dsimulated"} {
		have.Items = nil
		if err := c.getJSON(list, &have); err != nil {
			return err
		}
		for _, x := range have.Items {
			if x.OwnerWorkspace == ws {
				mine[x.Name] = x.ID
			}
		}
	}
	var station struct{ ID, Token string }
	const stationName = "Farm weather station"
	if id := mine[stationName]; id != "" {
		station.ID = id
		err = send("POST", "/api/v1/devices/"+id+"/token", "", struct{}{}, &station)
		station.ID = id
	} else {
		var made struct {
			Device struct{ ID string }
			Token  string
		}
		err = send("POST", "/api/v1/devices", "", map[string]any{"workspaceId": ws, "name": stationName, "labels": map[string]string{"kind": "field-station", "farm": "simulated"}}, &made)
		station.ID, station.Token = made.Device.ID, made.Token
	}
	if err != nil {
		return fmt.Errorf("the station: %w", err)
	}
	if station.ID == "" || station.Token == "" {
		return errors.New("the server gave no token for the station")
	}
	auth := "Device " + station.Token
	if err := send("PUT", "/api/v1/resources/"+station.ID+"/attributes/server", "", map[string]any{"latitude": lat, "longitude": lon}, nil); err != nil {
		return err
	}

	reading := func(t time.Time) map[string]any {
		air, dew, wind, _ := w.at(t)
		round := func(v float64) float64 { return math.Round(v*10) / 10 }
		return map[string]any{"ts": t.UnixMilli(), "values": map[string]any{"temperature": round(air), "humidity": round(farm.Humidity(air, dew)), "wind_speed": round(wind),
			"precipitation_1h": round(w.lastHour(t)), "solar_radiation": math.Round(w.shines(t))}}
	}
	var batch []any
	start := now.AddDate(0, 0, -*days).Truncate(10 * time.Minute)
	if len(mine) > 0 {
		start = now.Add(-2 * farmDay).Truncate(10 * time.Minute) // the rest is there
	}
	if len(mine) > 0 && mine[potatoField.name] == "" {
		// A farm from before it had one: its station gets the rain and the sun of then.
		for t := now.AddDate(0, 0, -*days).Truncate(10 * time.Minute); t.Before(start); t = t.Add(10 * time.Minute) {
			x := reading(t)
			for _, k := range []string{"temperature", "humidity", "wind_speed"} {
				delete(x["values"].(map[string]any), k)
			}
			if batch = append(batch, x); len(batch) == 500 {
				if err := send("POST", "/api/v1/ingest", auth, batch, nil); err != nil {
					return fmt.Errorf("the weather so far: %w", err)
				}
				batch = nil
			}
		}
	}
	for t := start; t.Before(now); t = t.Add(10 * time.Minute) {
		batch = append(batch, reading(t))
		if len(batch) >= 500 || !t.Add(10*time.Minute).Before(now) {
			if err := send("POST", "/api/v1/ingest", auth, batch, nil); err != nil {
				return fmt.Errorf("the weather so far: %w", err)
			}
			batch = nil
		}
	}
	// The forecast sees the night a little too warm, as forecasts often do.
	forecast := func(now time.Time) error {
		hours := []any{}
		for t := now.Truncate(time.Hour).Add(-farmDay); t.Before(now.Add(9 * farmDay)); t = t.Add(time.Hour) {
			air, dew, wind, cloud := w.at(t)
			hours = append(hours, map[string]any{"time": t.UTC(), "air": air + 0.8, "dew": dew, "wind": wind, "cloud": cloud * 100, "precip": w.falls(t.Add(30 * time.Minute))})
		}
		return send("PUT", "/api/v1/devices/"+station.ID+"/weather-forecast", "", map[string]any{"name": "Simulated farm", "hours": hours}, nil)
	}
	if err := forecast(now); err != nil {
		return fmt.Errorf("the forecast: %w", err)
	}

	since := now.In(loc).AddDate(0, 0, 1-*days).Format(time.DateOnly)
	for _, f := range farmFields {
		if mine[f.name] != "" {
			continue // as it was set up since
		}
		var asset struct{ ID string }
		if err := send("POST", "/api/v1/assets", "", map[string]any{"workspaceId": ws, "name": f.name, "labels": map[string]string{"kind": "field", "farm": "simulated"}}, &asset); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		set := map[string]any{"enabled": true, "crop": f.crop, "stage": f.pick(), "stageOn": now.In(loc).Format(time.DateOnly), "station": station.ID, "low": f.low, "weather": "own", "tz": *zone, "since": since}
		if err := send("PUT", "/api/v1/resources/"+asset.ID+"/attributes/server", "", map[string]any{"field": set, "area": f.area(lat, lon)}, nil); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
	}
	water, err := potatoFarm(c, send, ws, station.ID, mine, w, lat, lon, now.In(loc), *zone, stdout)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "The farm is set up: open Fields in %s.\nThe coldest moment comes at %s, with %.1f C at the station and less in the low spots.\nThe potato field needs water tonight. Order it, and its valve opens.\n", c.cfg.Server, w.low.In(loc).Format("Mon 15:04"), *low)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	tick := time.NewTicker(*every)
	defer tick.Stop()
	last := now
	fast := time.NewTicker(min(*every, 5*time.Second)) // so that the valve answers soon
	defer fast.Stop()
	for n := 1; ; n++ {
		t := time.Now()
		if err := send("POST", "/api/v1/ingest", auth, reading(t), nil); err != nil {
			fmt.Fprintln(stdout, "not sent:", err) // the server may be back soon
		}
		if err := water(t, true); err != nil {
			fmt.Fprintln(stdout, "the potato field:", err)
		}
		if t.Sub(last) >= time.Hour {
			if err := forecast(t); err != nil {
				fmt.Fprintln(stdout, "forecast not sent:", err)
			} else {
				last = t
			}
		}
		if *count > 0 && n >= *count {
			return nil
		}
		for wait := true; wait; {
			select {
			case <-ctx.Done():
				return nil
			case <-fast.C:
				_ = water(time.Now(), false) // it says so with the next readings
			case <-tick.C:
				wait = false
			}
		}
	}
}

// pick returns the growth stage of the field, by default the first of its
// crop that frost harms.
func (f farmField) pick() string {
	for _, c := range farm.Crops {
		if c.ID != f.crop {
			continue
		}
		for _, s := range c.Stages {
			if f.stage == s.ID || f.stage == "" && s.Some != nil {
				return s.ID
			}
		}
	}
	return ""
}

func (f farmField) area(lat, lon float64) [][2]float64 {
	out := make([][2]float64, len(f.corners))
	for i, c := range f.corners {
		out[i] = [2]float64{lat + c[1]/metresPerDegree, lon + c[0]/metresPerDegree/math.Cos(lat*math.Pi/180)}
	}
	return out
}
