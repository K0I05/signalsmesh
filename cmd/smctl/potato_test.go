package main

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestPotatoes(t *testing.T) {
	zone := time.FixedZone("", -3*3600)
	for _, month := range []time.Month{1, 4, 7, 10} {
		now := time.Date(2026, month, 14, 15, 0, 0, 0, zone)
		w := farmWeather{low: time.Date(2026, month, 15, 5, 0, 0, 0, zone), min: -0.5}
		p, given, moisture := grow(w, 45, now)
		if p.short > p.limit+3 || p.short+2*p.use < p.limit || len(moisture) != potatoPast+8 {
			t.Errorf("month %d: %.1f mm of %.1f missing, %.1f a day, watered %v", month, p.short, p.limit, p.use, given)
		}
		if p.use < 0.8 || p.use > 7 {
			t.Errorf("month %d: they use %.1f mm a day", month, p.use)
		}
	}
	now := time.Date(2026, 7, 14, 15, 0, 0, 0, zone)
	p, _, _ := grow(farmWeather{low: now.Add(14 * time.Hour), min: -0.5}, 45, now)
	p.run(now)
	total, short := p.total, p.short
	order := func(s string) error { return p.open("water", json.RawMessage(s), now) }
	if order(`{}`) == nil || order(`{"seconds":-1}`) == nil || p.open("open", json.RawMessage(`{"seconds":5}`), now) == nil {
		t.Error("it takes anything")
	}
	if err := order(`{"seconds":7200}`); err != nil || !p.opened {
		t.Fatal(err)
	}
	for range 180 { // it closes by itself after two hours
		now = now.Add(time.Minute)
		p.run(now)
	}
	if got, want := p.total-total, 2*p.flow*0.98; p.opened || math.Abs(got-want) > 0.01 {
		t.Errorf("open %v, %.2f m3 of %.2f", p.opened, got, want)
	}
	if got := short - p.short; math.Abs(got-(2*potatoRate*potatoUse/100-p.use/8)) > 0.01 {
		t.Errorf("%.2f mm in the soil", got)
	}
}
