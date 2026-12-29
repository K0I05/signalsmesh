// Package roadcast forecasts the road at a weather station: its surface
// temperature, what lies on it and how much grip that leaves.
//
// It follows the heat that the road gains and loses, layer by layer, in the
// way of the models that road authorities use. The equations and most
// constants are those published for RoadSurf 1.1 (Karsisto, Geosci. Model
// Dev. 17, 4837-4853, 2024, https://doi.org/10.5194/gmd-17-4837-2024, CC BY
// 4.0). The code is our own. It differs in these points: heat moves through
// the ground implicitly, freezing gives off latent heat, salt lowers the
// freezing point as long as the station reports that, exchange with the air
// depends on its stability through the Richardson number and is weaker, and
// there is less traffic at night.
package roadcast

import (
	"math"
	"time"
)

// Weather is what the sky and the air do at one moment.
type Weather struct {
	Time   time.Time `json:"time"`
	Air    float64   `json:"air"`    // °C, 2 m up
	Dew    float64   `json:"dew"`    // dew point, °C
	Wind   float64   `json:"wind"`   // m/s, 10 m up
	Cloud  float64   `json:"cloud"`  // share of the sky, 0 to 1
	Precip float64   `json:"precip"` // mm/h of water
	Snow   *float64  `json:"snow,omitempty"`
	// Solar and Longwave come down on open ground, in W/m2. Without them
	// they follow from the sun's height and the clouds.
	Solar    *float64 `json:"solar,omitempty"`
	Longwave *float64 `json:"longwave,omitempty"`
}

// Road is what matters about the place.
type Road struct {
	Lat, Lon float64
	Concrete bool    // else asphalt
	Bridge   bool    // air below instead of ground
	SkyView  float64 // share of the sky that is open, 0 to 1; 0 means 1
	Traffic  float64 // how much it wears off what lies on the road; 1 is usual
	// Crew is how well the road is salted and ploughed in winter: 0 not at
	// all, 1 as is usual on a main road, Learned as the station shows.
	Crew float64
}

// Learned lets a forecast find out from the readings how well a road is
// looked after; see Care.
const Learned = -1.0

const (
	layers   = 16
	stepTime = 2 * time.Minute
	stepS    = 120.0

	sigma      = 5.670374e-8
	emissivity = 0.95
	fusion     = 334e3 // J/kg, also for 1 mm on 1 m2
	kelvin     = 273.15

	maxWater = 1.0 // mm that stay on the surface; the rest runs off
	maxSnow  = 100.0
	maxIce   = 50.0
	maxFrost = 2.0
)

// Surface is what lies on the road, in mm of water.
type Surface struct {
	Water float64 `json:"water"`
	Ice   float64 `json:"ice"`
	Snow  float64 `json:"snow"`
	Frost float64 `json:"frost"`
	// Salt is how far the water's freezing point is below 0 °C, times the
	// water. So it dilutes with rain and concentrates as water freezes.
	Salt float64 `json:"salt,omitempty"`
}

// Freeze is the temperature at which the water on the road freezes.
func (s Surface) Freeze() float64 {
	if s.Salt <= 0 || s.Water+s.Ice+s.Snow+s.Frost <= 0 {
		return 0
	}
	return math.Max(-21, -s.Salt/math.Max(s.Water, 0.02))
}

// State is the road at one moment: its temperature in each layer from the top
// down, and what lies on it.
type State struct {
	Ground [layers]float64 `json:"ground"`
	On     Surface         `json:"on"`
}

// Temperature is that of the road's surface.
func (s *State) Temperature() float64 { return s.Ground[0] }

// thick is each layer's thickness in m: 1 cm at the top, about 3 m in all.
var thick = func() (t [layers]float64) {
	for i := range t {
		t[i] = 0.01 * math.Pow(1.39, float64(i))
	}
	return t
}()

// depth of the middle of layer i, in m.
func depth(i int) float64 {
	d := thick[i] / 2
	for k := range i {
		d += thick[k]
	}
	return d
}

type material struct{ capacity, conductivity float64 } // J/m3K, W/mK

func (r Road) material(i int) material {
	d := depth(i)
	switch {
	case r.Concrete && d < 0.25:
		return material{2.1e6, 2.3}
	case !r.Concrete && d < 0.15:
		return material{2.0e6, 1.6}
	case d < 0.6:
		return material{1.9e6, 2.1} // gravel
	}
	return material{2.2e6, 2.0} // soil
}

// layersUsed is how many layers there are: a bridge deck is about 30 cm.
func (r Road) layersUsed() int {
	if !r.Bridge {
		return layers
	}
	n, d := 0, 0.0
	for n < layers && d < 0.25 {
		d += thick[n]
		n++
	}
	return n
}

func (r Road) sky() float64 {
	if r.SkyView <= 0 || r.SkyView > 1 {
		return 1
	}
	return r.SkyView
}

// vapour pressure in hPa over water, or over ice below 0 °C.
func vapour(t float64) float64 {
	if t < 0 {
		return 6.1078 * math.Exp(21.875*t/(t+265.5))
	}
	return 6.1078 * math.Exp(17.269*t/(t+237.3))
}

// overWater is the same without ice, which is how dew points are given.
func overWater(t float64) float64 { return 6.1078 * math.Exp(17.269*t/(t+237.3)) }

// Humidity in percent from air temperature and dew point.
func Humidity(air, dew float64) float64 {
	return math.Min(100, 100*overWater(dew)/overWater(air))
}

// DewPoint from air temperature and humidity in percent.
func DewPoint(air, humidity float64) float64 {
	x := math.Log(math.Max(humidity, 1)/100) + 17.269*air/(air+237.3)
	return 237.3 * x / (17.269 - x)
}

// snowShare is how much of what falls is snow, when nothing says.
func snowShare(air, humidity float64) float64 {
	rain := 1 / (1 + math.Exp(22-2.7*air-0.2*humidity))
	switch {
	case rain < 0.3:
		return 1
	case rain > 0.7:
		return 0
	}
	return 0.5
}

func (w Weather) snowShare() float64 {
	if w.Snow != nil {
		return min(max(*w.Snow, 0), 1)
	}
	return snowShare(w.Air, Humidity(w.Air, w.Dew))
}

// radiation is what comes down on the road, in W/m2: from the sun, and heat
// from the sky and from what hides it.
func (r Road) radiation(w Weather) (solar, long float64) {
	if w.Solar != nil {
		solar = math.Max(*w.Solar, 0)
	} else {
		solar = ClearSky(r.Lat, r.Lon, w.Time) * cloudCut(w.Cloud)
	}
	air := w.Air + kelvin
	if w.Longwave != nil {
		long = *w.Longwave
	} else {
		clear := 1.24 * math.Pow(overWater(w.Dew)/air, 1.0/7)
		c := 0.95 * min(max(w.Cloud, 0), 1)
		long = (clear*(1-c) + c) * sigma * math.Pow(air, 4)
	}
	open := r.sky()
	return solar * (0.3 + 0.7*open), open*long + (1-open)*0.97*sigma*math.Pow(air, 4)
}

// exchange is how readily heat passes between road and air, in m/s.
func exchange(surface float64, w Weather) float64 {
	const (
		karman = 0.4
		above  = 10.0 // m, of the wind
		up     = 2.0  // m, of the temperature
	)
	// Traffic stirs the air even when there is no wind.
	wind := math.Max(w.Wind, 0.8)
	neutral := karman * karman / (math.Log((above+0.1)/0.1) * math.Log((up+0.001)/0.001))
	richardson := 9.81 * up * (w.Air - surface) / ((w.Air + kelvin) * wind * wind)
	richardson = min(max(richardson, -10), 10)
	var f float64
	if richardson > 0 {
		f = 1 / (1 + 15*richardson*math.Sqrt(1+5*richardson)) // Louis; air over a road is never still
	} else {
		f = math.Pow(1-16*richardson, 0.25)
	}
	return min(neutral*f*wind, 0.2)
}

// step moves the road on by stepTime. extra is heat in W/m2 that makes up for
// what the weather leaves out. A held surface keeps the temperature given.
func (r Road) step(s *State, w Weather, extra float64, hold *float64) {
	r.fall(s, w)
	r.treat(s)
	surface := s.Ground[0]
	solar, long := r.radiation(w)
	albedo := 0.10
	if r.Concrete {
		albedo = 0.20
	}
	if white := s.On.Snow + s.On.Frost; white > 0 {
		albedo += min(white/1.5, 1) * (0.6 - albedo)
	}
	density := 100000 / (287.05 * (w.Air + kelvin))
	ch := exchange(surface, w)
	sensible := density * 1005 * ch // W/m2K

	// Water that leaves the road, or settles on it, in kg/m2 (mm) this step.
	humid := func(e float64) float64 { return 0.622 * e / 1000 }
	air := humid(overWater(w.Dew))
	moves := density * ch * (humid(vapour(surface)) - air) * stepS
	if moves > 0 {
		moves = min(moves, s.On.Water+s.On.Frost+s.On.Snow+s.On.Ice)
	}
	latentHeat := 2.5e6
	if surface < s.On.Freeze() {
		latentHeat += fusion
	}
	latent := moves * latentHeat / stepS
	s.evaporate(moves, surface)

	traffic := 10 * min(r.busy(w.Time), 2)

	kelvins := surface + kelvin
	out := emissivity * sigma * math.Pow(kelvins, 4)
	slope := 4*emissivity*sigma*math.Pow(kelvins, 3) + sensible
	flux := solar*(1-albedo) + emissivity*long - out - sensible*(surface-w.Air) - latent + traffic + extra
	r.conduct(s, flux, slope, w, hold)
	if hold == nil {
		r.phase(s)
	} else {
		r.settle(s)
	}
	r.wearOff(s, w.Time)
}

// busy is the traffic at t: at night less than half of that by day.
func (r Road) busy(t time.Time) float64 {
	much := r.Traffic
	if much <= 0 {
		much = 1
	}
	if h := t.UTC().Add(time.Duration(r.Lon / 15 * float64(time.Hour))).Hour(); h < 6 || h >= 20 {
		much *= 0.4
	}
	return much
}

// conduct moves heat between the layers, all at once so that thin layers
// stay stable. flux enters the top and falls by slope for each degree that
// the surface warms.
func (r Road) conduct(s *State, flux, slope float64, w Weather, hold *float64) {
	n := r.layersUsed()
	var a, b, c, d [layers]float64
	link := func(i int) float64 { // W/m2K between layer i and the next
		x, y := r.material(i), r.material(i+1)
		return 1 / (thick[i]/2/x.conductivity + thick[i+1]/2/y.conductivity)
	}
	for i := range n {
		heat := r.material(i).capacity * thick[i] / stepS
		b[i], d[i] = heat, heat*s.Ground[i]
		if i > 0 {
			k := link(i - 1)
			a[i] = -k
			b[i] += k
		}
		if i < n-1 {
			k := link(i)
			c[i] = -k
			b[i] += k
		}
	}
	if hold != nil {
		b[0], c[0], d[0] = 1, 0, *hold
	} else {
		b[0] += slope
		d[0] += flux + slope*s.Ground[0]
	}
	if r.Bridge { // the underside is in the open air
		k := 4 + 6*math.Sqrt(math.Max(w.Wind, 0.5))
		b[n-1] += k
		d[n-1] += k * w.Air
	}
	for i := 1; i < n; i++ {
		m := a[i] / b[i-1]
		b[i] -= m * c[i-1]
		d[i] -= m * d[i-1]
	}
	s.Ground[n-1] = d[n-1] / b[n-1]
	for i := n - 2; i >= 0; i-- {
		s.Ground[i] = (d[i] - c[i]*s.Ground[i+1]) / b[i]
	}
	for i := n; i < layers; i++ {
		s.Ground[i] = s.Ground[n-1]
	}
}

// fall adds rain and snow.
func (r Road) fall(s *State, w Weather) {
	mm := math.Max(w.Precip, 0) * stepS / 3600
	if mm == 0 {
		return
	}
	snow := w.snowShare()
	s.On.Snow = min(s.On.Snow+mm*snow, maxSnow)
	s.On.Water += mm * (1 - snow)
	s.runOff()
}

// What a crew does on a main road. The numbers are tuned with a month of
// readings of 39 stations in Ontario. saltRate is more than a spreader puts
// down (15 g/m2 lets 1 mm of water freeze 1 °C lower), since it also stands
// for what the tyres and the wind take off.
const (
	saltRate  = 4.0  // °C mm in an hour, while something could freeze
	saltLeft  = 1.0  // °C mm that is left on a dry road from earlier
	saltCold  = 20.0 // °C below zero from which salt is of no use; it is less from 5 °C above that
	ploughed  = 1.5  // of the snow, in an hour
	ploughMin = 0.1  // mm of snow, as water, that a plough leaves
)

// treat is what the crew does about a road that could freeze.
func (r Road) treat(s *State) {
	o := &s.On
	if r.Crew <= 0 || s.Ground[0] > 1 {
		return
	}
	hours := stepS / 3600
	if o.Snow > ploughMin {
		o.Snow -= (o.Snow - ploughMin) * min(r.Crew*ploughed*hours, 1)
	}
	works := min(max((saltCold+s.Ground[0])/5, 0), 1)
	if o.Water+o.Ice+o.Snow+o.Frost > 0.02 && o.Freeze() > s.Ground[0]-2 {
		o.Salt += r.Crew * saltRate * works * hours
	}
	o.Salt = max(o.Salt, saltLeft*min(r.Crew, 1)*works)
}

// runOff lets go of the water that the surface cannot hold, with its salt.
func (s *State) runOff() {
	most := maxWater + 0.5*s.On.Snow // snow soaks it up
	if s.On.Water > most {
		s.On.Salt *= most / s.On.Water
		s.On.Water = most
	}
}

// evaporate takes mm off the road, or adds dew or frost when negative.
func (s *State) evaporate(mm, surface float64) {
	o := &s.On
	if mm < 0 {
		if surface < o.Freeze() {
			o.Frost = min(o.Frost-mm, maxFrost)
		} else {
			o.Water -= mm
			s.runOff()
		}
		return
	}
	for _, part := range []*float64{&o.Water, &o.Frost, &o.Snow, &o.Ice} {
		take := min(mm, *part)
		*part -= take
		mm -= take
	}
}

// phase melts or freezes as much as the heat in the top layer allows.
func (r Road) phase(s *State) {
	o := &s.On
	heat := r.material(0).capacity * thick[0] // J/m2K
	point := o.Freeze()
	if over := s.Ground[0] - point; over > 0 {
		for _, part := range []*float64{&o.Frost, &o.Snow, &o.Ice} {
			mm := min(over*heat/fusion, *part)
			*part -= mm
			o.Water += mm
			over -= mm * fusion / heat
		}
		s.Ground[0] = point + over
	} else if over < 0 && o.Water > 0 {
		mm := min(-over*heat/fusion, o.Water)
		if o.Salt > 0 { // what stays liquid must not freeze below its own point
			mm = min(mm, max(0, o.Water-o.Salt/max(-s.Ground[0], 0.01)))
		}
		o.freeze(mm)
		s.Ground[0] += mm * fusion / heat
	}
	o.tidy()
}

// settle melts or freezes everything at once, for a surface whose measured
// temperature already holds the heat of that.
func (r Road) settle(s *State) {
	o := &s.On
	t := s.Ground[0]
	if t > o.Freeze()+0.2 {
		// A sensor just above freezing can still have ice around it.
		mm := min(o.Frost+o.Snow+o.Ice, 40*(t-o.Freeze())*stepS/fusion+0.002)
		for _, part := range []*float64{&o.Frost, &o.Snow, &o.Ice} {
			take := min(mm, *part)
			*part -= take
			o.Water += take
			mm -= take
		}
	} else if t < o.Freeze()-0.2 && o.Water > 0 {
		mm := min(o.Water, 40*-t*stepS/fusion+0.002)
		if o.Salt > 0 {
			mm = min(mm, max(0, o.Water-o.Salt/-t))
		}
		o.freeze(mm)
	}
	o.tidy()
	s.runOff()
}

// freeze turns water to ice. Wet snow freezes with it.
func (o *Surface) freeze(mm float64) {
	o.Water -= mm
	o.Ice = min(o.Ice+mm, maxIce)
}

func (o *Surface) tidy() {
	for _, part := range []*float64{&o.Water, &o.Ice, &o.Snow, &o.Frost} {
		if *part < 1e-4 {
			*part = 0
		}
	}
	if o.Water+o.Ice+o.Snow+o.Frost == 0 {
		o.Salt = 0
	}
}

// wearOff is what the tyres carry away and press together.
func (r Road) wearOff(s *State, t time.Time) {
	o := &s.On
	part := r.busy(t) * stepS / 3600
	snow := 0.45 * part * o.Snow
	if o.Snow < 0.2 {
		snow *= 3
	}
	snow = min(snow, o.Snow)
	o.Snow -= snow
	if s.Ground[0] < 0 {
		o.Ice = min(o.Ice+0.556*snow, maxIce)
	}
	o.Ice -= min(0.319*part, 1) * o.Ice
	o.Frost -= min(1.16*part, 1) * o.Frost
	water := min(0.145*part, 1)
	o.Water -= water * o.Water
	o.Salt -= water * o.Salt
	o.tidy()
}

// Start guesses the ground from the surface and the air: the deep ground is
// near the year's mean, which follows from the latitude and the season.
func (r Road) Start(surface float64, at time.Time) *State {
	s := &State{}
	day := float64(at.UTC().YearDay())
	if r.Lat < 0 {
		day += 182.6
	}
	lat := math.Abs(r.Lat)
	mean := 27 - 0.5*max(lat-10, 0)      // of the year
	swing := min(0.28*max(lat-5, 0), 14) // half of summer less winter
	for i := range s.Ground {
		z := depth(i)
		season := mean - swing*math.Exp(-z/2.7)*math.Cos(2*math.Pi*(day-20)/365.25-z/2.7)
		near := math.Exp(-z / 0.3)
		s.Ground[i] = surface*near + season*(1-near)
	}
	if r.Bridge {
		for i := range s.Ground {
			s.Ground[i] = surface
		}
	}
	return s
}
