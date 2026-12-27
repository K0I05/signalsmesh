package roadcast

import (
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRealRoads compares forecasts with what real road weather stations
// measured. ROAD_DATA names a folder with files from the Iowa Environmental
// Mesonet (https://mesonet.agron.iastate.edu, public domain): stations.txt
// with a line "id latitude longitude airport" for each, and for each id
//
//	rwis_<id>.csv  the station, from /cgi-bin/request/rwis.py
//	asos_<id>.csv  p01m, skyc1-3 and wxcodes of the airport, from asos.py
//	LAV_<id>.csv   LAMP weather forecasts for the airport, from mos.py
//	NBS_<id>.csv   National Blend forecasts, for the amount of rain and snow
//
// ROAD_STEP is how many hours lie between forecasts, 6 or a multiple.
func TestRealRoads(t *testing.T) {
	dir := os.Getenv("ROAD_DATA")
	if dir == "" {
		t.Skip("ROAD_DATA not set")
	}
	step, _ := strconv.Atoi(os.Getenv("ROAD_STEP"))
	step = max(step, 6)
	list, err := os.ReadFile(filepath.Join(dir, "stations.txt"))
	if err != nil {
		t.Fatal(err)
	}
	total := map[string]*tally{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for line := range strings.Lines(string(list)) {
		f := strings.Fields(line)
		if _, err := os.Stat(filepath.Join(dir, "asos_"+f[0]+".csv")); err != nil {
			continue
		}
		wg.Go(func() {
			s := loadReal(t, dir, f)
			got := s.compare(step)
			mu.Lock()
			defer mu.Unlock()
			for k, v := range got {
				if total[k] == nil {
					total[k] = &tally{}
				}
				total[k].add(v)
			}
			fmt.Printf("%s: %d forecasts; after 6 h off by %.1f °C, after 24 h %.1f\n", f[0], int(got["forecast"].n[6]), got["forecast"].mae(6), got["forecast"].mae(24))
		})
	}
	wg.Wait()
	for _, k := range []string{"persistence", "station alone", "forecast", "known weather"} {
		c := total[k]
		fmt.Printf("%-14s", k)
		for _, h := range []int{1, 3, 6, 12, 18, 24} {
			fmt.Printf(" | %2d h: %.2f (bias %+.2f, freezing seen %2.0f%% false %2.0f%%, in range %2.0f%%)", h, c.mae(h), c.bias[h]/c.n[h],
				100*c.hit[h]/(c.hit[h]+c.miss[h]), 100*c.false[h]/(c.hit[h]+c.false[h]), 100*c.within[h]/c.n[h])
		}
		fmt.Println()
	}
	if a, b := total["forecast"].mae(12), total["persistence"].mae(12); a > 0.6*b {
		t.Errorf("after 12 hours off by %.2f °C; the road staying as it was is off by %.2f", a, b)
	}
}

type tally struct{ n, abs, bias, within, hit, miss, false [25]float64 }

func (c *tally) add(o *tally) {
	for i := range 25 {
		c.n[i] += o.n[i]
		c.abs[i] += o.abs[i]
		c.bias[i] += o.bias[i]
		c.within[i] += o.within[i]
		c.hit[i] += o.hit[i]
		c.miss[i] += o.miss[i]
		c.false[i] += o.false[i]
	}
}
func (c *tally) mae(h int) float64 { return c.abs[h] / c.n[h] }

type realStation struct {
	road     Road
	readings []Reading
	lamp     map[time.Time][]Weather // by when it was made
	falls    map[time.Time]map[time.Time]float64
}

func loadReal(t *testing.T, dir string, f []string) *realStation {
	s := &realStation{lamp: map[time.Time][]Weather{}, falls: map[time.Time]map[time.Time]float64{}}
	s.road.Lat, _ = strconv.ParseFloat(f[1], 64)
	s.road.Lon, _ = strconv.ParseFloat(f[2], 64)
	s.road.Concrete = true
	read := func(kind string, row func(get func(string) string)) {
		b, err := os.Open(filepath.Join(dir, kind+"_"+f[0]+".csv"))
		if err != nil {
			t.Error(err)
			return
		}
		defer b.Close()
		r := csv.NewReader(b)
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil || len(rows) == 0 {
			t.Errorf("%s %s: %v", kind, f[0], err)
			return
		}
		for _, line := range rows[1:] {
			row(func(name string) string {
				if i := slices.Index(rows[0], name); i >= 0 && i < len(line) {
					return strings.TrimSpace(line[i])
				}
				return ""
			})
		}
	}
	num := func(s string) *float64 {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return &v
		}
		return nil
	}
	celsius := func(s string) *float64 {
		if v := num(s); v != nil && *v > -60 {
			return ptr((*v - 32) / 1.8)
		}
		return nil
	}
	knots := func(s string) *float64 {
		if v := num(s); v != nil {
			return ptr(*v * 0.514444)
		}
		return nil
	}
	at := func(s string) time.Time {
		t, err := time.Parse("2006-01-02 15:04:05", s)
		if err != nil {
			t, _ = time.Parse("2006-01-02 15:04", s)
		}
		return t
	}
	words := map[string]string{"Dry": Dry, "Ice Warning": Ice, "Ice Watch": Wet, "Trace Moisture": Moist, "Moist": Moist, "Wet": Wet, "Chemical Wet": Wet}
	read("rwis", func(get func(string) string) {
		s.readings = append(s.readings, Reading{Time: at(get("obtime")), Air: celsius(get("tmpf")), Dew: celsius(get("dwpf")), Wind: knots(get("sknt")),
			Road: celsius(get("tfs0")), Condition: words[get("tfs0_text")]})
	})
	sky := map[string]float64{"CLR": 0, "SKC": 0, "FEW": 0.2, "SCT": 0.45, "BKN": 0.8, "OVC": 1, "VV": 1, "CL": 0, "FW": 0.2, "SC": 0.45, "BK": 0.8, "OV": 1}
	clouds := func(names ...string) *float64 {
		v := -1.0
		for _, n := range names {
			if c, ok := sky[n]; ok {
				v = max(v, c)
			}
		}
		if v < 0 {
			return nil
		}
		return &v
	}
	read("asos", func(get func(string) string) {
		r := Reading{Time: at(get("valid")), Cloud: clouds(get("skyc1"), get("skyc2"), get("skyc3"))}
		if r.Time.Minute() > 45 { // the hour's amount comes with the regular report
			r.Precip = ptr(0)
			if v := num(get("p01m")); v != nil {
				r.Precip = v
			}
			snowing := strings.Contains(get("wxcodes"), "SN")
			r.Snowing = &snowing
		}
		s.readings = append(s.readings, r)
	})
	slices.SortStableFunc(s.readings, func(a, b Reading) int { return a.Time.Compare(b.Time) })
	read("LAV", func(get func(string) string) {
		w := Weather{Time: at(get("ftime"))}
		air, dew, wind, cloud := celsius(get("tmp")), celsius(get("dpt")), knots(get("wsp")), clouds(get("cld"))
		if air == nil || dew == nil || wind == nil || cloud == nil {
			return
		}
		w.Air, w.Dew, w.Wind, w.Cloud = *air, *dew, *wind, *cloud
		if v := num(get("pos")); v != nil {
			w.Snow = ptr(*v / 100)
		}
		s.lamp[at(get("runtime"))] = append(s.lamp[at(get("runtime"))], w)
	})
	read("NBS", func(get func(string) string) {
		made := at(get("runtime"))
		if v := num(get("q06")); v != nil {
			if s.falls[made] == nil {
				s.falls[made] = map[time.Time]float64{}
			}
			for h := range 6 {
				s.falls[made][at(get("ftime")).Add(-time.Duration(h)*time.Hour)] = *v * 25.4 / 100 / 6
			}
		}
	})
	return s
}

func (s *realStation) compare(step int) map[string]*tally {
	out := map[string]*tally{"persistence": {}, "station alone": {}, "forecast": {}, "known weather": {}}
	window := func(from, to time.Time) []Reading {
		by := func(r Reading, t time.Time) int { return r.Time.Compare(t) }
		i, _ := slices.BinarySearchFunc(s.readings, from, by)
		j, _ := slices.BinarySearchFunc(s.readings, to.Add(time.Second), by)
		return s.readings[i:j]
	}
	from, to := time.Date(2024, 12, 1, 1, 0, 0, 0, time.UTC), time.Date(2025, 2, 28, 0, 0, 0, 0, time.UTC)
	// The model was tuned on the first part, so only the second says how good it is.
	const tuned = 45 * 24 * time.Hour
	if os.Getenv("ROAD_PART") == "tune" {
		to = from.Add(tuned)
	} else {
		from = from.Add(tuned)
	}
	for now := from; now.Before(to); now = now.Add(time.Duration(step) * time.Hour) {
		past := window(now.Add(-72*time.Hour), now)
		after := newSeen(s.road, window(now.Add(-Replay), now.Add(26*time.Hour)), now)
		told := slices.Clone(s.lamp[now.Add(-time.Hour)])
		for i := range told {
			told[i].Precip = s.falls[now.Add(-6*time.Hour)][told[i].Time]
		}
		var known []Weather
		for h := range 25 {
			at := now.Add(time.Duration(h) * time.Hour)
			w := after.weather(at)
			w.Precip = or(after.precip.at(at.Add(-6*time.Minute)), 0)
			known = append(known, w)
		}
		for name, weather := range map[string][]Weather{"station alone": nil, "forecast": told, "known weather": known} {
			if name == "forecast" && len(told) == 0 {
				continue
			}
			f, err := Make(Input{Road: s.road, Now: now, Readings: past, Weather: weather})
			if err != nil {
				continue
			}
			for h, x := range f.Hours {
				at := now.Add(time.Duration(h) * time.Hour)
				road := after.road.at(at)
				if math.IsNaN(road) {
					continue
				}
				c := out[name]
				c.count(h, x.Road, road)
				if road >= x.RoadRange[0]-0.05 && road <= x.RoadRange[1]+0.05 {
					c.within[h]++
				}
				if name == "forecast" {
					out["persistence"].count(h, f.Hours[0].Road, road)
				}
			}
		}
	}
	return out
}

// count takes a road temperature that was forecast and the one that came.
//
// What the sensors say lies on the road is not compared: of these five
// stations two never report ice in the whole winter, and one does on nearly
// every cold night, wet or dry.
func (c *tally) count(h int, said, was float64) {
	c.n[h]++
	c.abs[h] += math.Abs(said - was)
	c.bias[h] += said - was
	switch {
	case said <= 0 && was <= 0:
		c.hit[h]++
	case said <= 0:
		c.false[h]++
	case was <= 0:
		c.miss[h]++
	}
}
