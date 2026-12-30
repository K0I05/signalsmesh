package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

func TestTower(t *testing.T) {
	zone, _ := time.LoadLocation("America/Halifax")
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, zone)
	p := newTower(now, zone)
	ids := map[string]string{"Outside temperature": "Outside temperature"}
	got := p.at(now)
	for _, x := range towerThings {
		ids[x.name] = x.name
		if x.device != (got[x.name] != nil) {
			t.Error("no readings for", x.name)
		}
	}
	raw, _ := json.Marshal(towerSetup(ids, "America/Halifax")["building"])
	s, err := building.ParseSetup(raw)
	if err != nil {
		t.Fatal(err)
	}
	tenants := p.tenants(ids)
	points := []building.Point{s.Equipment[0].Point, s.Meters[0].Point, s.Meters[1].Point}
	for i := range tenants {
		if err := tenants[i].Check(); err != nil {
			t.Error(err)
		}
		for _, o := range tenants[:i] {
			if err := tenants[i].Clash(o); err != nil {
				t.Error(err)
			}
		}
		points = append(points, tenants[i].Meters[0].Point)
	}
	for _, x := range points {
		if got[x.Device][x.Stream] == nil {
			t.Error("no readings for", x)
		}
	}
	// The meters of the tenants are behind the one of the tower.
	a, b := p.counts.at(now.AddDate(0, 0, -7)), p.counts.at(now)
	n, sum := len(towerMeters), 0.0
	for i := range n {
		sum += b[i] - a[i]
	}
	if whole := b[n] - a[n]; sum < whole*0.5 || sum > whole*0.9 {
		t.Error(sum, whole)
	}
}
