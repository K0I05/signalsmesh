package engine

import (
	"math"
	"testing"
	"time"
)

func TestScore(t *testing.T) {
	d := &FlowDetect{}
	if err := d.validate(time.Hour, "kwh"); err != nil || d.Method != "mad" || d.Baseline != 24 || d.Threshold != 3.5 {
		t.Fatalf("defaults: %+v %v", d, err)
	}
	base := []float64{10, 11, 9, 10, 10.5, 9.5, 10, 200} // one old spike
	if s, ok := d.Score(10.2, base); !ok || math.Abs(s) > 1 {
		t.Errorf("normal value scored %v", s)
	}
	if s, _ := d.Score(20, base); !d.IsAnomaly(s) {
		t.Errorf("20 should be an anomaly despite the old spike, score %v", s)
	}
	if _, ok := d.Score(10, base[:4]); ok {
		t.Error("scored with too short a baseline")
	}
	flat := []float64{5, 5, 5, 5, 5, 5}
	if s, _ := d.Score(5, flat); s != 0 {
		t.Errorf("flat and unchanged: %v", s)
	}
	if s, _ := d.Score(6, flat); s != scoreCap {
		t.Errorf("flat line that moved: %v", s)
	}
	z := &FlowDetect{Method: "zscore"}
	z.validate(time.Hour, "kwh")
	if s, _ := z.Score(13, []float64{9, 11, 9, 11, 9, 11}); math.Abs(s-3) > 1e-9 {
		t.Errorf("zscore = %v", s)
	}
	for _, bad := range []FlowDetect{{Method: "magic"}, {Seasonal: "hourly"}, {Baseline: 3}, {Threshold: 100}} {
		b := bad
		if err := b.validate(time.Hour, "kwh"); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	w := FlowDetect{Seasonal: "daily"}
	if err := w.validate(48*time.Hour, "kwh"); err == nil {
		t.Error("seasonal window longer than a day accepted")
	}
}

// A per-device hourly flow with detection: a steady day, then a spike.
func TestFlowAnomalyDetection(t *testing.T) {
	f := newFixture(t, "engine_detect")
	dev := f.device("meter", nil)
	start := f.now.Add(-30 * time.Hour).Truncate(time.Hour)
	for h := 0; h < 30; h++ {
		v := 10.0 + float64(h%3)*0.5 // 10, 10.5, 11, ...
		if h == 28 {
			v = 40
		}
		ts := start.Add(time.Duration(h) * time.Hour)
		f.write(dev, "power", ts.Add(10*time.Minute), v)
		f.write(dev, "power", ts.Add(40*time.Minute), v)
	}
	fl := f.flow("power anomalies", map[string]any{
		"source":    map[string]any{"deviceId": dev, "stream": "power"},
		"aggregate": map[string]any{"fn": "avg", "window": "1h"},
		"output":    map[string]any{"stream": "power_1h"},
		"detect":    map[string]any{"baseline": 12},
	}, start)
	f.run(fl.ID)
	score, anomaly := f.points(dev, "power_1h.score"), f.points(dev, "power_1h.anomaly")
	if _, ok := score[start.Add(4*time.Hour)]; ok {
		t.Error("scored before five earlier windows existed")
	}
	spike := start.Add(28 * time.Hour)
	if anomaly[spike] != 1 || score[spike] < 3.5 {
		t.Errorf("spike not flagged: score %v anomaly %v", score[spike], anomaly[spike])
	}
	if normal := start.Add(20 * time.Hour); anomaly[normal] != 0 {
		t.Errorf("normal hour flagged: score %v", score[normal])
	}
	// The hour after the spike is judged against a baseline that includes
	// it, but the median keeps it normal.
	if after := start.Add(29 * time.Hour); anomaly[after] != 0 {
		t.Errorf("hour after spike flagged: %v", score[after])
	}

	// A second run (as the engine does every few seconds) reads the
	// baseline back from storage and gets the same answer for the spike.
	f.db.SetFlowProgress(f.ctx, fl.ID, &spike, f.now, "")
	f.run(fl.ID)
	if again := f.points(dev, "power_1h.score"); again[spike] != score[spike] {
		t.Errorf("rerun changed the score: %v -> %v", score[spike], again[spike])
	}
}

// A daily 9 o'clock peak is normal when compared with earlier days, but a
// peak at 3 in the morning is not.
func TestFlowSeasonalDetection(t *testing.T) {
	f := newFixture(t, "engine_seasonal")
	dev := f.device("store", nil)
	f.now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	start := f.now.Add(-7 * 24 * time.Hour).Truncate(24 * time.Hour)
	for ts := start; ts.Before(f.now.Add(-2 * time.Hour)); ts = ts.Add(time.Hour) {
		v := 10.0 + float64(ts.Day()%2)
		if ts.Hour() == 9 {
			v = 50 + float64(ts.Day()%3)
		}
		if ts.Equal(time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)) {
			v = 50
		}
		f.write(dev, "visitors", ts.Add(5*time.Minute), v)
	}
	fl := f.flow("seasonal", map[string]any{
		"source":    map[string]any{"deviceId": dev, "stream": "visitors"},
		"aggregate": map[string]any{"fn": "sum", "window": "1h"},
		"output":    map[string]any{"stream": "visitors_1h"},
		"detect":    map[string]any{"seasonal": "daily", "baseline": 6},
	}, start)
	f.run(fl.ID)
	an := f.points(dev, "visitors_1h.anomaly")
	if v, ok := an[time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)]; !ok || v != 0 {
		t.Errorf("the usual 9 o'clock peak: %v %v", v, ok)
	}
	if v := an[time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)]; v != 1 {
		t.Errorf("a 3 o'clock peak should be flagged: %v", v)
	}
}
