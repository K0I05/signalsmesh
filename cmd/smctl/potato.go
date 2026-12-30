package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
)

// The potato field of the simulated farm, which gets its water through a
// valve.
var potatoField = farmField{"Potato field", "potato", "", 0.5, [][2]float64{{480, -70}, {650, -80}, {660, 70}, {490, 80}}}

const (
	potatoValve, potatoMeter, potatoProbe = "Potato valve", "Potato water meter", "Potato soil probe"

	potatoRate = 8.0 // mm/h
	potatoUse  = 80.0
	potatoAge  = 70 // days since they were planted
	potatoPast = 21 // days that are counted
)

// Rain by night of farmNights: mm on the day after it.
var farmRain = map[int]float64{8: 14, 3: 6}

const rainFrom, rainFor = 6.0, 5.0 // hours after the coldest one

func (w farmWeather) since(t time.Time) (n int, h float64) {
	n = int(math.Floor(float64(t.Sub(w.low)) / float64(farmDay)))
	return n, t.Sub(w.low.Add(time.Duration(n) * farmDay)).Hours()
}

// falls is the rain in mm/h, and shines the sun in W/m2.
func (w farmWeather) falls(t time.Time) float64 {
	n, h := w.since(t)
	if h < rainFrom || h >= rainFrom+rainFor {
		return 0
	}
	return farmRain[((-n)%len(farmNights)+len(farmNights))%len(farmNights)] / rainFor
}

func (w farmWeather) shines(t time.Time) float64 {
	n, h := w.since(t)
	if h < 0.5 || h > 14.5 {
		return 0
	}
	sun := 700 * math.Sin(math.Pi*(h-0.5)/14)
	if farmRain[((-n)%len(farmNights)+len(farmNights))%len(farmNights)] > 0 {
		sun *= 0.4
	}
	return sun
}

// lastHour is the rain of the hour before t in mm.
func (w farmWeather) lastHour(t time.Time) float64 {
	sum := 0.0
	for m := 1; m <= 60; m++ {
		sum += w.falls(t.Add(-time.Duration(m)*time.Minute)) / 60
	}
	return sum
}

// day adds up a day of this weather as the server would.
func (w farmWeather) day(from time.Time) farm.Day {
	low, high, dew, wind, sun, rain := math.Inf(1), math.Inf(-1), 0.0, 0.0, 0.0, 0.0
	const n = 144
	for i := range n {
		t := from.Add(time.Duration(i) * 10 * time.Minute)
		a, d, v, _ := w.at(t)
		low, high = min(low, a), max(high, a)
		dew, wind = dew+d/n, wind+v/n
		sun, rain = sun+w.shines(t)*600/1e6, rain+w.falls(t)/6
	}
	return farm.Day{Day: from.Format(time.DateOnly), Low: &low, High: &high, Hours: 24, Seen: &farm.Air{Dew: &dew, Wind: &wind, Sun: &sun, Rain: &rain}}
}

// potatoes keeps the water in the soil of the field, and its valve.
type potatoes struct {
	setup  farm.Water
	short  float64 // mm
	limit  float64
	holds  float64
	root   float64
	use    float64 // of the crop in a day, mm
	total  float64 // m3 that the meter has counted
	flow   float64 // m3/h while the valve is open
	opened bool
	until  time.Time
	last   time.Time
}

func potatoSetup(now time.Time) farm.Water {
	day := func(ago int) string { return now.AddDate(0, 0, -ago).Format(time.DateOnly) }
	return farm.Water{Enabled: true, Start: day(potatoAge), Full: day(potatoPast), Soil: "loam", Rain: "precipitation_1h", RainKind: farm.RainHour, Sun: "solar_radiation",
		ProbeStream: "soil_moisture", Rate: potatoRate, Use: potatoUse, Most: 360, Order: "water", Param: "seconds", Unit: "s", Pump: "River pump", Counts: "water_total", In: "m3"}
}

// byHand is what the farmer wrote down for a day, in mm.
type byHand struct {
	Rain  *float64 `json:"rain,omitempty"`
	Water *float64 `json:"water,omitempty"`
}

// grow plays the days before now. The farmer watered whenever it was due, and
// it is due again tonight. given is that water by day.
func grow(w farmWeather, lat float64, now time.Time) (p potatoes, given map[string]byHand, moisture map[string]float64) {
	var days []farm.Day
	y, m, d := now.Date()
	for i := -potatoPast; i <= 7; i++ {
		days = append(days, w.day(time.Date(y, m, d+i, 0, 0, 0, 0, now.Location())))
	}
	today := now.Format(time.DateOnly)
	for i := range days {
		if days[i].Day >= today {
			a := *days[i].Seen
			a.Low, a.High = days[i].Low, days[i].High
			days[i] = farm.Day{Day: days[i].Day, Ahead: &a}
		}
	}
	setup := potatoSetup(now)
	// Which past leads to a field that is due depends on the season: how much
	// the farmer gave each time, and how much of the rain their gauge caught.
	var best []farm.WaterDay
	play := func(gauge, gave, short float64) bool {
		setup.Short = short
		mine, hand := append([]farm.Day(nil), days...), map[string]byHand{}
		for i := 0; mine[i].Day < today; i++ {
			var h byHand
			if rain := *mine[i].Seen.Rain; rain > 0 && gauge < 1 {
				h.Rain = new(math.Round(rain * gauge))
				mine[i].Hand = h.Rain
			}
			list, _ := setup.Count(mine[:i+1], "potato", lat, today, true)
			// The evening before it would have run dry.
			if x := list[i]; x.Short+x.Kc*x.ETo > x.Limit && i < potatoPast-1 {
				h.Water = new(math.Round(gave * x.Short / (potatoUse / 100)))
				mine[i].Water = h.Water
			}
			if h != (byHand{}) {
				hand[mine[i].Day] = h
			}
		}
		list, _ := setup.Count(mine, "potato", lat, today, true)
		dry, _ := setup.Count(mine, "potato", lat, today, false)
		due := setup.Advise(list, dry, today).Need == farm.Tonight
		if best == nil || due {
			best, given, p.setup = list, hand, setup
		}
		return due
	}
	func() {
		for _, gauge := range []float64{1, 0.3, 0} {
			for _, gave := range []float64{1, 0.8, 0.6, 0.4} {
				for short := 0.0; short <= 24; short += 3 {
					if play(gauge, gave, short) {
						return
					}
				}
			}
		}
	}()
	_, full := setup.Ground()
	moisture = map[string]float64{}
	for _, x := range best {
		moisture[x.Day] = full - x.Short/(10*x.Root)
		if x.Day == today {
			p.short, p.limit, p.holds, p.root, p.use = x.Short, x.Limit, x.Holds, x.Root, x.Used
		}
	}
	for _, v := range given {
		if v.Water != nil {
			p.total += *v.Water * p.each(lat)
		}
	}
	p.flow = potatoRate * p.each(lat)
	p.total = math.Round(p.total + 1200)
	return p, given, moisture
}

// each is how many m3 one mm is on the field.
func (p potatoes) each(lat float64) float64 { return 10 * farm.Hectares(potatoField.area(lat, 0)) }

// open is the command: water for so many seconds from now on, and not
// longer. 0 closes the valve.
func (p *potatoes) open(name string, params json.RawMessage, now time.Time) error {
	var in struct{ Seconds *float64 }
	if err := json.Unmarshal(params, &in); err != nil || name != p.setup.Order || in.Seconds == nil || *in.Seconds < 0 || *in.Seconds > 86400 {
		return fmt.Errorf("it only knows water with seconds, up to 86400")
	}
	p.run(now)
	p.until = now.Add(time.Duration(*in.Seconds) * time.Second)
	p.opened = *in.Seconds > 0
	return nil
}

// run plays the field up to t.
func (p *potatoes) run(t time.Time) {
	if p.last.IsZero() {
		p.last = t
	}
	hours := t.Sub(p.last).Hours()
	p.short += p.use / 24 * hours
	if p.opened {
		wet := max(0, minTime(t, p.until).Sub(p.last).Hours())
		p.total += p.flow * wet * 0.98 // a little is lost on the way
		p.short -= potatoRate * potatoUse / 100 * wet
		p.opened = t.Before(p.until)
	}
	p.short = min(max(p.short, 0), p.holds)
	p.last = t
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *potatoes) says() (valve, meter, probe map[string]any) {
	round := func(v, by float64) float64 { return math.Round(v*by) / by }
	open, flow, left := 0.0, 0.0, 0.0
	if p.opened {
		open, flow, left = 1, p.flow*0.98, p.until.Sub(p.last).Seconds()
	}
	_, full := p.setup.Ground()
	return map[string]any{"open": open, "seconds_left": math.Round(left)}, map[string]any{"water_total": round(p.total, 100), "flow": round(flow, 10)},
		map[string]any{"soil_moisture": round(full-p.short/(10*p.root), 10)}
}

// potatoFarm sets the potato field up, and returns what to do with every
// reading.
func potatoFarm(c *client, send sender, ws, station string, mine map[string]string, w farmWeather, lat, lon float64, now time.Time, zone string, stdout io.Writer) (func(t time.Time, readings bool) error, error) {
	p, given, moisture := grow(w, lat, now)
	ids, auth := map[string]string{}, map[string]string{}
	for _, d := range [][2]string{{potatoValve, "irrigation-valve"}, {potatoMeter, "irrigation-meter"}, {potatoProbe, "soil-probe"}} {
		if ids[d[0]] = mine[d[0]]; ids[d[0]] != "" {
			var got struct{ Token string }
			if err := send("POST", "/api/v1/devices/"+ids[d[0]]+"/token", "", struct{}{}, &got); err != nil {
				return nil, fmt.Errorf("%s: %w", d[0], err)
			}
			auth[d[0]] = "Device " + got.Token
			continue
		}
		var made struct {
			Device struct{ ID string }
			Token  string
		}
		if err := send("POST", "/api/v1/devices", "", map[string]any{"workspaceId": ws, "name": d[0], "labels": map[string]string{"kind": d[1], "farm": "simulated"}}, &made); err != nil {
			return nil, fmt.Errorf("%s: %w", d[0], err)
		}
		ids[d[0]], auth[d[0]] = made.Device.ID, "Device "+made.Token
	}
	if mine[potatoField.name] == "" {
		var past []any
		for day, v := range moisture {
			if t, err := time.ParseInLocation(time.DateOnly, day, now.Location()); err == nil && t.Add(23*time.Hour).Before(now) {
				past = append(past, map[string]any{"ts": t.Add(23 * time.Hour).UnixMilli(), "values": map[string]any{"soil_moisture": math.Round(v*10) / 10}})
			}
		}
		if err := send("POST", "/api/v1/ingest", auth[potatoProbe], past, nil); err != nil {
			return nil, fmt.Errorf("%s: %w", potatoProbe, err)
		}
		var asset struct{ ID string }
		if err := send("POST", "/api/v1/assets", "", map[string]any{"workspaceId": ws, "name": potatoField.name, "labels": map[string]string{"kind": "field", "farm": "simulated"}}, &asset); err != nil {
			return nil, fmt.Errorf("%s: %w", potatoField.name, err)
		}
		p.setup.Valve, p.setup.Meter, p.setup.Probe = ids[potatoValve], ids[potatoMeter], ids[potatoProbe]
		set := map[string]any{"enabled": true, "crop": potatoField.crop, "station": station, "low": potatoField.low, "weather": "own", "tz": zone, "water": p.setup}
		if err := send("PUT", "/api/v1/resources/"+asset.ID+"/attributes/server", "", map[string]any{"field": set, "area": potatoField.area(lat, lon)}, nil); err != nil {
			return nil, fmt.Errorf("%s: %w", potatoField.name, err)
		}
		for day, v := range given {
			if err := send("PUT", "/api/v1/fields/"+asset.ID+"/water-days/"+day, "", v, nil); err != nil {
				return nil, fmt.Errorf("%s: %w", potatoField.name, err)
			}
		}
	} else {
		// It goes on from where an earlier run ended.
		for _, x := range []struct {
			device, stream string
			take           func(float64)
		}{{potatoMeter, "water_total", func(v float64) { p.total = v }}, {potatoProbe, "soil_moisture", func(v float64) { _, full := p.setup.Ground(); p.short = min(p.holds, max(0, (full-v)*10*p.root)) }}} {
			var got struct {
				Streams map[string]struct{ Value any }
			}
			if err := c.getJSON("/api/v1/devices/"+ids[x.device]+"/latest", &got); err != nil {
				return nil, fmt.Errorf("%s: %w", x.device, err)
			}
			if v, ok := got.Streams[x.stream].Value.(float64); ok {
				x.take(v)
			}
		}
	}
	return func(t time.Time, readings bool) error {
		b, err := c.call("GET", "/api/v1/device/commands", auth[potatoValve], nil, "")
		if err != nil {
			return err
		}
		var got struct {
			Items []struct {
				ID, Name string
				Params   json.RawMessage
			}
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return err
		}
		for _, x := range got.Items {
			answer := map[string]any{"ok": true}
			if err := p.open(x.Name, x.Params, t); err != nil {
				answer = map[string]any{"ok": false, "error": err.Error()}
			} else if p.opened {
				fmt.Fprintf(stdout, "%s: open until %s\n", potatoValve, p.until.Format("15:04:05"))
			} else {
				fmt.Fprintf(stdout, "%s: closed\n", potatoValve)
			}
			if err := send("POST", "/api/v1/device/commands/"+x.ID, auth[potatoValve], answer, nil); err != nil {
				return err
			}
		}
		if n := w.falls(t); n > 0 && !p.last.IsZero() {
			p.short -= n * t.Sub(p.last).Hours()
		}
		was := p.opened
		p.run(t)
		if !readings && len(got.Items) == 0 && was == p.opened {
			return nil
		}
		valve, meter, probe := p.says()
		for name, v := range map[string]map[string]any{potatoValve: valve, potatoMeter: meter, potatoProbe: probe} {
			if err := send("POST", "/api/v1/ingest", auth[name], map[string]any{"ts": t.UnixMilli(), "values": v}, nil); err != nil {
				return err
			}
		}
		return nil
	}, nil
}

type sender func(method, path, auth string, in, out any) error
