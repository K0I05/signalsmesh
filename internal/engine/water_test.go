package engine

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

// summer has a station measure warm days without a cloud.
func (f *fieldFixture) summer(id string, from, to time.Time, more func(at time.Time, v map[string]any)) {
	f.t.Helper()
	var all []store.ResourceValues
	for at := from; !at.After(to); at = at.Add(30 * time.Minute) {
		h := at.Sub(at.Truncate(24*time.Hour)).Hours() - 4 // sunrise at 9 UTC, noon at 16
		v := map[string]any{"temperature": spring(at, 13, 27), "humidity": 70.0, "wind_speed": 2.0, "solar_radiation": max(0, 850*math.Sin((h-5)*math.Pi/14))}
		if more != nil {
			more(at, v)
		}
		all = append(all, store.ResourceValues{ResourceID: id, TS: at, Values: v})
	}
	if err := f.db.WriteMany(f.ctx, all); err != nil {
		f.t.Fatal(err)
	}
}

func TestFieldWater(t *testing.T) {
	f := newFields(t, "field_water")
	f.now = time.Date(2026, 7, 14, 12, 5, 0, 0, time.UTC)
	f.service.At = func(_, _ float64, at time.Time) roadcast.Weather {
		sun, sky := 260.0, 330.0
		w := roadcast.Weather{Time: at, Air: spring(at, 12, 25), Dew: 11, Wind: 3, Cloud: 0.3, Solar: &sun, Longwave: &sky}
		if at.After(time.Date(2026, 7, 17, 3, 0, 0, 0, time.UTC)) && at.Before(time.Date(2026, 7, 18, 3, 0, 0, 0, time.UTC)) {
			w.Precip = 0.5
		}
		return w
	}
	station, probe := f.device("Station", nil), f.device("Probe", nil)
	total := 100.0
	f.summer(station, f.now.AddDate(0, 0, -9), f.now, func(at time.Time, v map[string]any) {
		if at.Day() == 9 && at.Hour() >= 10 && at.Hour() < 15 { // 5 mm in ten steps
			total += 0.5
		}
		if at.Day() == 11 && at.Hour() == 3 && at.Minute() == 0 {
			total = 0 // someone emptied it
		}
		v["rain_total"] = total
	})
	f.write(probe, "vwc", f.now.Add(-time.Hour), 14)
	id := f.field("Potatoes", `{"enabled": true, "crop": "potato", "station": "`+station+`", "tz": "America/Halifax", "water": {"enabled": true, "start": "2026-05-10", "full": "2026-07-06",
		"soil": "sandy-loam", "rate": 6, "use": 80, "windAt": 2, "probe": "`+probe+`", "probeStream": "vwc"}}`)
	dry := f.field("No station", `{"enabled": true, "crop": "carrot", "tz": "America/Halifax", "water": {"enabled": true, "start": "2026-07-14", "soil": "sand", "short": 10}}`)
	f.run()
	f.now = f.now.Add(time.Hour)
	f.run()

	x := f.read(id)
	if x.Water == nil || x.Water.Need != farm.Overdue || x.Water.Give < 20 || x.Water.Until < "2026-07-20" {
		t.Fatalf("%+v %s", x.Water, x.Problem)
	}
	s, _ := farm.ParseSetup(x.Setup)
	days, missing, a, err := FieldWater(f.ctx, f.db, id, s, 45.1, f.now)
	if err != nil || missing != 0 || days[0].Day != "2026-07-06" || *a != *x.Water {
		t.Fatal(err, missing, days, a)
	}
	by := map[string]farm.WaterDay{}
	for _, d := range days {
		by[d.Day] = d
	}
	if d := by["2026-07-09"]; d.Rain != 5 || d.From != farm.FromStation || d.NoGauge || d.ETo < 4 || d.ETo > 8 {
		t.Errorf("%+v", d)
	}
	if d := by["2026-07-11"]; d.Rain != 0 {
		t.Errorf("the counter began again: %+v", d)
	}
	if d := by["2026-07-14"]; !d.Probe || d.Soil < 30 || d.From != farm.FromForecast {
		t.Errorf("%+v", d)
	}
	if d := by["2026-07-17"]; !d.Ahead || math.Abs(d.Rain-12) > 1.5 {
		t.Errorf("%+v", d)
	}
	if f.stream(id, "water.need") != 3.0 || f.stream(id, "water.need_name") != "overdue" || f.stream(id, "water.short") == nil {
		t.Error(f.stream(id, "water.need"))
	}
	if x := f.read(dry); x.Water == nil || x.Water.Short <= 10 || x.Water.Minutes != 0 {
		t.Errorf("%+v", x.Water)
	}

	// Water that someone enters by hand counts at once.
	give := 60.0
	if err := f.db.SetFieldDay(f.ctx, id, "2026-07-13", nil, &give); err != nil {
		t.Fatal(err)
	}
	f.run()
	if x := f.read(id); x.Water.Need >= farm.Tonight || f.stream(id, "water.need").(float64) >= 2 {
		t.Errorf("%+v", x.Water)
	}
	n := f.service.Requests.Load()
	f.run()
	if f.service.Requests.Load() != n {
		t.Error("asked again within minutes")
	}
	// Switched off, the need goes.
	f.set(id, map[string]string{farm.SetupKey: `{"enabled": true, "crop": "potato", "station": "` + station + `", "tz": "America/Halifax"}`})
	f.run()
	if x := f.read(id); x.Water != nil || f.stream(id, "water.need") != 0.0 {
		t.Errorf("%+v", x.Water)
	}
}

func TestRainDays(t *testing.T) {
	f := newFields(t, "rain_days")
	id := f.device("Gauge", nil)
	from := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	for i, v := range []float64{1, 2, 0, 3} {
		f.write(id, "mm", from.Add(time.Duration(i)*20*time.Minute+time.Minute), v)
	}
	f.write(id, "mm", from.Add(3*time.Hour), 4)
	// In the first hour the gauge said 1, 2, 0 and 3 (the last at 01:01), and 4 at 03:00.
	for kind, want := range map[string]float64{farm.RainAmount: 10, farm.RainTotal: 1 + 0 + 3 + 1, farm.RainHour: 2 + 3 + 4, farm.RainRate: 1 + 3 + 4} {
		got, err := f.db.RainDays(f.ctx, id, "mm", kind, "UTC", from, from.Add(24*time.Hour))
		if err != nil || math.Abs(got["2026-07-10"]-want) > 0.01 {
			t.Errorf("%s: %v, not %g: %v", kind, got, want, err)
		}
	}
}

// waterField is a hectare or so with a valve and a meter. Commands live by
// the clock of the database, so this runs in the present.
func (f *fieldFixture) waterField(name, pump string) (id, valve, meter string) {
	f.t.Helper()
	valve, meter = f.device(name+" valve", nil), f.device(name+" meter", nil)
	id = f.field(name, fmt.Sprintf(`{"enabled": true, "crop": "potato", "tz": "America/Halifax", "water": {"enabled": true, "start": %q, "rate": 6, "use": 80, "valve": %q, "pump": %q, "meter": %q, "counts": "total"}}`,
		f.now.AddDate(0, 0, -60).Format(time.DateOnly), valve, pump, meter))
	return id, valve, meter
}

func (f *fieldFixture) order(field, valve, pump string, at time.Time, minutes int) store.Watering {
	f.t.Helper()
	w, err := f.db.OrderWatering(f.ctx, store.Watering{FieldID: field, Valve: valve, Pump: pump, StartsAt: at, Seconds: minutes * 60, MM: float64(minutes) / 10, CreatedName: "Alex"})
	if err != nil {
		f.t.Fatal(err)
	}
	return w
}

func (f *fieldFixture) waterings() {
	f.t.Helper()
	if err := f.eng.runWaterings(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fieldFixture) watering(w store.Watering, status, note string) store.Watering {
	f.t.Helper()
	got, err := f.db.WateringOf(f.ctx, w.FieldID, w.ID)
	if err != nil || got.Status != status || !strings.Contains(got.Note, note) {
		f.t.Fatalf("%s, not %s %q: %+v %v", got.Status, status, note, got, err)
	}
	return got
}

// take has a valve fetch its orders and answer them.
func (f *fieldFixture) take(valve string, answer, ok bool) []store.Command {
	f.t.Helper()
	list, err := f.db.TakeCommands(f.ctx, valve, time.Minute)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, c := range list {
		if !answer {
			continue
		}
		why := ""
		if !ok {
			why = "low pressure"
		}
		if _, err := f.db.FinishCommand(f.ctx, valve, c.ID, ok, nil, why); err != nil {
			f.t.Fatal(err)
		}
	}
	return list
}

func TestWaterings(t *testing.T) {
	f := newFields(t, "waterings")
	f.now = time.Now().UTC()
	ha := 0.0
	{
		area, _ := farm.ParseArea([]byte(`[[45.10, -64.50], [45.10, -64.49], [45.11, -64.49], [45.11, -64.50]]`))
		ha = farm.Hectares(area)
	}
	a, valveA, meterA := f.waterField("A", "north")
	b, valveB, _ := f.waterField("B", "north")
	f.write(meterA, "total", f.now.Add(-time.Minute), 5000)

	first := f.order(a, valveA, "north", f.now, 60)
	second := f.order(b, valveB, "north", f.now, 30)
	if _, err := f.db.OrderWatering(f.ctx, store.Watering{FieldID: a, Valve: valveA, StartsAt: f.now, Seconds: 60, MM: 1}); err != store.ErrConflict {
		t.Error("two orders at once:", err)
	}
	f.waterings()
	f.watering(first, store.WaterSent, "")
	f.watering(second, store.WaterPlanned, "") // it waits for the pump
	c := f.take(valveA, true, true)
	if len(c) != 1 || c[0].Name != "water" || string(c[0].Params) != `{"seconds": 3600}` || !strings.Contains(c[0].Reason, "Alex") {
		t.Fatalf("%+v", c)
	}
	f.waterings()
	f.watering(first, store.WaterRunning, "")
	f.now = f.now.Add(61 * time.Minute)
	f.waterings()
	f.watering(first, store.WaterRunning, "") // the meter has yet to tell
	f.write(meterA, "total", f.now, 5000+6*10*ha)
	f.waterings()
	if w := f.watering(first, store.WaterDone, ""); !w.Metered || math.Abs(*w.Got-6) > 0.01 || w.Note != "" {
		t.Errorf("%+v", w)
	}
	if v := f.stream(a, "water.given"); v != 6.0 {
		t.Error(v)
	}
	// It counts on the day that it ran.
	if m, err := f.db.Watered(f.ctx, a, "America/Halifax", f.now.AddDate(0, 0, -3).Format(time.DateOnly)); err != nil || len(m) != 1 {
		t.Error(m, err)
	}
	// Now it is the turn of the next one, which was not late: it had to wait.
	f.waterings()
	f.watering(second, store.WaterSent, "")
	f.take(valveB, true, false)
	f.waterings()
	f.watering(second, store.WaterFailed, "low pressure")
	if v := f.stream(b, "water.problem"); v != 1.0 {
		t.Error(v)
	}

	// A meter that counts nothing.
	third := f.order(a, valveA, "north", f.now, 10)
	f.waterings()
	f.take(valveA, true, true)
	f.waterings()
	f.now = f.now.Add(12 * time.Minute)
	f.write(meterA, "total", f.now, 5000+6*10*ha)
	f.waterings()
	f.watering(third, store.WaterFailed, "next to nothing")

	// One that is stopped on the way.
	fourth := f.order(a, valveA, "north", f.now, 100)
	f.waterings()
	f.take(valveA, true, true)
	f.waterings()
	f.now = f.now.Add(50 * time.Minute)
	w, err := f.eng.StopWatering(f.ctx, f.watering(fourth, store.WaterRunning, ""), "", "Sam")
	if err != nil || w.Seconds < 2990 || w.Seconds > 3010 {
		t.Fatal(err, w)
	}
	if c := f.take(valveA, true, true); len(c) != 1 || string(c[0].Params) != `{"seconds": 0}` {
		t.Fatalf("%+v", c)
	}
	f.now = f.now.Add(time.Minute)
	f.write(meterA, "total", f.now, 5000+(6+5)*10*ha)
	f.waterings()
	if w := f.watering(fourth, store.WaterDone, ""); w.StoppedName != "Sam" || math.Abs(*w.Got-5) > 0.01 || w.Note != "" {
		t.Errorf("%+v", w)
	}

	// A valve that does not say that it closed.
	fifth := f.order(a, valveA, "north", f.now, 100)
	f.waterings()
	f.take(valveA, true, true)
	f.waterings()
	if _, err := f.eng.StopWatering(f.ctx, f.watering(fifth, store.WaterRunning, ""), "", "Sam"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(WaterWait + time.Minute)
	f.waterings()
	f.watering(fifth, store.WaterFailed, "did not confirm")

	// Before it reached the valve, nothing has to be closed.
	sixth := f.order(a, valveA, "north", f.now, 100)
	f.take(valveA, false, false) // the one from before
	f.waterings()
	if _, err := f.eng.StopWatering(f.ctx, f.watering(sixth, store.WaterSent, ""), "", "Sam"); err != nil {
		t.Fatal(err)
	}
	f.watering(sixth, store.WaterCancelled, "")
}

func TestWateringsMissed(t *testing.T) {
	f := newFields(t, "waterings_missed")
	f.now = time.Now().UTC()
	a, valve, _ := f.waterField("A", "")
	late := f.order(a, valve, "", f.now.Add(-time.Hour), 60)
	f.waterings()
	f.watering(late, store.WaterMissed, "not running")
	if c := f.take(valve, false, false); len(c) != 0 {
		t.Fatal(c)
	}
	// Settings that changed meanwhile.
	other := f.order(a, "00000000-0000-0000-0000-000000000001", "", f.now, 60)
	f.waterings()
	f.watering(other, store.WaterFailed, "settings")
	// One that nobody fetches.
	gone := f.order(a, valve, "", f.now, 60)
	f.waterings()
	if _, err := f.db.ExpireCommands(f.ctx); err != nil {
		t.Fatal(err)
	}
	w := f.watering(gone, store.WaterSent, "")
	if _, err := f.db.CancelCommand(f.ctx, *w.CommandID); err != nil {
		t.Fatal(err)
	}
	f.waterings()
	f.watering(gone, store.WaterFailed, "online")
}

// A forecast of one's own that covers the rest of today stays, though the
// public one has the whole day.
func TestWaterKeepsItsSource(t *testing.T) {
	f := newFields(t, "water_source")
	f.now = time.Date(2026, 7, 14, 15, 5, 0, 0, time.UTC)
	f.service.At = func(_, _ float64, at time.Time) roadcast.Weather {
		sun, sky := 260.0, 330.0
		return roadcast.Weather{Time: at, Air: spring(at, 12, 25), Dew: 11, Wind: 3, Solar: &sun, Longwave: &sky, Precip: 1}
	}
	id := f.field("Potatoes", `{"enabled": true, "crop": "potato", "weather": "own", "tz": "America/Halifax", "water": {"enabled": true, "start": "2026-07-01", "full": "2026-07-14"}}`)
	var hours []roadcast.Weather
	for at := f.now.Truncate(time.Hour); len(hours) < 100; at = at.Add(time.Hour) {
		hours = append(hours, roadcast.Weather{Time: at, Air: spring(at, 12, 25), Dew: 11, Wind: 3})
	}
	if err := f.db.SetForecastPoint(f.ctx, store.ForecastPoint{Source: roadcast.Own, Cell: id, Due: f.now, Issued: &f.now, Weather: hours}, false); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.run()
		s, _ := farm.ParseSetup(f.read(id).Setup)
		days, _, _, err := FieldWater(f.ctx, f.db, id, s, 45.1, f.now)
		if err != nil || len(days) < 4 || days[0].Rain != 0 || days[1].Rain != 0 {
			t.Fatal(err, days)
		}
		f.now = f.now.Add(time.Hour)
	}
}
