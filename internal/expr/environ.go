package expr

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
)

// Functions for the air, water, sea and fields. Each follows a published method and
// gives nothing, rather than a guess, where that method does not apply.

// environ lists them.
func environ() map[string]function {
	return map[string]function{
		// Canada's Air Quality Health Index from 3-hour averages.
		"aqhi": {3, 3, func(a []any) (any, error) {
			var v [3]float64
			for i := range v {
				x, ok, err := threeHours(a[i])
				if !ok {
					return nil, err
				}
				v[i] = x
			}
			return AQHI(v[0], v[1], v[2]), nil
		}},
		// The same index from one hour of fine particles, for smoke.
		"aqhiSmoke": mathN(1, func(a []float64) float64 { return max(1, math.Ceil(milli(a[0])/10)) }),
		"nowcast": {1, 1, func(a []any) (any, error) {
			s, ok := a[0].(Series)
			if !ok {
				if a[0] == nil {
					return nil, nil
				}
				return nil, errors.New("needs the recent hourly values of a stream")
			}
			if v, ok := NowCast(s); ok {
				return v, nil
			}
			return nil, nil
		}},
		"aqi": {2, 2, func(a []any) (any, error) {
			c, ok := num(a[1])
			if !ok {
				return nil, notNumber(a[1])
			}
			v, ok, err := AQI(Text(a[0]), c)
			if !ok {
				return nil, err
			}
			return v, nil
		}},

		"oxygenSaturation": maybe(1, 3, []float64{0, 0, 1013.25}, func(a []float64) (float64, bool) { return OxygenSaturation(a[0], a[1], a[2]) }),
		"salinity":         maybe(2, 3, []float64{0, 0, 0}, func(a []float64) (float64, bool) { return Salinity(a[0], a[1], a[2]) }),
		"freeAmmonia":      maybe(3, 3, nil, func(a []float64) (float64, bool) { return FreeAmmonia(a[0], a[1], a[2]) }),
		"waterQuality":     {3, 60, waterQuality},

		"dewPoint": maybe(2, 2, nil, func(a []float64) (float64, bool) { return farm.DewPoint(a[0], a[1]) }),
		"wetBulb": maybe(2, 3, []float64{0, 0, 1013}, func(a []float64) (float64, bool) {
			dew, ok := farm.DewPoint(a[0], a[1])
			if !ok {
				return 0, false
			}
			return farm.WetBulb(a[0], dew, a[2]/10)
		}),
		"thi": maybe(2, 2, nil, func(a []float64) (float64, bool) { return farm.HeatStress(a[0], a[1]) }),
		"vpd": maybe(2, 2, nil, func(a []float64) (float64, bool) { return farm.Deficit(a[0], a[1]) }),
		"degreeDays": maybe(3, 4, []float64{0, 0, 0, 1e6}, func(a []float64) (float64, bool) {
			v, err := farm.Degrees(farm.Average, a[0], a[1], a[2], &a[3])
			return v, err == nil
		}),
		"cornHeatUnits": maybe(2, 2, nil, func(a []float64) (float64, bool) {
			v, err := farm.Degrees(farm.CHU, a[0], a[1], 0, nil)
			return v, err == nil
		}),

		"seaState":      maybe(1, 1, nil, func(a []float64) (float64, bool) { return SeaState(a[0]) }),
		"waveSteepness": maybe(2, 2, nil, func(a []float64) (float64, bool) { return WaveSteepness(a[0], a[1]) }),
		"icing":         maybe(3, 4, []float64{0, 0, 0, seaFreezes}, func(a []float64) (float64, bool) { return Icing(a[0], a[1], a[2], a[3]) }),
	}
}

// maybe makes a function of lo to hi numbers that can have no result. The
// arguments left out are taken from def.
func maybe(lo, hi int, def []float64, f func([]float64) (float64, bool)) function {
	return function{lo, hi, func(a []any) (any, error) {
		v := make([]float64, hi)
		copy(v, def)
		for i := range a {
			x, ok := num(a[i])
			if !ok {
				return nil, notNumber(a[i])
			}
			v[i] = x
		}
		if r, ok := f(v); ok {
			return r, nil
		}
		return nil, nil
	}}
}

// milli drops what floating point adds past the third decimal, so that 60.0
// worked out as 60.000000001 is not above 60.
func milli(v float64) float64 { return math.Round(v*1000) / 1000 }

// hours puts the numbers of a series into hours, counted back from its
// newest one, and averages those of the same hour. There are at most n.
func hours(s Series, n int) map[int]float64 {
	if len(s) == 0 {
		return nil
	}
	newest := s[len(s)-1].TS.Truncate(time.Hour)
	sums, counts := map[int]float64{}, map[int]float64{}
	for _, p := range s {
		v, ok := num(p.Value)
		if ago := int(newest.Sub(p.TS.Truncate(time.Hour)) / time.Hour); ok && ago >= 0 && ago < n {
			sums[ago] += v
			counts[ago]++
		}
	}
	for h := range sums {
		sums[h] /= counts[h]
	}
	return sums
}

// threeHours is the average of the last 3 hours, of which 2 must be there. A
// number is such an average already.
func threeHours(v any) (float64, bool, error) {
	s, ok := v.(Series)
	if !ok {
		x, ok := num(v)
		if !ok {
			return 0, false, notNumber(v)
		}
		return x, true, nil
	}
	h := hours(s, 3)
	if len(h) < 2 {
		return 0, false, nil
	}
	total := 0.0
	for _, x := range h {
		total += x
	}
	return total / float64(len(h)), true, nil
}

// AQHI is the Air Quality Health Index of Canada from 3-hour averages of
// ozone and nitrogen dioxide in ppb and fine particles in µg/m³. It is a
// whole number from 1; more than 10 is reported as "10+".
func AQHI(o3, no2, pm25 float64) float64 {
	risk := math.Expm1(0.000537*max(0, o3)) + math.Expm1(0.000871*max(0, no2)) + math.Expm1(0.000487*max(0, pm25))
	return max(1, math.Round(1000/10.4*risk))
}

// NowCast weighs the last 12 hours of fine or coarse particles as the EPA
// does: recent hours count for more the more the values change. Two of the
// last three hours must be there.
func NowCast(s Series) (float64, bool) {
	h := hours(s, 12)
	recent := 0
	lo, hi := math.Inf(1), math.Inf(-1)
	for ago, v := range h {
		if ago < 3 {
			recent++
		}
		lo, hi = min(lo, v), max(hi, v)
	}
	if recent < 2 {
		return 0, false
	}
	w := 1.0
	if hi > 0 {
		w = max(0.5, 1-(hi-lo)/hi)
	}
	above, below := 0.0, 0.0
	for ago := range 12 { // in order, so that the same data gives the same digits
		if v, ok := h[ago]; ok {
			f := math.Pow(w, float64(ago))
			above, below = above+v*f, below+f
		}
	}
	return above / below, true
}

type step struct{ from, to, low, high float64 }

// scale is how the EPA turns a concentration into its index: 40 CFR Part 58,
// Appendix G, as of May 2024.
type scale struct {
	decimals float64 // the concentration is cut to 1/decimals
	steps    []step
	// beyond is the index above the last step, where another averaging time
	// decides; 0 goes on along the last step.
	beyond float64
}

var scales = map[string]scale{
	"pm25":    {10, []step{{0, 9, 0, 50}, {9.1, 35.4, 51, 100}, {35.5, 55.4, 101, 150}, {55.5, 125.4, 151, 200}, {125.5, 225.4, 201, 300}, {225.5, 325.4, 301, 500}}, 0},
	"pm10":    {1, []step{{0, 54, 0, 50}, {55, 154, 51, 100}, {155, 254, 101, 150}, {255, 354, 151, 200}, {355, 424, 201, 300}, {425, 604, 301, 500}}, 0},
	"o3":      {1, []step{{0, 54, 0, 50}, {55, 70, 51, 100}, {71, 85, 101, 150}, {86, 105, 151, 200}, {106, 200, 201, 300}}, 301},
	"o3_1h":   {1, []step{{125, 164, 101, 150}, {165, 204, 151, 200}, {205, 404, 201, 300}, {405, 604, 301, 500}}, 0},
	"no2":     {1, []step{{0, 53, 0, 50}, {54, 100, 51, 100}, {101, 360, 101, 150}, {361, 649, 151, 200}, {650, 1249, 201, 300}, {1250, 2049, 301, 500}}, 0},
	"so2":     {1, []step{{0, 35, 0, 50}, {36, 75, 51, 100}, {76, 185, 101, 150}, {186, 304, 151, 200}}, 200},
	"so2_24h": {1, []step{{305, 604, 201, 300}, {605, 1004, 301, 500}}, 0},
	"co":      {10, []step{{0, 4.4, 0, 50}, {4.5, 9.4, 51, 100}, {9.5, 12.4, 101, 150}, {12.5, 15.4, 151, 200}, {15.5, 30.4, 201, 300}, {30.5, 50.4, 301, 500}}, 0},
}

// AQI is the US Air Quality Index of one pollutant: pm25 and pm10 (24 hours
// or NowCast, µg/m³), o3 (8 hours, ppb), o3_1h, no2 and so2 (1 hour, ppb),
// so2_24h (ppb) and co (8 hours, ppm). There is none below where o3_1h and
// so2_24h begin.
func AQI(pollutant string, c float64) (float64, bool, error) {
	s, ok := scales[pollutant]
	if !ok {
		return 0, false, fmt.Errorf("aqi knows pm25, pm10, o3, o3_1h, no2, so2, so2_24h and co, not %q", pollutant)
	}
	c = math.Floor(max(0, c)*s.decimals+1e-6) / s.decimals
	if c < s.steps[0].from {
		return 0, false, nil
	}
	last := s.steps[len(s.steps)-1]
	if c > last.to && s.beyond > 0 {
		return s.beyond, true, nil
	}
	at := last
	for _, x := range s.steps {
		if c <= x.to {
			at = x
			break
		}
	}
	return math.Round((at.high-at.low)/(at.to-at.from)*(c-at.from) + at.low), true, nil
}

const kelvin = 273.15

// OxygenSaturation is how much oxygen water holds in mg/L when it is in
// balance with the air: Benson and Krause, as the USGS uses it. Temperature
// in °C, salinity on the practical scale, air pressure at the place in hPa.
func OxygenSaturation(temp, salinity, pressure float64) (float64, bool) {
	p := pressure / 1013.25
	if temp < -2 || temp > 40 || salinity < 0 || salinity > 45 || p < 0.5 || p > 1.1 {
		return 0, false
	}
	t := temp + kelvin
	fresh := math.Exp(-139.34411 + 1.575701e5/t - 6.642308e7/(t*t) + 1.243800e10/(t*t*t) - 8.621949e11/(t*t*t*t))
	salt := math.Exp(-salinity * (0.017674 - 10.754/t + 2140.7/(t*t)))
	vapour := math.Exp(11.8571 - 3840.70/t - 216961/(t*t))
	theta := 0.000975 - 1.426e-5*temp + 6.436e-8*temp*temp
	return fresh * salt * (p - vapour) * (1 - theta*p) / ((1 - vapour) * (1 - theta)), true
}

// Salinity is the practical salinity (PSS-78) of water from its conductivity
// in mS/cm, temperature in °C and depth as pressure in dbar. Below 2 it uses
// the extension of Hill and others for lakes and rivers.
func Salinity(conductivity, temp, pressure float64) (float64, bool) {
	if conductivity < 0 || temp < -2 || temp > 40 || pressure < 0 || pressure > 11000 {
		return 0, false
	}
	if conductivity == 0 {
		return 0, true
	}
	t := temp * 1.00024 // to the temperature scale of 1968, which the method uses
	r := conductivity / 42.9140
	rp := 1 + pressure*(2.070e-5+pressure*(-6.370e-10+pressure*3.989e-15))/(1+t*(3.426e-2+t*4.464e-4)+(4.215e-1-3.107e-3*t)*r)
	rt := 0.6766097 + t*(2.00564e-2+t*(1.104259e-4+t*(-6.9698e-7+t*1.0031e-9)))
	r /= rp * rt
	q, f := math.Sqrt(r), (t-15)/(1+0.0162*(t-15))
	poly := func(c [6]float64) float64 {
		return c[0] + q*(c[1]+q*(c[2]+q*(c[3]+q*(c[4]+q*c[5]))))
	}
	s := poly([6]float64{0.0080, -0.1692, 25.3851, 14.0941, -7.0261, 2.7081}) +
		f*poly([6]float64{0.0005, -0.0056, -0.0066, -0.0375, 0.0636, -0.0144})
	if s < 2 {
		x, y := 400*r, 100*r
		s -= 0.0080/(1+1.5*x+x*x) + 0.0005*f/((1+math.Sqrt(y)+y)*(1+y*math.Sqrt(y)))
	}
	if s > 45 {
		return 0, false
	}
	return max(0, s), true
}

// FreeAmmonia is the part of the total ammonia in fresh water that is not
// ionized, which harms fish (Emerson and others, 1975). It has the unit of
// the total.
func FreeAmmonia(total, ph, temp float64) (float64, bool) {
	if total < 0 || ph < 0 || ph > 14 || temp < -2 || temp > 40 {
		return 0, false
	}
	return total / (1 + math.Pow(10, 0.0901821+2729.92/(temp+kelvin)-ph)), true
}

// waterQuality is the CCME Water Quality Index, 0 to 100. Its arguments come
// in threes: the values of a parameter, the lowest and the highest that the
// guideline allows, with null where there is no such limit. It takes 4
// parameters with 4 values each.
func waterQuality(a []any) (any, error) {
	if len(a)%3 != 0 {
		return nil, errors.New("needs the values, the lowest and the highest allowed of each parameter")
	}
	params, failedParams, tests, failedTests, excess := 0.0, 0.0, 0.0, 0.0, 0.0
	for i := 0; i < len(a); i += 3 {
		lo, low := num(a[i+1])
		hi, high := num(a[i+2])
		if a[i+1] != nil && !low || a[i+2] != nil && !high {
			return nil, errors.New("the lowest and highest allowed are numbers or null")
		}
		if !low && !high || low && high && lo > hi {
			return nil, errors.New("each parameter needs a lowest or a highest value, in that order")
		}
		v := numbers(a[i : i+1])
		if len(v) < 4 {
			continue
		}
		failed := 0.0
		for _, x := range v {
			switch {
			case low && x < lo:
				failed++
				excess += lo/x - 1 // endless for 0, which gives the worst amplitude
				if x < 0 {
					return nil, errors.New("a value below 0 cannot be compared with a lowest one")
				}
			case high && x > hi:
				failed++
				if hi <= 0 {
					return nil, errors.New("the highest allowed must be above 0")
				}
				excess += x/hi - 1
			}
		}
		params, tests, failedTests = params+1, tests+float64(len(v)), failedTests+failed
		if failed > 0 {
			failedParams++
		}
	}
	if params < 4 {
		return nil, nil
	}
	f1, f2, f3 := failedParams/params*100, failedTests/tests*100, 100.0
	if nse := excess / tests; !math.IsInf(nse, 0) {
		f3 = nse / (0.01*nse + 0.01)
	}
	return max(0, 100-math.Sqrt(f1*f1+f2*f2+f3*f3)/1.732), nil
}

// SeaState is the code of the WMO (table 3700) for a significant wave height
// in m: 0 calm, 3 slight, 4 moderate, 5 rough, 9 phenomenal.
func SeaState(height float64) (float64, bool) {
	if height < 0 {
		return 0, false
	}
	if height == 0 {
		return 0, true
	}
	for i, top := range []float64{0.1, 0.5, 1.25, 2.5, 4, 6, 9, 14} {
		if height <= top {
			return float64(i + 1), true
		}
	}
	return 9, true
}

// WaveSteepness is the height of waves over their length in deep water, from
// the height in m and the period in s.
func WaveSteepness(height, period float64) (float64, bool) {
	if height < 0 || period <= 0 {
		return 0, false
	}
	return 2 * math.Pi * height / (9.80665 * period * period), true
}

const seaFreezes = -1.7

// Icing is the predictor of Overland (1990) for ice from spray on vessels:
// above 0 light, 22.4 moderate, 53.3 heavy, 83 extreme. Wind in m/s, air and
// water in °C, and the point where the water freezes.
func Icing(wind, air, water, freezes float64) (float64, bool) {
	if wind < 0 || water < freezes-1 {
		return 0, false
	}
	return max(0, wind*(freezes-air)/(1+0.3*max(0, water-freezes))), true
}
