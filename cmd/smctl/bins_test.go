package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/waste"
)

func TestBins(t *testing.T) {
	zone, err := time.LoadLocation("America/Halifax")
	if err != nil {
		t.Fatal(err)
	}
	p := &binsPlay{zone: zone}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, zone)
	for name, set := range p.setups(map[string]any{"latitude": 44.6, "longitude": -63.5}, "America/Halifax") {
		if set["waste"] == nil {
			continue
		}
		raw, _ := json.Marshal(set["waste"])
		if _, err := waste.ParseSetup(raw); err != nil {
			t.Error(name, err)
		}
	}
	early, late := 0, 0
	for _, b := range townBins {
		x := &waste.Bin{}
		var list []waste.Reading
		for at := now.AddDate(0, 0, -56); at.Before(now); at = at.Add(time.Hour) {
			list = append(list, waste.Reading{Time: at, Fill: p.fill(b, at)})
		}
		got := x.Follow(list)
		if len(got) < 13 || len(got) > 14 {
			t.Error(b.name, len(got)) // every fourth day
		}
		for _, e := range got {
			if e.Before < 50 {
				early++
			}
			if e.Before >= waste.Brim {
				late++
			}
		}
		if pace, ok := x.Pace(); !ok || pace < b.pace*0.7 || pace > b.pace*1.35 {
			t.Error(b.name, pace, b.pace)
		}
	}
	if early < 60 || late < 5 {
		t.Error("nothing to learn", early, late)
	}
}
