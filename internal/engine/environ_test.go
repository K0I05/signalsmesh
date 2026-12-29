package engine

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/packs"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

// pack adds the calculations, flows and alarm rules of a starter pack.
func (f *fixture) pack(name string) {
	f.t.Helper()
	bundle, err := packs.Bundle(name)
	if err != nil {
		f.t.Fatal(err)
	}
	type item struct {
		Name string         `json:"name"`
		Spec map[string]any `json:"spec"`
	}
	var b struct {
		Calculations []item `json:"calculations"`
		Flows        []item `json:"flows"`
		AlarmRules   []item `json:"alarmRules"`
	}
	if err := yaml.Unmarshal(bundle, &b); err != nil {
		f.t.Fatal(err)
	}
	for _, c := range b.Calculations {
		spec, _ := json.Marshal(c.Spec)
		f.calc(c.Name, string(spec))
	}
	for _, x := range b.Flows {
		f.flow(x.Name, x.Spec, f.now)
	}
	for _, r := range b.AlarmRules {
		f.packRule(name, r.Name)
	}
}

// runFor moves the clock in steps, sends what each device
// measures, and lets the server do its work.
func (f *fixture) runFor(d, step time.Duration, send map[string]func(time.Time) map[string]any) {
	f.t.Helper()
	for end := f.now.Add(d); f.now.Before(end); {
		f.now = f.now.Add(step)
		for id, values := range send {
			if v := values(f.now); v != nil {
				f.send(id, f.now, v)
			}
		}
		flows, err := f.db.Flows(f.ctx, f.ws)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, x := range flows {
			if x = f.run(x.ID); x.LastError != "" {
				f.t.Fatal(x.Name, x.LastError)
			}
		}
		f.drain()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			f.t.Fatal(err)
		}
	}
	f.noErrors(store.Calculations)
}

func (f *fixture) near(id, stream string, want, tol float64) {
	f.t.Helper()
	if v, ok := f.latest(id, stream).(float64); !ok || math.Abs(v-want) > tol {
		f.t.Errorf("%s is %v, want %v", stream, f.latest(id, stream), want)
	}
}

func (f *fixture) open(id string, want ...string) {
	f.t.Helper()
	as, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, OpenOnly: true, Limit: 100})
	if err != nil {
		f.t.Fatal(err)
	}
	var got []string
	for _, a := range as {
		if a.ResourceID == id {
			got = append(got, a.RuleName)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("open alarms %q, want %q", got, want)
	}
}

func always(v map[string]any) func(time.Time) map[string]any {
	return func(time.Time) map[string]any { return v }
}

func TestAirQualityPack(t *testing.T) {
	f := newFixture(t, "engine_air")
	f.pack("air-quality")
	kind := map[string]string{"kind": "air-quality"}
	full, small, us := f.device("full", kind), f.device("small", kind), f.device("us", map[string]string{"kind": "air-quality", "country": "us"})
	smoke := f.now.Add(9 * time.Hour)
	dust := func(at time.Time) map[string]any {
		if !at.Before(smoke) {
			return map[string]any{"pm25": 95.0}
		}
		return map[string]any{"pm25": 8.0}
	}
	send := map[string]func(time.Time) map[string]any{
		full: always(map[string]any{"pm25": 10.0, "pm10": 20.0, "o3": 40.0, "no2": 20.0, "so2": 2.0, "co": 0.3}), small: dust, us: dust,
	}
	f.runFor(4*time.Hour+20*time.Minute, 10*time.Minute, send)
	f.near(full, "aqhi", 4, 0) // 4.25 of the three together
	f.near(full, "aqi", 53, 0) // 10 µg/m³ of fine particles
	if f.latest(full, "aqi_from") != "fine particles" || f.latest(full, "aqi_o3") != nil || f.latest(full, "aqhi_risk.name") != "moderate" {
		t.Error("air of the full station", f.latest(full, "aqi_from"), f.latest(full, "aqi_o3"), f.latest(full, "aqhi_risk.name"))
	}
	f.near(small, "aqhi", 1, 0)
	f.runFor(4*time.Hour+40*time.Minute, 10*time.Minute, send)
	f.near(full, "aqi_o3", 37, 0) // needs 6 of 8 hours
	f.open(small)

	f.runFor(time.Hour+20*time.Minute, 10*time.Minute, send)
	f.near(small, "aqhi", 10, 0)
	f.near(small, "aqi", 142, 5) // the NowCast is only half way there
	f.open(small, "High health risk from air pollution")
	f.runFor(3*time.Hour, 10*time.Minute, send)
	f.open(us, "Unhealthy air")
	f.open(full)

	f.send(full, f.now.Add(time.Minute), map[string]any{"pm25": 60.0, "pm10": 20.0})
	f.marked(full, "pm25", quality.Suspect, "More fine than coarse particles")
}

func TestWaterQualityPack(t *testing.T) {
	f := newFixture(t, "engine_water")
	f.now = f.now.Truncate(24 * time.Hour)
	f.pack("water-quality")
	kind := map[string]string{"kind": "water-quality"}
	river, probe := f.device("river", kind), f.device("probe", kind)
	n := 0.0
	send := map[string]func(time.Time) map[string]any{
		river: func(time.Time) map[string]any {
			n += 0.0001 // so that nothing is stuck
			return map[string]any{"water_temperature": 20.0 + n, "oxygen": 9.0 + n, "ph": 8.0 + n, "specific_conductance": 250.0 + n, "ammonia": 0.02 + n/100, "nitrate": 1.0 + n, "chloride": 20.0 + n}
		},
		probe: always(map[string]any{"water_temperature": 12.0, "oxygen": 5.0}),
	}
	f.runFor(time.Hour, 10*time.Minute, send)
	f.near(river, "oxygen_percent", 99, 0.2)
	f.near(river, "salinity", 0.12, 0.01)
	f.near(river, "ammonia_free", 0.02*0.0381*1.2159, 0.0001) // a total of 0.499 may hold 0.019
	f.open(river)
	f.open(probe, "Too little oxygen for fish")
	if f.latest(river, "water_index") != nil {
		t.Error("an index from one hour")
	}
	f.runFor(4*24*time.Hour, 2*time.Hour, map[string]func(time.Time) map[string]any{river: send[river]})
	f.near(river, "water_index", 100, 0)
	if f.latest(river, "water_index_rank") != "excellent" {
		t.Error(f.latest(river, "water_index_rank"))
	}
	f.send(river, f.now.Add(time.Minute), map[string]any{"oxygen": 29.0})
	f.marked(river, "oxygen", quality.Suspect, quality.CheckJump, "More oxygen than water can hold")
}

func TestMetOceanPack(t *testing.T) {
	f := newFixture(t, "engine_ocean")
	f.pack("met-ocean")
	kind := map[string]string{"kind": "met-ocean"}
	buoy, gauge := f.device("buoy", kind), f.device("gauge", kind)
	start := f.now
	f.runFor(4*time.Hour+20*time.Minute, 10*time.Minute, map[string]func(time.Time) map[string]any{
		buoy: func(at time.Time) map[string]any {
			return map[string]any{"wind_speed": 20.0, "wind_direction": 300.0, "wind_gust": 26.0, "temperature": -10.0, "water_temperature": 2.0,
				"wave_height": 4.5, "wave_period": 9.0, "pressure": 1000 - 2.5*at.Sub(start).Hours()}
		},
		gauge: always(map[string]any{"water_level": 2.8, "water_level_predicted": 2.1}),
	})
	f.near(buoy, "sea_state", 6, 0)
	f.near(buoy, "wave_steepness", 0.0356, 0.0001)
	f.near(buoy, "wind_10m", 20, 0.001)
	f.near(buoy, "pressure_change_3h", -7.5, 0.1)
	f.near(buoy, "icing", 78.7, 0.1)
	f.near(gauge, "surge", 0.7, 0.0001)
	if f.latest(buoy, "sea_state_name") != "very rough" {
		t.Error(f.latest(buoy, "sea_state_name"))
	}
	f.open(buoy, "Gale at sea", "Very rough sea", "Ice builds up on vessels", "Pressure falls very fast")
	f.open(gauge, "Storm surge")
	f.send(buoy, f.now.Add(time.Minute), map[string]any{"wave_height": 6.0, "wave_period": 4.0})
	f.marked(buoy, "wave_height", quality.Suspect, "Waves are steeper than water allows")

	// A public buoy reports once an hour, and what it says comes 45 minutes late.
	far := f.device("far", kind)
	for i := range 5 {
		f.send(far, f.now.Add(-45*time.Minute), map[string]any{"wind_speed": 18.0, "wind_direction": 90.0, "pressure": 1000 - 2.5*float64(i), "wave_height": 5.0})
		f.runFor(time.Hour, 10*time.Minute, nil)
	}
	f.near(far, "wind_10m", 18, 0.001)
	f.near(far, "pressure_change_3h", -7.5, 0.001)
	f.open(far, "Gale at sea", "Very rough sea", "Pressure falls very fast")
}
