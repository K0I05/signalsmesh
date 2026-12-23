package engine

import (
	"math"
	"sort"
	"time"
)

// Suffixes of the streams a wind flow writes next to its output stream,
// which itself holds the scalar mean speed.
const (
	windMin         = ".min"          // lowest speed
	windMax         = ".max"          // highest speed sample
	windMaxDir      = ".max_dir"      // direction at the highest speed
	windStddev      = ".stddev"       // standard deviation of the speed
	windDir         = ".dir"          // vector mean direction, degrees in [0, 360)
	windDirStddev   = ".dir_stddev"   // standard deviation of the direction, degrees (Yamartino)
	windVectorSpeed = ".vector_speed" // length of the mean wind vector
	windUnitDir     = ".unit_dir"     // mean direction with every reading counted equally
	windDirStddevW  = ".dir_stddev_w" // standard deviation of the direction weighted by speed, degrees
)

var windSuffixes = []string{windMin, windMax, windMaxDir, windStddev, windDir, windDirStddev, windVectorSpeed, windUnitDir, windDirStddevW}

// windPairGap is how far apart in time a speed and a direction sample may
// be and still count as one reading, for stations that send them separately.
const windPairGap = time.Minute

// windReading is a speed with the direction measured with it, if any.
type windReading struct {
	speed, dir float64
	hasDir     bool
}

// pairWind matches each speed sample with the direction sample nearest in
// time. prevDir is the last direction before the window. Both slices must
// be sorted by time. Negative speeds and directions outside 0 to 360 are
// error codes, not readings, and are ignored.
func pairWind(speeds, dirs []Sample, prevDir *Sample) []windReading {
	valid := make([]Sample, 0, len(dirs)+1)
	if prevDir != nil {
		valid = append(valid, *prevDir)
	}
	valid = append(valid, dirs...)
	n := 0
	for _, d := range valid {
		if d.IsN && d.Num >= 0 && d.Num <= 360 {
			valid[n] = d
			n++
		}
	}
	valid = valid[:n]

	var out []windReading
	i := 0
	for _, s := range speeds {
		if !s.IsN || !(s.Num >= 0) {
			continue
		}
		for i+1 < len(valid) && valid[i+1].TS.Sub(s.TS).Abs() <= valid[i].TS.Sub(s.TS).Abs() {
			i++
		}
		r := windReading{speed: s.Num}
		if i < len(valid) && valid[i].TS.Sub(s.TS).Abs() <= windPairGap {
			r.dir, r.hasDir = valid[i].Num, true
		}
		out = append(out, r)
	}
	return out
}

// The two pairs of direction results follow the wind vector calculations
// Campbell Scientific documents for its loggers: the unit vector mean goes
// with the Yamartino deviation, and the speed-weighted (resultant) mean
// with a deviation taken from how much shorter the mean vector is than the
// mean speed. With small deviations cos d = 1 - d²/2, so for mean vector
// length U and mean speed S the variance is 2(1 - U/S).

// windStats summarises one window of readings: the scalar mean speed, and
// the other results keyed by stream suffix. Directions are averaged as
// vectors, so 350° and 10° average to 0° and not 180°. Results that have no
// meaning, such as the direction of calm air, are left out.
func windStats(rs []windReading) (mean float64, extra map[string]float64, ok bool) {
	if len(rs) == 0 {
		return 0, nil, false
	}
	speeds := make([]Sample, len(rs))
	top := rs[0]
	var east, north, sin, cos float64 // sums of speed-weighted and unit components
	var pairedSpeed float64           // sum of the speeds in east and north
	var paired, moving int
	for i, r := range rs {
		speeds[i] = Sample{Num: r.speed, IsN: true}
		if r.speed > top.speed {
			top = r
		}
		if r.speed == 0 { // calm: a zero vector, whatever the vane says
			paired++
			continue
		}
		if !r.hasDir {
			continue
		}
		s, c := math.Sincos(r.dir * math.Pi / 180)
		east += r.speed * s
		north += r.speed * c
		pairedSpeed += r.speed
		sin += s
		cos += c
		paired++
		moving++
	}
	mean = pooled(FnAvg, speeds)
	extra = map[string]float64{
		windMin:    pooled(FnMin, speeds),
		windMax:    top.speed,
		windStddev: pooled(FnStddev, speeds),
	}
	if top.hasDir && top.speed > 0 {
		extra[windMaxDir] = math.Mod(top.dir, 360)
	}
	if paired > 0 {
		extra[windVectorSpeed] = math.Hypot(east, north) / float64(paired)
	}
	if moving > 0 {
		// Opposite winds that cancel out have no mean direction.
		if math.Hypot(east, north)/float64(paired) > 1e-9*top.speed {
			extra[windDir] = compass(east, north)
		}
		sa, ca := sin/float64(moving), cos/float64(moving)
		if math.Hypot(sa, ca) > 1e-9 {
			extra[windUnitDir] = compass(sa, ca)
		}
		eps := math.Sqrt(math.Max(0, 1-(sa*sa+ca*ca)))
		extra[windDirStddev] = math.Asin(eps) * (1 + (2/math.Sqrt(3)-1)*eps*eps*eps) * 180 / math.Pi
		ratio := math.Hypot(east, north) / pairedSpeed
		extra[windDirStddevW] = math.Sqrt(2*math.Max(0, 1-ratio)) * 180 / math.Pi
	}
	return mean, extra, true
}

// compass turns vector components into degrees in [0, 360), rounded to
// 0.01° so that north does not come out as 359.9999999°.
func compass(east, north float64) float64 {
	deg := math.Round(math.Atan2(east, north)*180/math.Pi*100) / 100
	return math.Mod(deg+360, 360)
}

// groupWind pools the readings of several devices. Each device's speeds are
// paired with its own directions first.
func groupWind(speeds, dirs map[string][]Sample, prevDirs map[string]*Sample) (float64, map[string]float64, bool) {
	ids := make([]string, 0, len(speeds))
	for id := range speeds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var all []windReading
	for _, id := range ids {
		all = append(all, pairWind(speeds[id], dirs[id], prevDirs[id])...)
	}
	return windStats(all)
}
