package expr

import (
	"math"
	"testing"
	"time"
)

func hourly(newestFirst ...any) Series {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	var s Series
	for i := len(newestFirst) - 1; i >= 0; i-- {
		if newestFirst[i] != nil {
			s = append(s, Point{TS: at.Add(-time.Duration(i) * time.Hour), Value: newestFirst[i]})
		}
	}
	return s
}

func TestAirAndWater(t *testing.T) {
	// The example of AirNow, with one hour missing: 28.4 µg/m³ and an AQI of 87.
	airnow := hourly(21.0, nil, 35.0, 49.2, 48.6, 53.7, 66.2, 69.2, 64.9, 50.0, 43.0, 34.9)
	// The example of the Minnesota Pollution Control Agency: 17.4 µg/m³.
	minnesota := hourly(13.0, 16.0, 10.0, 21.0, 74.0, 64.0, 53.0, 82.0, 90.0, 75.0, 80.0, 50.0)
	good := []any{1.0, 1.0, 1.0, 1.0}
	env := map[string]any{
		"airnow": airnow, "minnesota": minnesota, "gap": hourly(5.0, nil, nil, 5.0, 5.0), "one": hourly(5.0),
		"clean": hourly(-0.4, -0.2, 0.0), "two": hourly(30.0, nil, 50.0), "good": good, "short": good[:3],
		"minutes": Series{{time.Date(2026, 7, 1, 10, 30, 0, 0, time.UTC), 10.0}, {time.Date(2026, 7, 1, 11, 10, 0, 0, time.UTC), 10.0}, {time.Date(2026, 7, 1, 11, 50, 0, 0, time.UTC), 30.0}},
		"none":    nil,
	}
	for _, c := range []struct {
		src       string
		want, tol float64 // NaN is no result
	}{
		{"nowcast(airnow)", 28.4098, 0.0001},
		{"aqi('pm25', nowcast(airnow))", 87, 0},
		{"nowcast(minnesota)", 17.4, 0.05},
		{"nowcast(gap)", math.NaN(), 0},
		{"nowcast(one)", math.NaN(), 0},
		{"nowcast(clean)", -0.2, 0.0001},
		{"aqi('pm25', nowcast(clean))", 0, 0},
		{"nowcast(none)", math.NaN(), 0},

		// Corners of the table, and values between its rows, which are cut.
		{"aqi('pm25', 9.0)", 50, 0}, {"aqi('pm25', 9.09)", 50, 0}, {"aqi('pm25', 9.1)", 51, 0}, {"aqi('pm25', 35.4)", 100, 0},
		{"aqi('pm25', 225.4)", 300, 0}, {"aqi('pm25', 325.4)", 500, 0}, {"aqi('pm25', 425.4)", 699, 0},
		{"aqi('pm10', 210)", 128, 0}, {"aqi('o3', 70.9)", 100, 0}, {"aqi('o3', 78)", 126, 0}, {"aqi('o3', 250)", 301, 0},
		{"aqi('o3_1h', 156)", 140, 0}, {"aqi('o3_1h', 100)", math.NaN(), 0}, {"aqi('so2', 400)", 200, 0}, {"aqi('so2_24h', 305)", 201, 0},
		{"aqi('no2', 53)", 50, 0}, {"aqi('co', 4.45)", 50, 0}, {"aqi('co', 9.4)", 100, 0}, {"aqi('co', none)", math.NaN(), 0},

		{"aqhi(0, 0, 0)", 1, 0},
		// 1000/10.4 × (0.021712 + 0.017573 + 0.004882) = 4.25
		{"aqhi(40, 20, 10)", 4, 0},
		{"aqhi(two, 20, 10)", 4, 0}, // the average of the two hours is 40
		{"aqhi(one, 20, 10)", math.NaN(), 0},
		{"aqhi(40, none, 10)", math.NaN(), 0},
		{"aqhi(minutes, 0, 0)", 1, 0},
		// The table of the BC Centre for Disease Control.
		// FAO-56, example 7: a psychrometer at 1200 m (87.9 kPa) with 25.6 and 19.5 °C, thus 1.91 kPa of vapour, which is 58.2 %.
		{"wetBulb(25.6, 58.2, 879)", 19.5, 0.05},
		{"wetBulb(20, 50)", 13.7, 0.2}, // Stull (2011)
		{"wetBulb(-3, 100)", -3, 0.01}, {"wetBulb(0, 40)", -3.43, 0.01}, {"wetBulb(20, 0)", math.NaN(), 0},
		{"dewPoint(20, 50)", 9.27, 0.02}, {"dewPoint(10, 100)", 10, 0.001}, {"dewPoint(10, 0)", math.NaN(), 0},
		// The two examples of Progressive Dairy: 80 °F with 20 and 90 % give 70.32 and 78.79.
		{"thi(80/1.8 - 32/1.8, 20)", 70.32, 0.001}, {"thi(80/1.8 - 32/1.8, 90)", 78.79, 0.011}, {"thi(30, 101)", math.NaN(), 0},
		{"vpd(25, 50)", 1.584, 0.001}, {"vpd(25, 100)", 0, 0.001},
		// The Ontario ministry's example for the European corn borer, and its formula for heat units.
		{"degreeDays(15, 28, 10)", 11.5, 0.001}, {"degreeDays(2, 9, 10)", 0, 0}, {"degreeDays(15, 40, 10, 30)", 12.5, 0.001},
		{"cornHeatUnits(15, 28)", 25.9, 0.02}, {"cornHeatUnits(2, 9)", 0, 0},
		{"aqhiSmoke(0)", 1, 0}, {"aqhiSmoke(10)", 1, 0}, {"aqhiSmoke(51)", 6, 0}, {"aqhiSmoke(60.0000001)", 6, 0}, {"aqhiSmoke(61)", 7, 0}, {"aqhiSmoke(101)", 11, 0},

		// The USGS tables for fresh water at sea level.
		{"oxygenSaturation(20)", 9.092, 0.002}, {"oxygenSaturation(0)", 14.621, 0.002}, {"oxygenSaturation(25)", 8.263, 0.002},
		{"oxygenSaturation(20, 0, 900)", 8.06, 0.01}, {"oxygenSaturation(50)", math.NaN(), 0}, {"oxygenSaturation(20, none)", math.NaN(), 0},

		// The reference library of TEOS-10 (gsw 3.6, SP_from_C).
		{"salinity(42.914, 15)", 34.99677, 0.0001}, {"salinity(30, 5)", 31.01986, 0.0001}, {"salinity(50, 25)", 32.73317, 0.0001},
		{"salinity(20, 10, 100)", 17.19235, 0.0001}, {"salinity(65, 20, 2000)", math.NaN(), 0}, {"salinity(1, 20)", 0.55007, 0.001},
		{"salinity(0.5, 10)", 0.34369, 0.001}, {"salinity(0, 10)", 0, 0},

		// CCME: at 0.019 mg/L of free ammonia, the total may be 0.499 at pH 8 and 20 °C, 231 at pH 6 and 0 °C.
		{"freeAmmonia(0.499, 8, 20)", 0.019, 0.0001}, {"freeAmmonia(231, 6, 0)", 0.019, 0.0001}, {"freeAmmonia(0.021, 10, 30)", 0.019, 0.001},

		{"seaState(0)", 0, 0}, {"seaState(0.1)", 1, 0}, {"seaState(1.3)", 4, 0}, {"seaState(4)", 5, 0}, {"seaState(20)", 9, 0}, {"seaState(-1)", math.NaN(), 0},
		{"waveSteepness(2, 6)", 0.0356, 0.0001}, {"waveSteepness(2, 0)", math.NaN(), 0},
		// 15 × (−1.7 + 10) / (1 + 0.3 × 3.7)
		{"icing(15, -10, 2)", 59.0, 0.01}, {"icing(15, 5, 2)", 0, 0}, {"icing(10, -5, 0, 0)", 50, 0},

		{"waterQuality(good, null, 2, good, 0.5, 2, good, 0.5, null, good, null, 1)", 100, 0},
		{"waterQuality(good, null, 2, good, null, 2, good, null, 2)", math.NaN(), 0},
		{"waterQuality(good, null, 2, good, null, 2, good, null, 2, short, null, 2)", math.NaN(), 0},
		// F1 25, F2 25, every failed value twice the limit: nse 0.25, F3 20.
		{"waterQuality(good, null, 0.5, good, null, 2, good, null, 2, good, null, 2)", 100 - math.Sqrt(25*25+25*25+20*20)/1.732, 1e-9},
	} {
		p, err := Parse(c.src)
		if err != nil {
			t.Fatal(c.src, err)
		}
		got, err := p.Eval(env)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		f, ok := got.(float64)
		if math.IsNaN(c.want) != (got == nil) || ok && !(math.Abs(f-c.want) <= c.tol+1e-12) {
			t.Errorf("%s = %v, want %v", c.src, got, c.want)
		}
	}
	for _, src := range []string{"aqi('lead', 1)", "nowcast(5)", "waterQuality(good, 1, 2, good)", "waterQuality(good, null, null)", "waterQuality(good, 3, 2)", "seaState('high')"} {
		if p, err := Parse(src); err == nil {
			if v, err := p.Eval(env); err == nil {
				t.Errorf("%s = %v, want an error", src, v)
			}
		}
	}
}

// The index of the river in the manual of the CCME: 2 of 10 parameters and 4
// of 103 tests fail, with excursions of 0.029 per test. It comes to 88.
func TestWaterQualityManual(t *testing.T) {
	var a []any
	for i := range 10 {
		n := 10
		if i < 3 {
			n = 11
		}
		v := make([]any, n)
		for j := range v {
			v[j] = 0.5
			if i < 2 && j < 2 {
				v[j] = 1 + 0.029*103/4
			}
		}
		a = append(a, v, nil, 1.0)
	}
	got, err := waterQuality(a)
	if err != nil || math.Abs(got.(float64)-88) > 0.5 {
		t.Fatal(got, err)
	}
	a[0] = []any{0.0, 0.0, 0.0, 0.0} // no oxygen at all
	a[1], a[2] = 6.5, nil
	if got, err = waterQuality(a); err != nil || got.(float64) > 45 {
		t.Fatal(got, err)
	}
}
