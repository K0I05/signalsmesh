package engine

import (
	"testing"
	"time"
)

func TestThinKeepsSpikes(t *testing.T) {
	at := time.Unix(0, 0).UTC()
	var in []Sample
	for i := range 10_000 {
		in = append(in, Sample{TS: at.Add(time.Duration(i) * time.Second), Num: 1, IsN: true})
	}
	in[4321].Num, in[7000].Num = 99, -5
	in = append(in, Sample{TS: at.Add(time.Hour * 9), Txt: "off"})
	pts, texts := thin(in, 400)
	lo, hi := 0.0, 0.0
	for i, p := range pts {
		lo, hi = min(lo, p.Value), max(hi, p.Value)
		if i > 0 && !p.TS.After(pts[i-1].TS) {
			t.Fatal("points out of order")
		}
	}
	if len(pts) > 400 || lo != -5 || hi != 99 || len(texts) != 1 || texts[0] != "off" {
		t.Fatalf("%d points from %v to %v, texts %v", len(pts), lo, hi, texts)
	}
}
