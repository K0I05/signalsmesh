package esssim

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var pageHTML []byte

// Web serves a page that shows the stations and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(stations []*Station, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/stations", func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			Name    string `json:"name"`
			Address string `json:"address"`
			Version int    `json:"version"`
		}
		list := []entry{}
		for i, s := range stations {
			list = append(list, entry{s.name(), addresses[i], s.cfg.Version})
		}
		reply(w, list)
	})
	station := func(w http.ResponseWriter, r *http.Request) *Station {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || n > len(stations) {
			http.Error(w, "no such station", http.StatusNotFound)
			return nil
		}
		return stations[n-1]
	}
	mux.HandleFunc("GET /api/stations/{n}", func(w http.ResponseWriter, r *http.Request) {
		if s := station(w, r); s != nil {
			reply(w, s.State())
		}
	})
	mux.HandleFunc("GET /api/stations/{n}/events", func(w http.ResponseWriter, r *http.Request) {
		if s := station(w, r); s != nil {
			s.stream(w, r)
		}
	})
	mux.HandleFunc("POST /api/stations/{n}/actions", func(w http.ResponseWriter, r *http.Request) {
		s := station(w, r)
		if s == nil {
			return
		}
		var a Action
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err == nil {
			err = json.Unmarshal(b, &a)
		}
		if err == nil {
			err = s.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, s.State())
	})
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localOnly && !isLocal(r.Host) {
			http.Error(w, "open this page by localhost or 127.0.0.1", http.StatusForbidden)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func isLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && a.IsLoopback() || host == "[::1]"
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Station) name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Name
}

// Road is what a road sensor sees, for the web page.
type Road struct {
	Location    string  `json:"location"`
	Surface     float64 `json:"surface"`
	FreezePoint float64 `json:"freezePoint"`
	Water       float64 `json:"water"` // mm
	Ice         float64 `json:"ice"`
	Snow        float64 `json:"snow"`
	Salt        float64 `json:"salt"` // g/m2
	Condition   string  `json:"condition"`
	Error       int     `json:"error"`
	Bridge      bool    `json:"bridge"`
}

// Camera is one of the station's cameras for still pictures.
type Camera struct {
	Name   string `json:"name"`
	Works  bool   `json:"works"`
	Busy   bool   `json:"busy"`
	Latest string `json:"latest"`
}

// State is how the station and the weather are now.
type State struct {
	Name          string   `json:"name"`
	Version       int      `json:"version"` // of NTCIP 1204
	Mobile        bool     `json:"mobile"`
	Online        bool     `json:"online"`
	PowerOn       bool     `json:"powerOn"`
	Communicating bool     `json:"communicating"`
	Weather       string   `json:"weather"`
	Weathers      []string `json:"weathers"`
	Now           air      `json:"now"`
	Aim           air      `json:"aim"`
	Falls         string   `json:"falls"`
	Dewpoint      float64  `json:"dewpoint"`
	Average       float64  `json:"average"` // wind over two minutes
	Direction     float64  `json:"direction"`
	Gust          float64  `json:"gust"`
	Fallen        float64  `json:"fallen"` // mm in the last hour
	Snow          float64  `json:"snow"`   // cm beside the road
	Sun           float64  `json:"sun"`    // W/m2
	Level         float64  `json:"level"`  // cm of water in the creek
	Road          []Road   `json:"road"`
	Subsurface    []int    `json:"subsurface"` // the error of each
	Sensors       []string `json:"sensors"`    // the kinds that can fail
	Failed        []string `json:"failed"`
	Door          bool     `json:"door"`
	LinePower     bool     `json:"linePower"`
	Battery       float64  `json:"battery"`
	Loss          int      `json:"loss"` // percent
	DelayMS       int      `json:"delayMs"`
	Clock         string   `json:"clock"`
	Latitude      float64  `json:"latitude"`
	Longitude     float64  `json:"longitude"`
	Speed         float64  `json:"speed"`
	HasSprayer    bool     `json:"hasSprayer"`
	Mode          string   `json:"mode"`
	Spraying      bool     `json:"spraying"`
	SprayerWorks  bool     `json:"sprayerWorks"`
	Tank          float64  `json:"tank"`
	Sprayings     int      `json:"sprayings"`
	Cameras       []Camera `json:"cameras"`
}

// State returns the station's state as it is now.
func (s *Station) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	return s.state()
}

func tenth(f float64) float64 { return math.Round(10*f) / 10 }

var fallNames = []string{"nothing", "something", "snow", "rain", "freezing rain"}

func (s *Station) state() State {
	_, avg, peak := s.wind()
	w := s.now
	for _, p := range []*float64{&w.Temperature, &w.Humidity, &w.WindSpeed, &w.WindDirection, &w.Pressure, &w.Precipitation, &w.Cloud} {
		*p = tenth(*p)
	}
	w.Visibility = math.Round(w.Visibility)
	t := &s.treat
	st := State{Name: s.cfg.Name, Version: s.cfg.Version, Mobile: s.cfg.Mobile, Online: s.online(), PowerOn: !s.power.off, Communicating: !s.silent,
		Weather: s.weather, Weathers: append([]string{"changing"}, weatherNames...), Now: w, Aim: s.aim, Falls: fallNames[s.falls()],
		Dewpoint: tenth(s.dewpoint()), Average: tenth(avg.speed), Direction: math.Round(avg.direction), Gust: tenth(peak.speed),
		Fallen: tenth(s.fallen(60)), Snow: tenth(s.adjacentSnow), Sun: math.Round(s.solar()), Level: math.Round(s.level),
		Road: []Road{}, Subsurface: []int{}, Sensors: s.canFail(), Failed: []string{}, Door: s.door, LinePower: !s.noLine, Battery: math.Ceil(s.battery),
		Loss: s.drop, DelayMS: int(s.delay / time.Millisecond), Clock: s.utc().Add(time.Duration(s.zone) * time.Second).Format("2006-01-02 15:04:05"),
		Latitude: s.latitude, Longitude: s.longitude, Speed: math.Round(s.vehicleSpeed()),
		HasSprayer: s.sprays(), Mode: []string{"", "off", "manual", "automatic"}[t.mode], Spraying: t.sprayer == active, SprayerWorks: !t.broken,
		Tank: math.Round(t.tank), Sprayings: int(t.on), Cameras: []Camera{}}
	for _, r := range s.road {
		sound := *r
		sound.fault = 2 // the page shows the road itself
		st.Road = append(st.Road, Road{r.location, tenth(r.surface), tenth(r.freezePoint()), math.Round(100*r.water) / 100, math.Round(100*r.ice) / 100,
			tenth(r.snow), tenth(r.salt), strings.ToLower(spaced(enumerations["pavementSensorSurfaceCondition"][sound.condition()])), r.fault, r.bridge})
	}
	for _, p := range s.sub {
		st.Subsurface = append(st.Subsurface, p.fault)
	}
	for _, name := range sensorKinds {
		if s.failed[name] {
			st.Failed = append(st.Failed, name)
		}
	}
	if s.pictures() {
		for _, c := range s.cameras {
			st.Cameras = append(st.Cameras, Camera{c.description, !c.broken, !c.until.IsZero(), c.last})
		}
	}
	return st
}

func (s *Station) pictures() bool { return s.cfg.Version > 1 && !s.cfg.Basic }

// canFail lists the kinds of sensor the station has.
func (s *Station) canFail() []string {
	out := []string{}
	for _, name := range sensorKinds {
		has := !s.cfg.Basic || !slices.Contains([]string{"visibility", "radiation", "air quality", "water level"}, name)
		if name == "wind" && s.cfg.Wind == 0 || (name == "temperature" || name == "humidity") && s.cfg.Temperature == 0 || !has {
			continue
		}
		out = append(out, name)
	}
	return out
}

// spaced turns chemicallyWet into chemically Wet.
func spaced(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// Action is something a person does to the simulated station, or that
// befalls it.
type Action struct {
	Do    string  `json:"do"`
	On    bool    `json:"on"`
	Value float64 `json:"value"`
	Text  string  `json:"text"`
	Index int     `json:"index"` // of a road or subsurface sensor or a camera, from 1
}

// Do carries out an action:
//
//	weather (text: changing or one of the kinds), set (text: a measure such as windSpeed, value)
//	power, communications, linePower, sprayerWorks (on: working)
//	door (on: open), sensor (text: its kind; on: working), camera (index; on: working)
//	road, subsurface (index, value: the standard's error code, 2 for none)
//	mode (text: off, manual, automatic), spray, tank (value: percent)
//	reset, skip (value: minutes), loss (percent), delay (ms)
func (s *Station) Do(a Action) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	within := func(low, high float64) error {
		if !(a.Value >= low && a.Value <= high) {
			return fmt.Errorf("the value must be %g to %g", low, high)
		}
		return nil
	}
	index := func(n int) error {
		if a.Index < 1 || a.Index > n {
			return errors.New("there is no such sensor or camera")
		}
		return nil
	}
	var err error
	switch a.Do {
	case "weather":
		if _, ok := weathers[a.Text]; !ok && a.Text != "changing" {
			return fmt.Errorf("no such weather: %q", a.Text)
		}
		s.setWeather(a.Text)
	case "set":
		return s.set(a.Text, a.Value)
	case "power":
		if s.power.off = !a.On; a.On {
			s.boot()
		}
	case "communications":
		s.silent = !a.On
	case "linePower":
		s.noLine = !a.On
	case "door":
		s.door = a.On
	case "sensor":
		if !slices.Contains(s.canFail(), a.Text) {
			return fmt.Errorf("the station has no %q sensor", a.Text)
		}
		if delete(s.failed, a.Text); !a.On {
			s.failed[a.Text] = true
		}
	case "camera":
		if !s.pictures() {
			return errors.New("the station has no cameras")
		}
		if err = index(len(s.cameras)); err == nil {
			s.cameras[a.Index-1].broken = !a.On
		}
	case "road":
		if err = errors.Join(index(len(s.road)), within(1, 6)); err == nil {
			s.road[a.Index-1].fault = int(a.Value)
		}
	case "subsurface":
		if err = errors.Join(index(len(s.sub)), within(1, 5)); err == nil {
			s.sub[a.Index-1].fault = int(a.Value)
		}
	case "mode", "spray", "sprayerWorks", "tank":
		if !s.sprays() {
			return errors.New("the station has no sprayer")
		}
		switch a.Do {
		case "mode":
			n := slices.Index([]string{"", "off", "manual", "automatic"}, a.Text)
			if n < 1 {
				return errors.New("the mode is off, manual or automatic")
			}
			if s.treat.mode = n; n == modeOff {
				s.stopSpraying()
			}
		case "spray":
			s.spray()
		case "sprayerWorks":
			s.treat.broken = !a.On
		case "tank":
			if err = within(0, 100); err == nil {
				s.treat.tank = a.Value
			}
		}
	case "reset":
		s.started = s.clock()
		s.boot()
	case "skip":
		if err = within(1, 1440); err == nil {
			s.skip += time.Duration(a.Value * float64(time.Minute))
		}
	case "loss":
		if err = within(0, 100); err == nil {
			s.drop = int(a.Value)
		}
	case "delay":
		if err = within(0, 60000); err == nil {
			s.delay = time.Duration(a.Value) * time.Millisecond
		}
	default:
		return fmt.Errorf("no such action: %q", a.Do)
	}
	s.advance()
	return err
}

// set makes one measure of the weather what a person wants. The others
// stay as they were heading, and the weather no longer changes by itself.
func (s *Station) set(what string, v float64) error {
	m, ok := map[string]struct {
		now, aim  *float64
		low, high float64
	}{
		"temperature":   {&s.now.Temperature, &s.aim.Temperature, -60, 60},
		"humidity":      {&s.now.Humidity, &s.aim.Humidity, 1, 100},
		"windSpeed":     {&s.now.WindSpeed, &s.aim.WindSpeed, 0, 80},
		"windDirection": {&s.now.WindDirection, &s.aim.WindDirection, 0, 360},
		"pressure":      {&s.now.Pressure, &s.aim.Pressure, 500, 1100},
		"visibility":    {&s.now.Visibility, &s.aim.Visibility, 10, 100000},
		"precipitation": {&s.now.Precipitation, &s.aim.Precipitation, 0, 200},
		"cloud":         {&s.now.Cloud, &s.aim.Cloud, 0, 8},
		"level":         {&s.level, &s.level, 0, 1000},
	}[what]
	if ok {
		if !(v >= m.low && v <= m.high) {
			return fmt.Errorf("the value must be %g to %g", m.low, m.high)
		}
		*m.now, *m.aim = v, v
		if s.weather == "changing" {
			s.weather = "" // as set by hand
		}
		return nil
	}
	if s.road == nil || what != "road" {
		return fmt.Errorf("no such measure: %q", what)
	}
	if !(v >= -60 && v <= 90) {
		return errors.New("the value must be -60 to 90")
	}
	for _, r := range s.road {
		r.surface = v
	}
	return nil
}

// stream sends new exchanges, and the state when it changes, as server-sent
// events.
func (s *Station) stream(w http.ResponseWriter, r *http.Request) {
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	seq := 0
	var lastState []byte
	for {
		s.mu.Lock()
		s.advance()
		log := []Exchange{}
		for _, e := range s.log {
			if e.Seq > seq {
				log = append(log, e)
			}
		}
		state, _ := json.Marshal(s.state())
		s.mu.Unlock()
		msg := map[string]any{}
		if len(log) > 0 {
			msg["log"], seq = log, log[len(log)-1].Seq
		}
		if string(state) != string(lastState) {
			msg["state"], lastState = json.RawMessage(state), state
		}
		if len(msg) > 0 {
			b, _ := json.Marshal(msg)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			if out.Flush() != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
