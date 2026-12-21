package engine

import (
	"errors"
	"math"
	"sort"
	"time"
)

// FlowDetect adds anomaly detection to a flow. Each window's result is
// compared with a baseline of earlier results, and two more streams are
// written next to the output: <output>.score (how unusual, in robust
// standard deviations) and <output>.anomaly (1 or 0). Alarm rules can then
// watch either one.
type FlowDetect struct {
	// Method is "mad" (median and median absolute deviation; default,
	// shrugs off past spikes) or "zscore" (mean and standard deviation).
	Method string `json:"method,omitempty"`
	// Baseline is how many earlier windows to compare with. Default 24, or
	// 14 when seasonal.
	Baseline int `json:"baseline,omitempty"`
	// Seasonal compares with the same window on earlier days ("daily") or
	// weeks ("weekly") instead of the windows just before, so a busy Monday
	// morning is judged against other Monday mornings.
	Seasonal string `json:"seasonal,omitempty"`
	// Threshold is the score that counts as an anomaly. Default 3.5 for
	// mad, 3 for zscore.
	Threshold float64 `json:"threshold,omitempty"`
}

// minBaseline is how many earlier values are needed before scoring.
const minBaseline = 5

// scoreCap bounds the score when the baseline does not vary at all.
const scoreCap = 99

func (d *FlowDetect) validate(window time.Duration, output string) error {
	switch d.Method {
	case "":
		d.Method = "mad"
	case "mad", "zscore":
	default:
		return errors.New(`detect.method must be "mad" or "zscore"`)
	}
	switch d.Seasonal {
	case "":
	case "daily", "weekly":
		if window > d.period(window) {
			return errors.New("seasonal detection needs a window no longer than the season")
		}
	default:
		return errors.New(`detect.seasonal must be "daily" or "weekly"`)
	}
	if d.Baseline == 0 {
		d.Baseline = 24
		if d.Seasonal != "" {
			d.Baseline = 14
		}
	}
	if d.Baseline < minBaseline || d.Baseline > 1000 {
		return errors.New("detect.baseline must be between 5 and 1000 windows")
	}
	if d.Threshold == 0 {
		d.Threshold = 3.5
		if d.Method == "zscore" {
			d.Threshold = 3
		}
	}
	if d.Threshold < 0.5 || d.Threshold > 50 {
		return errors.New("detect.threshold must be between 0.5 and 50")
	}
	if len(output)+len(".anomaly") > 64 {
		return errors.New("output stream name is too long to add .score and .anomaly")
	}
	return nil
}

// period is the spacing between baseline windows.
func (d *FlowDetect) period(window time.Duration) time.Duration {
	switch d.Seasonal {
	case "daily":
		return 24 * time.Hour
	case "weekly":
		return 7 * 24 * time.Hour
	}
	return window
}

// span is how far back the baseline reaches.
func (d *FlowDetect) span(window time.Duration) time.Duration {
	return time.Duration(d.Baseline) * d.period(window)
}

// Score rates v against earlier values. ok is false while the baseline has
// fewer than five values.
func (d *FlowDetect) Score(v float64, baseline []float64) (score float64, ok bool) {
	if len(baseline) < minBaseline {
		return 0, false
	}
	var center, spread float64
	if d.Method == "zscore" {
		center, spread = meanStd(baseline)
	} else {
		center = median(baseline)
		dev := make([]float64, len(baseline))
		for i, b := range baseline {
			dev[i] = math.Abs(b - center)
		}
		// 1.4826 scales the MAD to a standard deviation for normal data.
		spread = 1.4826 * median(dev)
		if spread == 0 {
			_, spread = meanStd(baseline) // mostly constant with a few outliers
		}
	}
	diff := v - center
	switch {
	case spread > 0:
		score = diff / spread
	case diff == 0:
		score = 0
	default:
		score = math.Copysign(scoreCap, diff) // a flat line that moved
	}
	return math.Max(-scoreCap, math.Min(scoreCap, score)), true
}

// IsAnomaly reports whether a score passes the threshold either way.
func (d *FlowDetect) IsAnomaly(score float64) bool { return math.Abs(score) >= d.Threshold }

func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func meanStd(xs []float64) (mean, std float64) {
	for _, x := range xs {
		mean += x
	}
	mean /= float64(len(xs))
	for _, x := range xs {
		std += (x - mean) * (x - mean)
	}
	return mean, math.Sqrt(std / float64(len(xs)))
}

// history holds one target's earlier results by window start, loaded from
// the output stream and extended as windows are computed.
type history map[int64]float64

// baseline collects the values at t - k*period for k = 1..Baseline.
func (h history) baseline(d *FlowDetect, window time.Duration, t time.Time) []float64 {
	p := d.period(window)
	out := make([]float64, 0, d.Baseline)
	for k := 1; k <= d.Baseline; k++ {
		if v, ok := h[t.Add(-time.Duration(k)*p).UnixNano()]; ok {
			out = append(out, v)
		}
	}
	return out
}
