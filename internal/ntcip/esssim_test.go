package ntcip_test

import (
	"fmt"
	"math"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/esssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// simStation is a simulated weather station that follows its version of NTCIP
// 1204 strictly and shares no code with this package, unlike Server.
func simStation(t *testing.T, cfg esssim.Config) (*esssim.Station, *ntcip.Client) {
	t.Helper()
	s, err := esssim.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	c := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: time.Second})
	t.Cleanup(func() { c.Close() })
	return s, c
}

func eachStation(t *testing.T, f func(t *testing.T, cfg esssim.Config)) {
	for _, cfg := range []esssim.Config{{}, {FirstEdition: true}, {Version: 2}, {Version: 2, Older: true}, {Version: 3}, {Version: 4}, {Version: 4, Older: true}} {
		t.Run(fmt.Sprintf("version %d older %v first edition %v", max(1, cfg.Version), cfg.Older, cfg.FirstEdition), func(t *testing.T) { f(t, cfg) })
	}
}

func readStation(t *testing.T, c *ntcip.Client) map[string]any {
	t.Helper()
	v, errs := c.ReadWeather()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return v
}

func wantValues(t *testing.T, got, want map[string]any) {
	t.Helper()
	for k, w := range want {
		g := got[k]
		if x, ok := w.(float64); ok {
			if y, ok := g.(float64); ok && math.Abs(x-y) < 0.051 {
				continue
			}
		}
		if g != w {
			t.Errorf("%s is %v, want %v", k, g, w)
		}
	}
}

func stationDo(t *testing.T, s *esssim.Station, actions ...esssim.Action) {
	t.Helper()
	for _, a := range actions {
		if err := s.Do(a); err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
	}
}

func TestStrictStation(t *testing.T) {
	eachStation(t, func(t *testing.T, cfg esssim.Config) {
		cfg.Weather = "snow"
		s, c := simStation(t, cfg)
		stationDo(t, s, esssim.Action{Do: "skip", Value: 180})
		for what, v := range map[string]float64{"temperature": -4.2, "humidity": 80, "pressure": 1013.2, "visibility": 1500, "windSpeed": 6, "windDirection": 90, "precipitation": 1.8} {
			stationDo(t, s, esssim.Action{Do: "set", Text: what, Value: v})
		}
		v, st := readStation(t, c), s.State()
		road := st.Road[0]
		wantValues(t, v, map[string]any{"temperature": -4.2, "humidity": 80.0, "pressure": 1013.2, "visibility": 1500.0, "dewpoint": st.Dewpoint,
			"wind_avg_speed": st.Average, "wind_gust": st.Gust, "precipitation": true, "precipitation_type": "snow_slight", "precipitation_rate": 1.8, "precipitation_1h": st.Fallen,
			"snow_depth": math.Round(st.Snow), "pavement1.surface_temperature": road.Surface, "pavement1.freeze_point": road.FreezePoint, "faults": "", "cloud_situation": v["cloud_situation"]})
		if d, _ := v["wind_avg_direction"].(float64); math.Abs(d-st.Direction) > 1 {
			t.Errorf("wind from %v, want %v", d, st.Direction)
		}
		for _, k := range []string{"wind_speed", "wind_direction", "wind_gust_direction", "wet_bulb", "temperature_min", "temperature_max", "precipitation_24h", "precipitation_start", "snowfall_rate",
			"solar_radiation", "water_level", "co", "pm10", "pavement2.surface_temperature", "pavement1.condition", "pavement1.temperature", "pavement1.salinity", "pavement1.water_depth",
			"pavement1.black_ice", "subsurface1.temperature", "subsurface1.moisture"} {
			if _, ok := v[k]; !ok && !(k == "solar_radiation" && cfg.Version == 0) {
				t.Errorf("no %s", k)
			}
		}
		// What only some versions have.
		for k, since := range map[string]int{"door_open": 2, "battery": 2, "line_voltage": 2, "sprayer_mode": 2, "pavement1.conductivity": 2, "co2": 4, "o3": 4, "pm25": 4, "cloud_cover": 4,
			"pavement1.friction": 4, "pavement1.forecast": 4, "water_level_warning": 4} {
			if _, ok := v[k]; ok != (max(1, cfg.Version) >= since) {
				t.Errorf("%s is %v", k, v[k])
			}
		}
		for k := range v {
			if strings.HasSuffix(k, "_2") {
				t.Errorf("a second sensor: %s", k)
			}
		}
		if m := v["subsurface1.moisture"]; m != nil && (m.(float64) < 10 || m.(float64) > 80) {
			t.Errorf("moisture is %v", m)
		}
	})
}

func TestStationFaults(t *testing.T) {
	eachStation(t, func(t *testing.T, cfg esssim.Config) {
		s, c := simStation(t, cfg)
		stationDo(t, s, esssim.Action{Do: "sensor", Text: "temperature"}, esssim.Action{Do: "road", Index: 2, Value: 4}, esssim.Action{Do: "subsurface", Index: 1, Value: 3})
		v := readStation(t, c)
		for _, k := range []string{"temperature", "temperature_min", "pavement2.surface_temperature", "pavement2.water_depth", "subsurface1.temperature", "subsurface1.moisture"} {
			if x, ok := v[k]; ok {
				t.Errorf("%s = %v from a broken sensor", k, x)
			}
		}
		faults := strings.Split(v["faults"].(string), "\n")
		for _, want := range []string{"Temperature sensor 1: no reading", "Road sensor 2 (Bridge deck, lane 1): cut cable", "Subsurface sensor 1 (Below lane 1, probe 1): no response"} {
			if !slices.Contains(faults, want) {
				t.Errorf("%q is not in %q", want, faults)
			}
		}
		if cfg.Version < 2 {
			return
		}
		stationDo(t, s, esssim.Action{Do: "linePower"}, esssim.Action{Do: "door", On: true}, esssim.Action{Do: "tank", Value: 3})
		v = readStation(t, c)
		if f := v["faults"].(string); !strings.Contains(f, "no line power") || !strings.Contains(f, "Sprayer: tank low") || v["door_open"] != true {
			t.Errorf("faults are %q, the door %v", f, v["door_open"])
		}
	})
}

func TestStationWithMoreOrLess(t *testing.T) {
	s, c := simStation(t, esssim.Config{Version: 3, Wind: 2, Temperature: 3, Road: 3, Subsurface: -1})
	stationDo(t, s, esssim.Action{Do: "set", Text: "temperature", Value: 10})
	v := readStation(t, c)
	wantValues(t, v, map[string]any{"temperature": 10.0, "temperature_2": 9.7, "temperature_3": 9.4})
	if v["wind_avg_speed_2"] == nil || v["pavement3.surface_temperature"] == nil || v["subsurface1.temperature"] != nil {
		t.Errorf("read %v", v)
	}
	_, c = simStation(t, esssim.Config{Basic: true, Wind: -1, Road: -1, Subsurface: -1})
	v = readStation(t, c)
	if v["temperature"] == nil || v["wind_speed"] != nil || v["faults"] != "" {
		t.Errorf("a basic station reads %v", v)
	}
}

func TestStationAttributes(t *testing.T) {
	eachStation(t, func(t *testing.T, cfg esssim.Config) {
		_, c := simStation(t, cfg)
		a, err := c.WeatherAttributes()
		if err != nil {
			t.Fatal(err)
		}
		info, _ := a["station"].(ntcip.WeatherInfo)
		if info.Description != "Simulated station, mile 216" || info.Category != "permanent" || a["latitude"] != 39.6796 || a["longitude"] != -105.8972 || *info.Elevation != 3446 {
			t.Errorf("described as %+v at %v, %v", info, a["latitude"], a["longitude"])
		}
		if len(info.Road) != 2 || info.Road[1] != (ntcip.RoadInfo{Location: "Bridge deck, lane 1", Surface: "concrete bridge"}) || len(info.Subsurface) != 1 || *info.Subsurface[0].Depth != 43 {
			t.Errorf("its sensors are %+v, %+v", info.Road, info.Subsurface)
		}
		if info.Sprayer != (cfg.Version > 1) || len(info.Equipment) < 5 || !strings.HasPrefix(info.Equipment[0], "SignalsMesh smess") {
			t.Errorf("it has %+v", info)
		}
		if a, err := c.WeatherAttributes(); a != nil || err != nil {
			t.Errorf("again: %v, %v", a, err)
		}
	})
}

func TestMobileStation(t *testing.T) {
	for _, cfg := range []esssim.Config{{Mobile: true}, {Mobile: true, FirstEdition: true}, {Mobile: true, Version: 4, Older: true}} {
		_, c := simStation(t, cfg)
		v := readStation(t, c)
		speed, _ := v["vehicle_speed"].(float64)
		if speed < 50 || v["vehicle_bearing"] == nil || v["odometer"] == nil || v["friction"] == nil || v["treatment_amount"] != 40.0 {
			t.Errorf("%+v: read %v", cfg, v)
		}
		if lat, _ := v["latitude"].(float64); math.Abs(lat-39.68) > 0.1 {
			t.Errorf("at %v", v["latitude"])
		}
		if a, _ := c.WeatherAttributes(); a["latitude"] != nil {
			t.Error("a truck has a fixed place")
		}
	}
}

func TestSprayer(t *testing.T) {
	for _, version := range []int{2, 3, 4} {
		s, c := simStation(t, esssim.Config{Version: version, Weather: "clear"})
		if v := readStation(t, c); v["sprayer_mode"] != "manual" || v["spraying"] != false || v["sprayings"] != 0.0 {
			t.Errorf("version %d: %v", version, v)
		}
		if err := c.Spray(); err != nil {
			t.Fatal(err)
		}
		if v := readStation(t, c); v["spraying"] != true || v["sprayings"] != 1.0 || v["last_sprayed"] == nil {
			t.Errorf("version %d while it sprays: %v", version, v)
		}
		if err := c.SetSprayerMode("off"); err != nil || s.State().Mode != "off" {
			t.Errorf("mode %s, %v", s.State().Mode, err)
		}
		if err := c.Spray(); err == nil || !strings.Contains(err.Error(), "switched off") {
			t.Errorf("spraying when off: %v", err)
		}
		if c.SetSprayerMode("full") == nil {
			t.Error("took a mode that is none")
		}
		stationDo(t, s, esssim.Action{Do: "sprayerWorks"})
		c.SetSprayerMode("automatic")
		if err := c.Spray(); err == nil || !strings.Contains(err.Error(), "generic error") {
			t.Errorf("a broken sprayer: %v", err)
		}
	}
	_, c := simStation(t, esssim.Config{})
	if err := c.Spray(); err == nil || !strings.Contains(err.Error(), "no road sprayer") {
		t.Errorf("version 1: %v", err)
	}
}

// Whatever a version calls it, ice on the road is one stream to watch.
func TestRoadIce(t *testing.T) {
	eachStation(t, func(t *testing.T, cfg esssim.Config) {
		cfg.Weather = "clear"
		s, c := simStation(t, cfg)
		stationDo(t, s, esssim.Action{Do: "set", Text: "temperature", Value: 15}, esssim.Action{Do: "set", Text: "road", Value: 14.5})
		v := readStation(t, c)
		wantValues(t, v, map[string]any{"road_icy": false, "road_ice_risk": false, "road_surface_min": 14.5, "fault_count": 0.0})
		stationDo(t, s, esssim.Action{Do: "weather", Text: "freezing rain"}, esssim.Action{Do: "skip", Value: 60})
		wantValues(t, readStation(t, c), map[string]any{"road_icy": true, "road_ice_risk": true})
		stationDo(t, s, esssim.Action{Do: "road", Index: 1, Value: 3}, esssim.Action{Do: "road", Index: 2, Value: 3})
		if v := readStation(t, c); v["fault_count"].(float64) < 2 || v["road_icy"] == true || v["road_surface_min"] != nil {
			t.Errorf("with broken sensors: %v", v)
		}
	})
}
