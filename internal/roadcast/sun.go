package roadcast

import (
	"math"
	"time"
)

// Elevation is the sine of the sun's height above the horizon.
func Elevation(lat, lon float64, t time.Time) float64 {
	t = t.UTC()
	day := float64(t.YearDay()) + float64(t.Hour()-12)/24
	g := 2 * math.Pi * (day - 1) / 365.25
	decline := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) - 0.006758*math.Cos(2*g) +
		0.000907*math.Sin(2*g) - 0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g)
	equation := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) -
		0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g)) // minutes
	minutes := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60 + equation + 4*lon
	angle := (minutes/4 - 180) * math.Pi / 180
	phi := lat * math.Pi / 180
	return math.Sin(phi)*math.Sin(decline) + math.Cos(phi)*math.Cos(decline)*math.Cos(angle)
}

// ClearSky is the sunshine on flat ground without clouds, in W/m2 (Haurwitz).
func ClearSky(lat, lon float64, t time.Time) float64 {
	h := Elevation(lat, lon, t)
	if h <= 0.01 {
		return 0
	}
	return 1098 * h * math.Exp(-0.057/h)
}

// cloudCut is the share of sunshine that clouds let through (Kasten and
// Czeplak).
func cloudCut(cloud float64) float64 {
	return 1 - 0.75*math.Pow(min(max(cloud, 0), 1), 3.4)
}

// CloudFrom tells the clouds from measured sunshine. It cannot when the sun
// is low.
func CloudFrom(solar, lat, lon float64, t time.Time) (float64, bool) {
	clear := ClearSky(lat, lon, t)
	if clear < 80 {
		return 0, false
	}
	cut := min(max((1-solar/clear)/0.75, 0), 1)
	return math.Pow(cut, 1/3.4), true
}
