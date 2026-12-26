package esssim

import (
	"math"
	"math/rand/v2"
	"time"
)

// air is the weather: temperature in °C, humidity in percent, wind in m/s
// and degrees, pressure in hPa, visibility in m, precipitation in mm of
// water an hour, and cloud in eighths of the sky.
type air struct {
	Temperature   float64 `json:"temperature"`
	Humidity      float64 `json:"humidity"`
	WindSpeed     float64 `json:"windSpeed"`
	WindDirection float64 `json:"windDirection"`
	Pressure      float64 `json:"pressure"`
	Visibility    float64 `json:"visibility"`
	Precipitation float64 `json:"precipitation"`
	Cloud         float64 `json:"cloud"`
	freezing      bool    // rain that freezes on the road
}

var weathers = map[string]air{
	"clear":         {9, 58, 3, 250, 1018, 20000, 0, 1, false},
	"rain":          {6, 95, 6, 200, 1002, 6000, 3.6, 8, false},
	"downpour":      {14, 97, 9, 220, 996, 1500, 25, 8, false},
	"freezing rain": {-2, 97, 4, 80, 1005, 3000, 1.4, 8, true},
	"snow":          {-4, 92, 5, 40, 1000, 900, 2.5, 8, false},
	"frost":         {-5, 97, 0.7, 20, 1028, 9000, 0, 0, false},
	"fog":           {2, 99, 0.8, 120, 1022, 140, 0, 6, false},
	"gale":          {7, 74, 20, 270, 985, 12000, 0, 6, false},
	"heat":          {34, 26, 2.5, 160, 1015, 30000, 0, 0, false},
}

var weatherNames = []string{"clear", "rain", "downpour", "freezing rain", "snow", "frost", "fog", "gale", "heat"}

// changing is the order in which the weather changes by itself, and how
// long each lasts.
var changing = []string{"clear", "rain", "freezing rain", "snow", "clear", "frost", "fog", "gale"}

const eachWeather = 10 * time.Minute

func (s *Station) setWeather(name string) {
	s.weather, s.elapsed = name, 0
	if name == "changing" {
		name = changing[0]
	}
	s.aim = weathers[name]
}

type gust struct {
	at               time.Time
	speed, direction float64
}

// minute is what the station remembers of a minute, for a day.
type minute struct {
	known         bool
	precipitation float64
	low, high     float64
	solar         float64 // W/m2
}

const stepTime = 5 * time.Second

// advance brings the station to the present.
func (s *Station) advance() {
	now := s.clock()
	for s.at.Add(stepTime).Before(now) {
		s.at = s.at.Add(stepTime)
		s.step(stepTime.Seconds())
	}
	s.treatment()
	for _, c := range s.cameras {
		if !c.until.IsZero() && !now.Before(c.until) {
			s.taken(c)
		}
	}
}

// settle fills the wind's memory, so that averages exist from the start.
func (s *Station) settle() {
	start := s.at
	for d := 10 * time.Minute; d > 0; d -= stepTime {
		s.at = start.Add(-d)
		s.blow()
	}
	s.at = start
	s.remember(0)
}

func near(v, aim, seconds, tau float64) float64 { return aim + (v-aim)*math.Exp(-seconds/tau) }

func (s *Station) step(dt float64) {
	d := time.Duration(dt * float64(time.Second))
	if s.elapsed += d; s.weather == "changing" {
		s.aim = weathers[changing[int(s.elapsed/eachWeather)%len(changing)]]
	}
	w, a := &s.now, s.aim
	w.Temperature = near(w.Temperature, a.Temperature, dt, 120)
	w.Humidity = near(w.Humidity, a.Humidity, dt, 90)
	w.WindSpeed = near(w.WindSpeed, a.WindSpeed, dt, 60)
	turn := math.Mod(a.WindDirection-w.WindDirection+540, 360) - 180
	w.WindDirection = math.Mod(w.WindDirection+turn*(1-math.Exp(-dt/60))+360, 360)
	w.Pressure = near(w.Pressure, a.Pressure, dt, 200)
	w.Visibility = near(w.Visibility, a.Visibility, dt, 60)
	w.Precipitation = near(w.Precipitation, a.Precipitation, dt, 40)
	if a.Precipitation == 0 && w.Precipitation < 0.05 {
		w.Precipitation = 0
	}
	w.Cloud, w.freezing = near(w.Cloud, a.Cloud, dt, 90), a.freezing || w.freezing && w.Precipitation > 0 && a.Precipitation == 0
	s.blow()
	fell := w.Precipitation * dt / 3600
	s.remember(fell)

	switch now := s.utc(); {
	case w.Precipitation > 0 && s.event.raining.IsZero():
		s.event.raining, s.event.began = now, now
	case w.Precipitation == 0 && !s.event.raining.IsZero():
		s.event.raining, s.event.ended = time.Time{}, now
	}
	if s.falls() == snows {
		s.adjacentSnow += fell // ten times as deep as the water in it
	} else if w.Temperature > 0 {
		s.adjacentSnow = max(0, s.adjacentSnow-w.Temperature*0.15*dt/3600)
	}
	s.level = near(s.level, 22, dt, 7200)
	if s.falls() != snows {
		s.level += fell * 6
	}
	for i, r := range s.road {
		s.wetAndFreeze(i, r, fell, dt)
	}
	for _, p := range s.sub {
		p.temperature = near(p.temperature, w.Temperature*0.5+2, dt, 36000)
		aim := 22.0
		if w.Precipitation > 0 && s.falls() != snows {
			aim = 60
		}
		p.moisture = near(p.moisture, aim, dt, 20000)
	}
	if s.noLine {
		s.battery = max(0, s.battery-dt/600)
	} else if s.battery < 100 {
		if s.battery == 0 {
			s.boot()
		}
		s.battery = min(100, s.battery+dt/60)
	}
	if s.cfg.Mobile {
		s.drive(dt)
	}
}

// drive goes round a circle of about 6 km at some 60 km/h.
func (s *Station) drive(dt float64) {
	m := s.vehicleSpeed() / 3.6 * dt
	s.odometer += m
	s.bearing = math.Mod(s.bearing+m/6000*360, 360)
	rad := s.bearing * math.Pi / 180
	s.latitude += m * math.Cos(rad) / 111320
	s.longitude += m * math.Sin(rad) / (111320 * math.Cos(s.latitude*math.Pi/180))
}

func (s *Station) vehicleSpeed() float64 {
	if !s.cfg.Mobile {
		return 0
	}
	return 60 + 8*math.Sin(float64(s.at.Unix())/45)
}

// blow adds a reading of the wind.
func (s *Station) blow() {
	v := s.now.WindSpeed
	speed := max(0, v*(1+0.18*rand.NormFloat64()))
	if v > 1 && rand.IntN(12) == 0 {
		speed = v * (1.35 + 0.25*rand.Float64())
	}
	direction := math.Mod(s.now.WindDirection+8*rand.NormFloat64()+720, 360)
	s.gusts = append(s.gusts, gust{s.at, speed, direction})
	for len(s.gusts) > 0 && s.at.Sub(s.gusts[0].at) >= 10*time.Minute {
		s.gusts = s.gusts[1:]
	}
}

// wind returns the wind now, its average over two minutes and the strongest
// gust in ten.
func (s *Station) wind() (now, avg, peak gust) {
	var x, y, sum float64
	n := 0
	for _, g := range s.gusts {
		if g.speed > peak.speed {
			peak = g
		}
		if s.at.Sub(g.at) < 2*time.Minute {
			sin, cos := math.Sincos(g.direction * math.Pi / 180)
			x, y, sum, n = x+sin, y+cos, sum+g.speed, n+1
		}
		now = g
	}
	if n > 0 {
		avg.speed = sum / float64(n)
		avg.direction = math.Mod(math.Atan2(x, y)*180/math.Pi+360, 360)
	}
	return now, avg, peak
}

func (s *Station) remember(fell float64) {
	i := int(s.at.Unix()/60) % len(s.minutes)
	m := &s.minutes[i]
	t := s.now.Temperature
	if i != s.minute || !m.known {
		// Minutes that were passed over have no readings.
		s.minute, *m = i, minute{known: true, low: t, high: t}
	}
	m.precipitation += fell
	m.low, m.high, m.solar = min(m.low, t), max(m.high, t), s.solar()
}

// past calls f for each remembered minute of the last n.
func (s *Station) past(n int, f func(minute)) {
	for k := range min(n, len(s.minutes)) {
		if m := s.minutes[(s.minute-k+len(s.minutes))%len(s.minutes)]; m.known {
			f(m)
		}
	}
}

// fallen is the precipitation in the last n minutes, in mm.
func (s *Station) fallen(n int) float64 {
	sum := 0.0
	s.past(n, func(m minute) { sum += m.precipitation })
	return sum
}

// solar is the sun's radiation on the ground, in W/m2.
func (s *Station) solar() float64 {
	at := s.at.Add(s.offset).UTC().Add(time.Duration(s.zone) * time.Second)
	hour := float64(at.Hour()) + float64(at.Minute())/60
	return 820 * max(0, math.Sin((hour-6)/12*math.Pi)) * (1 - 0.75*math.Pow(s.now.Cloud/8, 3))
}

// What falls.
const (
	nothing = iota
	unidentified
	snows
	rains
	freezes
)

func (s *Station) falls() int {
	switch w := s.now; {
	case w.Precipitation <= 0:
		return nothing
	case w.freezing && w.Temperature < 1:
		return freezes
	case w.Temperature < 0.8:
		return snows
	}
	return rains
}

// situation is essPrecipSituation: kind and strength.
func (s *Station) situation() int {
	kind := s.falls()
	if kind == nothing {
		return 3
	}
	strength := 0
	if r := s.now.Precipitation; r >= 8 {
		strength = 2
	} else if r >= 2 {
		strength = 1
	}
	return 4 + 3*(kind-1) + strength
}

func (s *Station) dewpoint() float64 {
	g := math.Log(max(1, s.now.Humidity)/100) + 17.625*s.now.Temperature/(243.04+s.now.Temperature)
	return 243.04 * g / (17.625 - g)
}

// wetBulb is found where the air's heat pays for the water it takes up.
func (s *Station) wetBulb() float64 {
	pressure := func(t float64) float64 { return 6.1094 * math.Exp(17.625*t/(243.04+t)) }
	t := s.now.Temperature
	e := pressure(t) * s.now.Humidity / 100
	low, high := s.dewpoint(), t
	for range 40 {
		mid := (low + high) / 2
		if pressure(mid)-0.000665*s.now.Pressure*(t-mid) > e {
			high = mid
		} else {
			low = mid
		}
	}
	return low
}

// wetAndFreeze works out what happens on the road.
func (s *Station) wetAndFreeze(i int, r *roadSensor, fell, dt float64) {
	w := s.now
	aim := w.Temperature
	if s.falls() == nothing { // the sun doesn't warm a road that is rained or snowed on
		aim += s.solar() / 820 * 18 * float64(r.exposure) / 100
	}
	if w.Cloud < 3 && s.solar() == 0 {
		aim -= 2.2 // a clear night
	}
	tau := 700.0
	if r.bridge {
		tau = 300
	}
	r.surface = near(r.surface, aim+0.1*float64(i%5), dt, tau)
	r.below = near(r.below, r.surface+0.8, dt, 5400)

	switch s.falls() {
	case snows:
		if r.surface < 0.5 {
			r.snow += fell
		} else {
			r.water += fell
		}
	case rains, freezes:
		r.water += fell
	default:
		dry := (102 - w.Humidity) / 100 * (0.4 + w.WindSpeed/10) * max(0.15, 1+r.surface/15) * dt / 3600
		r.water = max(0, r.water-dry)
		if r.surface < 0 && r.surface < s.dewpoint()+0.3 && w.Humidity > 90 {
			r.ice = min(0.04, r.ice+0.15*dt/3600) // frost
		}
	}
	// What the road can't hold runs off, and takes salt with it.
	if limit := 2.6; r.water > 0.8 {
		off := min(r.water-0.8, (r.water-0.8)*dt/500+max(0, r.water-limit))
		r.salt *= 1 - off/r.water*0.5
		r.water -= off
	}
	r.snow = min(r.snow, 40)
	freeze := r.freezePoint()
	switch {
	case r.surface < freeze-0.05:
		n := min(r.water, (freeze-r.surface)*1.2*dt/3600)
		r.water, r.ice = r.water-n, r.ice+n
	case r.surface > freeze:
		n := (r.surface - freeze) * 2.5 * dt / 3600
		m := min(r.ice, n)
		r.ice, r.water = r.ice-m, r.water+m
		m = min(r.snow, n)
		r.snow, r.water = r.snow-m, r.water+m
	}
	if r.water+r.ice+r.snow < 0.002 {
		r.salt = near(r.salt, 0, dt, 40000) // traffic carries it off
	}
	if s.cfg.Mobile && r.surface < 1 && r.water+r.ice+r.snow > 0.02 {
		r.salt = max(r.salt, 10)
	}
}

// strength is how much of the liquid on the road is salt, from 0 to 1.
func (r *roadSensor) strength() float64 {
	if r.water <= 0 && r.salt <= 0 {
		return 0
	}
	return r.salt / (r.salt + 1000*max(0.05, r.water+0.3*r.ice+0.1*r.snow))
}

func (r *roadSensor) freezePoint() float64 { return max(-21, 0-60*r.strength()) }

const film = 0.01 // mm of water that is felt

// frosty means what little ice there is grew from the air.
func (r *roadSensor) frosty() bool {
	return r.ice > 0.002 && r.ice <= 0.04 && r.water < film && r.snow < 0.05
}

func (r *roadSensor) salted() bool { return r.strength() > 0.01 && r.salt > 1 }

// status is essSurfaceStatus, as versions 1 to 3 have it.
func (r *roadSensor) status(dew float64) int {
	switch {
	case r.fault != 2:
		return 2
	case r.frosty():
		return 13
	case r.ice > 0.04:
		return 7 // ice warning
	case r.snow > 0.5:
		return 9 // snow warning
	case r.snow > 0.05:
		return 10 // snow watch
	case r.water >= film && r.surface < r.freezePoint()+1:
		return 8 // ice watch
	case r.water >= film && r.salted():
		return 6
	case r.water >= 0.2:
		return 5
	case r.water >= film:
		return 4
	case r.surface < dew:
		return 12
	}
	return 3
}

// condition is pavementSensorSurfaceCondition of version 4.
func (r *roadSensor) condition() int {
	switch {
	case r.fault == 3 || r.fault == 4:
		return 13 // no report
	case r.fault != 2:
		return 2
	case r.frosty():
		return 9
	case r.snow > 0.05 && r.water > 0.3*r.snow:
		return 10 // slush
	case r.snow > 0.05:
		return 11
	case r.ice > 0.04:
		return 12
	case r.water >= 2:
		return 8
	case r.water >= 0.2 && r.salted():
		return 7
	case r.water >= 0.2:
		return 6
	case r.water >= film && r.salted():
		return 5
	case r.water >= film:
		return 4
	}
	return 3
}

// forecast is pavementSensorForecastCondition.
func (s *Station) forecast(r *roadSensor) int {
	switch {
	case r.fault == 3 || r.fault == 4:
		return 8
	case r.fault != 2:
		return 2
	case r.ice > 0.002 && r.snow <= 0.05:
		return 7 // freeze hazard
	case r.surface < 1 && s.falls() == snows || r.snow > 0.05:
		return 5 // slush advisory
	case r.water >= film && r.surface < r.freezePoint()+1:
		return 4 // ice advisory
	case r.surface < 0.5 && s.now.Humidity > 90:
		return 6 // freeze advisory
	}
	return 3
}

// friction is in hundredths.
func (r *roadSensor) friction() int {
	switch {
	case r.ice > 0.04:
		return 12
	case r.snow > 0.05:
		return 28
	case r.frosty():
		return 40
	case r.water >= 0.2:
		return 58
	case r.water >= film:
		return 70
	}
	return 82
}

func (r *roadSensor) blackIce() int {
	switch {
	case r.fault != 2:
		return 4
	case r.ice > 0.04 && r.snow <= 0.05:
		return 3
	}
	return 2
}

// sight is essVisibilitySituation.
func (s *Station) sight() int {
	switch v := s.now.Visibility; {
	case v >= 1000:
		return 3
	case s.falls() == snows:
		return 6
	case v < 500:
		return 4
	}
	return 5
}

// beaufort is windSensorSituation, by average speed.
func (s *Station) beaufort() int {
	_, avg, peak := s.wind()
	for i, limit := range []float64{1.6, 5.5, 10.8, 13.9, 17.2, 20.8, 24.5, 28.5} {
		if avg.speed < limit {
			if i < 4 && peak.speed-avg.speed > 4.63 {
				return 12 // gusty
			}
			return 3 + i
		}
	}
	return 11
}
