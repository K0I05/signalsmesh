// Package esssim is a simulated environmental sensor station (a road
// weather station) that speaks NTCIP 1204 over SNMP: version 1, which most
// stations in the field follow, or version 2, 3 or 4. Its weather changes by
// itself or as told, the road below it gets wet, freezes and is treated, and
// a web page shows it all and breaks its sensors.
//
// It shares no code with package ntcip, the client that reads stations, on
// purpose: a misreading of the standard in one shows up as a disagreement
// with the other.
package esssim

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Config is what kind of station it is. The zero value of a field gives
// its default.
type Config struct {
	Name    string // default "station-1"
	Version int    // of NTCIP 1204: 1 (the default) to 4
	// FirstEdition is a version 1 station from before the amendment of
	// September 1998, which gave the location, category and description
	// other numbers.
	FirstEdition bool
	// Basic is a station with only what the standard asks of a simple one.
	Basic bool
	// Older keeps the objects that Version calls deprecated, as stations do
	// that also serve older software.
	Older bool
	// Mobile is a station on a truck that drives around and spreads salt.
	Mobile bool
	// How many sensors: default 1 for wind and temperature, 2 in the road
	// and 1 below it. -1 for none.
	Wind, Temperature, Road, Subsurface int
	NoSprayer                           bool // versions 2 to 4 have one, unless mobile or basic
	Weather                             string
	Latitude, Longitude                 float64 // default a pass in the Rocky Mountains

	Community      string // default public
	WriteCommunity string // default Community
	V2c            bool   // also answer SNMP version 2c
	MaxPacket      int    // largest answer in bytes; default 1472

	BootTime time.Duration // default 3s
}

func (c *Config) fill() error {
	if c.Name == "" {
		c.Name = "station-1"
	}
	if c.Version == 0 {
		c.Version = 1
	}
	if c.Version < 1 || c.Version > 4 {
		return errors.New("the version must be 1 to 4")
	}
	if c.FirstEdition && c.Version != 1 {
		return errors.New("only version 1 has a first edition")
	}
	if c.Weather == "" {
		c.Weather = "changing"
	}
	if _, ok := weathers[c.Weather]; !ok && c.Weather != "changing" {
		return fmt.Errorf("the weather must be changing, %s, not %q", strings.Join(weatherNames, ", "), c.Weather)
	}
	for _, n := range []struct {
		p    *int
		def  int
		what string
	}{{&c.Wind, 1, "wind"}, {&c.Temperature, 1, "temperature"}, {&c.Road, 2, "road"}, {&c.Subsurface, 1, "subsurface"}} {
		switch {
		case *n.p == 0:
			*n.p = n.def
		case *n.p == -1:
			*n.p = 0
		case *n.p < 0 || *n.p > 32:
			return fmt.Errorf("a station has at most 32 %s sensors", n.what)
		}
	}
	if c.Version == 1 && c.Wind > 1 {
		return errors.New("a version 1 station has room for one wind sensor")
	}
	if c.Latitude == 0 && c.Longitude == 0 {
		c.Latitude, c.Longitude = 39.6796, -105.8972
	}
	if c.Latitude < -90 || c.Latitude > 90 || c.Longitude < -180 || c.Longitude > 180 {
		return errors.New("there is no such latitude and longitude")
	}
	if c.Community == "" {
		c.Community = "public"
	}
	if c.WriteCommunity == "" {
		c.WriteCommunity = c.Community
	}
	if c.MaxPacket == 0 {
		c.MaxPacket = 1472
	}
	if c.MaxPacket < 484 || c.MaxPacket > 65000 {
		return errors.New("the largest packet must be 484 to 65000 bytes")
	}
	if c.BootTime == 0 {
		c.BootTime = 3 * time.Second
	}
	return nil
}

// roadSensor is a sensor in the pavement and the patch of road it sees.
type roadSensor struct {
	location           string
	kind               int // essPavementType
	elevation          int
	exposure           int
	module             int
	latitude, long     int
	camLat, camLong    int // pavementMonitorLatitude and -Longitude
	fault              int // essPavementSensorError; 2 is none
	surface, below     float64
	water, ice, snow   float64 // mm, snow as the water in it
	salt               float64 // g/m2
	bridge             bool
	lastSpray, treated time.Time
}

type subSensor struct {
	location       string
	kind           int
	depth          int // cm
	module         int
	latitude, long int
	fault          int
	temperature    float64
	moisture       float64
}

// place is what version 4 keeps about where any other sensor is.
type place struct {
	height, latitude, longitude, module int
	location                            string
}

type camera struct {
	description, path, file string
	until                   time.Time // busy taking a picture
	fault                   int       // essSnapshotCameraError
	broken                  bool
	sequence                int
	last                    string
}

// product is a row of the treatment table.
type product struct{ kind, form, percent int }

// Kinds of sensor that can fail as a whole.
var sensorKinds = []string{"wind", "temperature", "humidity", "pressure", "precipitation", "visibility", "radiation", "air quality", "water level"}

// Station is a simulated station.
type Station struct {
	cfg Config

	mu      sync.Mutex
	started time.Time
	skip    time.Duration // how far its clock was moved on
	at      time.Time     // up to when the weather was worked out

	weather string // the one chosen, or changing
	now     air
	aim     air
	elapsed time.Duration // since the start, for the changing weather
	gusts   []gust
	minutes [1440]minute
	minute  int
	event   struct{ raining, began, ended time.Time }

	adjacentSnow float64 // cm
	level        float64 // of the stream beside the road, cm
	road         []*roadSensor
	sub          []*subSensor
	places       map[string]*place
	failed       map[string]bool

	treat struct {
		mode, state, sprayer, fault int
		duration                    int // ms
		until                       time.Time
		signals, on, off            uint32
		lastSignal, lastOn, lastOff int64
		detectors                   []byte
		tank                        float64 // percent
		products                    []product
		amount, width               int
		latitude, longitude, module int
		location                    string
		broken                      bool
	}
	cameras []*camera
	period  int // precipitationSensorPeriod, seconds
	warning int // waterLevelSensorWarningLevel, cm

	reference           string // waterLevelSensorReferencePoint
	description         string
	contact, site       string
	odometer, bearing   float64
	latitude, longitude float64
	offset              time.Duration // the station's clock, set by globalTime
	zone, daylight      int

	door, noLine bool
	battery      float64
	power        struct {
		off  bool
		back time.Time
	}
	silent   bool
	drop     int // percent of the requests that get lost
	delay    time.Duration
	tree     []*object
	log      []Exchange
	seq      int
	realTime func() time.Time
}

// New makes a station. It answers once Serve runs.
func New(c Config) (*Station, error) {
	if err := c.fill(); err != nil {
		return nil, err
	}
	s := &Station{cfg: c, realTime: time.Now, places: map[string]*place{}, failed: map[string]bool{}, battery: 100, level: 22,
		period: 1800, warning: 120, reference: "Top of the culvert floor", latitude: c.Latitude, longitude: c.Longitude, daylight: 2, bearing: 90}
	s.started = s.realTime()
	_, s.zone = s.started.Zone()
	s.description = "Simulated station, mile 216"
	if c.Mobile {
		s.description = "Simulated truck 7"
	}
	s.setWeather(c.Weather)
	s.now = s.aim
	lat, long := micro(c.Latitude), micro(c.Longitude)
	for i := range c.Road {
		r := &roadSensor{location: fmt.Sprintf("Lane %d, wheel track", i+1), kind: 3, exposure: 85, fault: 2,
			latitude: lat + 40*i, long: long - 30*i, camLat: lat, camLong: long}
		if i%2 == 1 {
			r.location, r.kind, r.exposure, r.bridge, r.elevation = fmt.Sprintf("Bridge deck, lane %d", i), 7, 95, true, 1
		}
		if c.Mobile {
			r.location, r.kind = "Under the truck", 2
		}
		r.surface = s.now.Temperature
		r.below = s.now.Temperature + 1
		s.road = append(s.road, r)
	}
	for i := range c.Subsurface {
		s.sub = append(s.sub, &subSensor{location: fmt.Sprintf("Below lane 1, probe %d", i+1), kind: 6, depth: 43 + 30*i, fault: 2,
			latitude: lat, long: long, temperature: 3, moisture: 24})
	}
	for name, height := range map[string]int{"wind": 10, "temperature": 2, "humidity": 2, "pressure": 2, "precipitation": 3, "visibility": 3, "radiation": 4, "air quality": 3, "water level": -2} {
		n := 1
		if name == "wind" {
			n = c.Wind
		} else if name == "temperature" {
			n = c.Temperature
		}
		for i := range n {
			p := &place{height: height + 2*i, latitude: lat, longitude: long, location: "On the mast"}
			if name == "water level" {
				p.location = "In the creek"
			}
			s.places[fmt.Sprintf("%s %d", name, i+1)] = p
		}
	}
	t := &s.treat
	t.mode, t.state, t.sprayer, t.fault, t.duration, t.tank = 2, 2, 2, 2, 5000, 80
	t.detectors, t.amount, t.width = []byte{0xff, 0xff, 0xff, 0xff}, 255, 255
	t.latitude, t.longitude, t.location = lat, long, "Bridge deck"
	if s.sprays() {
		t.products = []product{{12, 4, 100}} // liquid potassium acetate
	}
	if c.Mobile {
		t.products = []product{{8, 3, 90}, {6, 4, 10}} // prewet salt with water
		t.amount, t.width = 40, 4
	}
	for i := range 2 {
		s.cameras = append(s.cameras, &camera{description: []string{"North approach", "South approach"}[i],
			path: fmt.Sprintf("/snapshots/%d", i+1), file: "latest.jpg", fault: 1})
	}
	s.at = s.clock()
	s.settle()
	s.build()
	return s, nil
}

// sprays says whether the station has a fixed sprayer.
func (s *Station) sprays() bool {
	return s.cfg.Version > 1 && !s.cfg.Mobile && !s.cfg.NoSprayer && !s.cfg.Basic
}

func (s *Station) clock() time.Time { return s.realTime().Add(s.skip) }

// utc is the time by the station's own clock.
func (s *Station) utc() time.Time { return s.clock().Add(s.offset).UTC() }

func (s *Station) online() bool {
	return !s.power.off && !s.clock().Before(s.power.back) && s.battery > 0
}

func (s *Station) boot() { s.power.back = s.clock().Add(s.cfg.BootTime) }

func micro(deg float64) int { return int(deg*1e6 + 0.5*sign(deg)) }

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}
