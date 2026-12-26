package elmssim

import (
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

func at(t *testing.T, cfg Config, start time.Time) (*Controller, func(string) *Controller) {
	t.Helper()
	now := start
	cfg.Clock = func() time.Time { return now }
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, func(clock string) *Controller {
		h, err := time.Parse("15:04:05", clock)
		if err != nil {
			t.Fatal(err)
		}
		next := time.Date(now.Year(), now.Month(), now.Day(), h.Hour(), h.Minute(), h.Second(), 0, time.UTC)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		now = next
		c.update()
		return c
	}
}

func set(t *testing.T, c *Controller, name string, n int) {
	t.Helper()
	for _, o := range c.tree {
		if o.Name == name {
			if code := o.Check(n); code != 0 {
				t.Fatalf("%s = %d: %v", name, n, code)
			}
			o.Set(n)
			c.update()
			return
		}
	}
	t.Fatalf("no object %s", name)
}

func level(t *testing.T, c *Controller, n int, want float64) {
	t.Helper()
	if got := c.luminaires[n-1].level; got != want {
		t.Errorf("%s: light %d is at %v %%, want %v", c.now().Format("15:04:05"), n, got, want)
	}
}

func TestNight(t *testing.T) {
	c, until := at(t, Config{}, time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC))
	level(t, c, 1, 0)
	level(t, until("17:29:59"), 1, 0)
	level(t, until("17:31:00"), 1, 100)
	level(t, until("23:01:00"), 1, 60)
	level(t, until("05:01:00"), 1, 100)
	level(t, until("07:31:00"), 1, 0)
	if c.luminaires[0].total == 0 || c.circuits[0].energyForever <= 1.9e6 {
		t.Error("a night cost nothing")
	}
}

// Transitory overrides end with the next event, timed ones by the clock,
// permanent ones not at all.
func TestOverrides(t *testing.T) {
	c, until := at(t, Config{}, time.Date(2026, 3, 18, 20, 0, 0, 0, time.UTC))
	level(t, c, 1, 100)
	set(t, c, "zoneSwitchMode.1", transitoryOff)
	set(t, c, "luminaireSwitchMode.2", permanentOff)
	set(t, c, "luminaireSwitchModeTime.3", 600)
	set(t, c, "luminaireSwitchMode.3", timedOn)
	until("20:05:00")
	level(t, c, 1, 0)
	level(t, c, 2, 0)
	level(t, c, 3, 100)
	set(t, c, "luminaireSwitchMode.3", permanentOff)
	set(t, c, "luminaireSwitchMode.3", timedOn)
	level(t, until("20:10:00"), 3, 100)
	level(t, until("20:16:00"), 3, 0) // as it was
	until("23:01:00")
	level(t, c, 1, 60)
	level(t, c, 2, 0)
}

func TestPhotocell(t *testing.T) {
	c, until := at(t, Config{}, time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC))
	c.lux = 5
	until("12:00:05")
	level(t, c, 20, 0) // a passing shadow
	until("12:01:00")
	level(t, until("12:02:00"), 20, 100)
	level(t, c, 1, 0)
	c.lux = 5000
	until("12:03:00")
	level(t, until("12:04:00"), 20, 0)
	c.noSensor = true
	until("12:05:00")
	level(t, until("12:06:00"), 20, 100)
}

func TestSodiumWarmsUp(t *testing.T) {
	c, until := at(t, Config{Version: "2", Lamp: "hps"}, time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC))
	set(t, c, "luminaireDimLevel.20", 50)
	set(t, c, "luminaireSwitchMode.20", permanentOn)
	level(t, until("12:01:00"), 20, 100)
	level(t, until("12:05:00"), 20, 50)
}

func TestActions(t *testing.T) {
	c, _ := at(t, Config{}, time.Date(2026, 3, 18, 20, 0, 0, 0, time.UTC))
	if err := c.Act(simagent.Action{Do: "main"}); err != nil {
		t.Fatal(err)
	}
	c.skip += time.Minute
	c.update()
	level(t, c, 1, 0)
	for _, a := range []simagent.Action{{Do: "fault", Index: 99, Text: "lamp"}, {Do: "fault", Index: 1, Text: "moth"}, {Do: "trip", Index: 9}, {Do: "skip", Value: 9999}, {Do: "dance"}} {
		if c.Act(a) == nil {
			t.Errorf("did %+v", a)
		}
	}
	for _, cfg := range []Config{{Version: "4"}, {Lamp: "gas"}, {Luminaires: 1}, {Version: "draft", Luminaires: 300}} {
		if _, err := New(cfg); err == nil {
			t.Errorf("made %+v", cfg)
		}
	}
}
