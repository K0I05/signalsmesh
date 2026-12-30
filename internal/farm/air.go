// Package farm looks after fields: what frost a crop stands at its stage, how
// cold the coming night gets where the field is, and how much warmth the
// crop has had since a day.
//
// It advises. Nothing here starts or stops a sprinkler, a heater or a fan.
package farm

import (
	"errors"
	"math"
	"time"
)

// overWater is the vapour pressure of saturated air in kPa (FAO Irrigation
// and Drainage Paper 56, equation 11). It holds over water below 0 °C too,
// which is how dew points and humidity are given.
func overWater(t float64) float64 { return 0.6108 * math.Exp(17.27*t/(t+237.3)) }

// sane tells whether air can be like that.
func sane(air float64) bool { return air >= -60 && air <= 60 }

// Pressure of the air in kPa at a height in metres (FAO-56, equation 7).
func Pressure(height float64) float64 {
	return 101.3 * math.Pow((293-0.0065*height)/293, 5.26)
}

// DewPoint in °C from the air in °C and its humidity in percent.
func DewPoint(air, humidity float64) (float64, bool) {
	if !sane(air) || !(humidity > 0 && humidity <= 105) {
		return 0, false
	}
	x := math.Log(min(humidity, 100)/100) + 17.27*air/(air+237.3)
	return 237.3 * x / (17.27 - x), true
}

// Humidity in percent from the air and its dew point in °C.
func Humidity(air, dew float64) float64 { return min(100, 100*overWater(dew)/overWater(air)) }

// aspirated is the constant of a wet bulb in moving air, per °C (FAO-56,
// equation 16).
const aspirated = 0.000662

// WetBulb is how cold a wet thing gets in air, in °C: from the air in °C, its
// dew point in °C and its pressure in kPa. It solves the psychrometric
// equation (FAO-56, equation 15).
func WetBulb(air, dew, pressure float64) (float64, bool) {
	if !sane(air) || dew < -90 || dew > 60 || pressure < 50 || pressure > 110 {
		return 0, false
	}
	if dew >= air {
		return air, true
	}
	e := overWater(dew)
	low, high := dew, air
	for range 40 {
		mid := (low + high) / 2
		if overWater(mid)-aspirated*pressure*(air-mid) < e {
			low = mid
		} else {
			high = mid
		}
	}
	return (low + high) / 2, true
}

// Deficit is how much more vapour the air could hold, in kPa.
func Deficit(air, humidity float64) (float64, bool) {
	if !sane(air) || !(humidity >= 0 && humidity <= 105) {
		return 0, false
	}
	return overWater(air) * (1 - min(humidity, 100)/100), true
}

// How the warmth of a day is counted.
const (
	Average = "average" // mean of highest and lowest, less the base
	Limited = "limited" // the same after both were put between base and cap, as for corn
	Sine    = "sine"    // the part of a sine wave between them that is over the base
	CHU     = "chu"     // corn heat units of Ontario and Atlantic Canada
)

// Methods lists them.
var Methods = []string{Average, Limited, Sine, CHU}

// ErrMethod is for a method that there is not.
var ErrMethod = errors.New("the method is average, limited, sine or chu")

// Degrees is the warmth of one day from its lowest and highest temperature,
// in degree days, or in corn heat units. Without a cap, limit is nil. CHU
// has a base of its own.
func Degrees(method string, low, high, base float64, limit *float64) (float64, error) {
	if low > high {
		low, high = high, low
	}
	switch method {
	case CHU:
		// Brown and Bootsma: https://fieldcropnews.com/?p=28912
		day, night := 0.0, max(0, 1.8*(low-4.4))
		if high > 10 {
			day = max(0, 3.33*(high-10)-0.084*(high-10)*(high-10))
		}
		return (day + night) / 2, nil
	case Average, "":
		if limit != nil {
			high = min(high, *limit)
			low = min(low, high)
		}
		return max(0, (low+high)/2-base), nil
	case Limited:
		if limit != nil {
			low, high = min(low, *limit), min(high, *limit)
		}
		return (max(low, base)+max(high, base))/2 - base, nil
	case Sine:
		over := sineOver(low, high, base)
		if limit != nil {
			over -= sineOver(low, high, *limit) // what is over the cap does not count
		}
		return over, nil
	}
	return 0, ErrMethod
}

// sineOver is the mean over a day of how far a sine wave between low and high
// is over a base (Baskerville and Emin, 1969).
func sineOver(low, high, base float64) float64 {
	mean, half := (low+high)/2, (high-low)/2
	switch {
	case low >= base:
		return mean - base
	case high <= base:
		return 0
	}
	at := math.Asin((base - mean) / half)
	return ((mean-base)*(math.Pi/2-at) + half*math.Cos(at)) / math.Pi
}

// Day is what a field had on one day of its own time zone, and in the night
// that ended on it: from noon to noon.
type Day struct {
	Day     string   `json:"day"` // 2026-05-14
	Low     *float64 `json:"low,omitempty"`
	High    *float64 `json:"high,omitempty"`
	Hours   int      `json:"hours"`             // with readings, of 24
	Night   *float64 `json:"night,omitempty"`   // the lowest of the night, at the station
	Wet     *float64 `json:"wet,omitempty"`     // its lowest wet bulb
	Under   *float64 `json:"under,omitempty"`   // hours at the station at or under the limit of then
	Some    *float64 `json:"some,omitempty"`    // that limit
	Said    *float64 `json:"said,omitempty"`    // the lowest that was expected the evening before
	Raw     *float64 `json:"raw,omitempty"`     // the same as the weather forecast itself had it
	Source  string   `json:"source,omitempty"`  // of that forecast
	Degrees *float64 `json:"degrees,omitempty"` // warmth of the day
	Total   *float64 `json:"total,omitempty"`   // since the start
	Missing bool     `json:"missing,omitempty"` // too few readings, so its warmth is not in the total
	// For the water in the soil.
	Seen  *Air     `json:"seen,omitempty"`  // the rest that the station measured
	Ahead *Air     `json:"ahead,omitempty"` // what the last forecast for the whole day had
	Hand  *float64 `json:"hand,omitempty"`  // rain that somebody read by hand, mm
	Water *float64 `json:"water,omitempty"` // water that was given, mm
}

// Score is how far off the outlooks of some nights were, on average.
type Score struct {
	Nights int     `json:"nights"`
	Off    float64 `json:"off"` // °C, whichever way
	Raw    float64 `json:"raw"` // the same for the weather forecast itself
}

// ScoreOf compares what was said in the evening with what the nights before
// today brought. It returns nil if there is nothing to compare.
func ScoreOf(days []Day, today string) *Score {
	var s Score
	for _, d := range days {
		if d.Day < today && d.Said != nil && d.Raw != nil && d.Night != nil {
			s.Nights++
			s.Off += math.Abs(*d.Said - *d.Night)
			s.Raw += math.Abs(*d.Raw - *d.Night)
		}
	}
	if s.Nights == 0 {
		return nil
	}
	s.Off, s.Raw = tenth(s.Off/float64(s.Nights)), tenth(s.Raw/float64(s.Nights))
	return &s
}

// NightOf is the day on which the night of a time ends, in its time zone.
func NightOf(t time.Time) string {
	if t.Hour() >= 12 {
		y, m, d := t.Date()
		t = time.Date(y, m, d+1, 12, 0, 0, 0, t.Location())
	}
	return t.Format(time.DateOnly)
}

// enoughHours is how many hours of a day must have readings.
const enoughHours = 20

// Sum fills in the warmth of days, the oldest first, and tells how many since
// the start are missing. Today counts as it is so far.
func Sum(days []Day, s Setup, today string) (missing int) {
	total, last := 0.0, ""
	for i := range days {
		d := &days[i]
		if s.Since == "" || d.Day < s.Since || d.Day > today {
			continue
		}
		if last == "" {
			missing += daysBetween(s.Since, d.Day)
		} else {
			missing += daysBetween(last, d.Day) - 1
		}
		last = d.Day
		if d.Low == nil || d.High == nil || d.Hours < enoughHours && d.Day != today {
			d.Missing = true
			missing++
		} else if v, err := Degrees(s.Method, *d.Low, *d.High, *s.Base, s.Cap); err == nil {
			v = tenth(v)
			total += v
			d.Degrees = &v
		}
		sum := tenth(total)
		d.Total = &sum
	}
	return missing
}

func daysBetween(a, b string) int {
	x, err1 := time.Parse(time.DateOnly, a)
	y, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil || y.Before(x) {
		return 0
	}
	return int(y.Sub(x).Hours()/24 + 0.5)
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }
