// Package engine runs flows (aggregations over streams) and alarm rules.
package engine

import (
	"math"
	"sort"
	"time"
)

// Sample is one numeric point. Text values are kept for state durations.
type Sample struct {
	TS  time.Time
	Num float64
	Txt string
	IsN bool // Num is valid
	// Suspect: the quality checks found that something may be wrong with it.
	Suspect bool
}

func (s Sample) equals(state any) bool {
	switch v := state.(type) {
	case float64:
		return s.IsN && s.Num == v
	case bool:
		return s.IsN && (s.Num != 0) == v
	case string:
		return !s.IsN && s.Txt == v
	}
	return false
}

// Fn names an aggregation function.
type Fn string

const (
	FnAvg         Fn = "avg"
	FnMin         Fn = "min"
	FnMax         Fn = "max"
	FnSum         Fn = "sum"
	FnCount       Fn = "count"
	FnFirst       Fn = "first"
	FnLast        Fn = "last"
	FnStddev      Fn = "stddev"
	FnDelta       Fn = "delta"         // reset-safe increase of a counter
	FnRate        Fn = "rate"          // delta per second
	FnTWA         Fn = "twa"           // time-weighted average
	FnIntegral    Fn = "integral"      // value × hours, e.g. W to Wh
	FnTimeInState Fn = "time_in_state" // seconds the stream equalled a state
	FnWind        Fn = "wind"          // speed and direction averaged as vectors, see wind.go
)

// Fns lists every supported function.
var Fns = []Fn{FnAvg, FnMin, FnMax, FnSum, FnCount, FnFirst, FnLast, FnStddev, FnDelta, FnRate, FnTWA, FnIntegral, FnTimeInState, FnWind}

// perDevice reports functions that must be computed per device and then
// combined, because pooling points from several devices would be wrong.
func perDevice(fn Fn) bool {
	switch fn {
	case FnDelta, FnRate, FnTWA, FnIntegral, FnTimeInState:
		return true
	}
	return false
}

// combine merges per-device results for a group: averages stay averages,
// everything else adds up (total energy, total run time).
func combine(fn Fn, vals []float64) float64 {
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	if fn == FnTWA {
		return sum / float64(len(vals))
	}
	return sum
}

// Window computes fn over samples in [start, end). samples must be sorted by
// time and lie inside the window; prev is the last sample before start, if
// any, which carries a value into the window for time-based functions and
// gives counters a baseline. ok is false when there is nothing to report.
func Window(fn Fn, samples []Sample, prev *Sample, start, end time.Time, state any) (float64, bool) {
	nums := make([]Sample, 0, len(samples))
	for _, s := range samples {
		if s.IsN {
			nums = append(nums, s)
		}
	}
	switch fn {
	case FnAvg, FnSum, FnMin, FnMax, FnStddev, FnFirst, FnLast:
		if len(nums) == 0 {
			return 0, false
		}
		return pooled(fn, nums), true
	case FnCount:
		if len(samples) == 0 {
			return 0, false
		}
		return float64(len(samples)), true
	case FnDelta, FnRate:
		seq := nums
		if prev != nil && prev.IsN {
			seq = append([]Sample{*prev}, nums...)
		}
		if len(seq) < 2 {
			return 0, false
		}
		total := 0.0
		for i := 1; i < len(seq); i++ {
			d := seq[i].Num - seq[i-1].Num
			if d < 0 { // counter reset: count from zero
				d = seq[i].Num
			}
			total += d
		}
		if fn == FnRate {
			return total / end.Sub(start).Seconds(), true
		}
		return total, true
	case FnTWA, FnIntegral:
		area, covered := 0.0, 0.0
		steps(nums, prev, start, end, func(s Sample, from, to time.Time) {
			dt := to.Sub(from).Seconds()
			area += s.Num * dt
			covered += dt
		})
		if covered == 0 {
			return 0, false
		}
		if fn == FnTWA {
			return area / covered, true
		}
		return area / 3600, true
	case FnTimeInState:
		secs, any := 0.0, false
		steps(samples, prev, start, end, func(s Sample, from, to time.Time) {
			any = true
			if s.equals(state) {
				secs += to.Sub(from).Seconds()
			}
		})
		return secs, any
	}
	return 0, false
}

// steps calls f for each span during which a sample's value held inside
// [start, end): from the sample's time (or start) to the next sample (or end).
func steps(samples []Sample, prev *Sample, start, end time.Time, f func(s Sample, from, to time.Time)) {
	seq := samples
	if prev != nil {
		seq = append([]Sample{*prev}, samples...)
	}
	for i, s := range seq {
		from := s.TS
		if from.Before(start) {
			from = start
		}
		to := end
		if i+1 < len(seq) {
			to = seq[i+1].TS
		}
		if to.After(from) {
			f(s, from, to)
		}
	}
}

func pooled(fn Fn, nums []Sample) float64 {
	switch fn {
	case FnFirst:
		first := nums[0]
		for _, s := range nums {
			if s.TS.Before(first.TS) {
				first = s
			}
		}
		return first.Num
	case FnLast:
		last := nums[0]
		for _, s := range nums {
			if !s.TS.Before(last.TS) {
				last = s
			}
		}
		return last.Num
	}
	sum, lo, hi := 0.0, math.Inf(1), math.Inf(-1)
	for _, s := range nums {
		sum += s.Num
		lo, hi = math.Min(lo, s.Num), math.Max(hi, s.Num)
	}
	n := float64(len(nums))
	switch fn {
	case FnSum:
		return sum
	case FnMin:
		return lo
	case FnMax:
		return hi
	case FnStddev:
		mean, sq := sum/n, 0.0
		for _, s := range nums {
			sq += (s.Num - mean) * (s.Num - mean)
		}
		return math.Sqrt(sq / n)
	}
	return sum / n
}

// Group computes fn across several devices' samples for one window.
func Group(fn Fn, perDev map[string][]Sample, prev map[string]*Sample, start, end time.Time, state any) (float64, bool) {
	if perDevice(fn) {
		var vals []float64
		for id, ss := range perDev {
			if v, ok := Window(fn, ss, prev[id], start, end, state); ok {
				vals = append(vals, v)
			}
		}
		// Devices with no samples in the window still carry a value in.
		for id, p := range prev {
			if _, seen := perDev[id]; !seen && p != nil {
				if v, ok := Window(fn, nil, p, start, end, state); ok {
					vals = append(vals, v)
				}
			}
		}
		if len(vals) == 0 {
			return 0, false
		}
		return combine(fn, vals), true
	}
	var all []Sample
	for _, ss := range perDev {
		all = append(all, ss...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TS.Before(all[j].TS) })
	return Window(fn, all, nil, start, end, state)
}
