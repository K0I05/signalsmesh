package elmssim

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

type lampState struct {
	Name   string `json:"name"`
	Pole   string `json:"pole"`
	Level  int    `json:"level"`
	On     bool   `json:"on"` // its relay
	Watts  int    `json:"watts"`
	Way    string `json:"way"` // switch mode
	Zone   string `json:"zone"`
	Fault  string `json:"fault"`
	Hidden bool   `json:"hidden"` // the controller can't reach it
}

type circuitState struct {
	Name    string  `json:"name"`
	On      bool    `json:"on"`
	Trip    bool    `json:"trip"`
	Leakage int     `json:"leakage"`
	KW      float64 `json:"kw"`
	KWh     float64 `json:"kwh"`
}

type zoneState struct {
	Name  string `json:"name"`
	Mode  string `json:"mode"`
	Way   string `json:"way"`
	Dim   int    `json:"dim"`
	Count int    `json:"count"`
}

type state struct {
	simagent.Link
	PowerOn  bool           `json:"powerOn"`
	Version  string         `json:"version"`
	Clock    string         `json:"clock"`
	Daylight int            `json:"daylight"` // -1 when it follows the sun
	Lux      int            `json:"lux"`
	Sensor   bool           `json:"sensor"`
	Sunrise  string         `json:"sunrise"`
	Sunset   string         `json:"sunset"`
	KW       float64        `json:"kw"`
	Lamps    []lampState    `json:"lamps"`
	Circuits []circuitState `json:"circuits"`
	Zones    []zoneState    `json:"zones"`
	Main     bool           `json:"main"` // the main breaker is in
}

// Faults of a lamp, by the name that the page uses.
func (l *luminaire) faults() map[string]*bool {
	return map[string]*bool{"lamp": &l.failed, "ballast": &l.ballast, "starter": &l.starter, "cycling": &l.cycling, "tilt": &l.tilt, "link": &l.cut}
}

var faultOrder = []string{"lamp", "ballast", "starter", "cycling", "tilt", "link"}

// State is what the page shows.
func (c *Controller) State() any {
	now := c.now()
	up, down := c.plan.rises(now)
	names := c.agent.Enumerations
	s := state{Link: c.agent.Link(), PowerOn: !c.off, Version: c.cfg.Version, Clock: c.local(now).Format("2006-01-02 15:04:05"), Daylight: c.lux,
		Lux: c.light(now), Sensor: !c.noSensor, Main: !c.service.trip,
		Sunrise: fmt.Sprintf("%02d:%02d", up/3600, up/60%60), Sunset: fmt.Sprintf("%02d:%02d", down/3600, down/60%60)}
	for _, l := range c.luminaires {
		v := lampState{Name: l.name, Pole: l.pole, Level: int(math.Round(l.level)), On: l.on, Watts: int(c.draws(l)), Way: names["luminaireSwitchMode"][l.switchMode], Hidden: l.cut}
		if len(l.zones) > 0 {
			v.Zone = c.zones[l.zones[0]-1].name
		}
		for _, k := range faultOrder {
			if *l.faults()[k] {
				v.Fault = k
				break
			}
		}
		s.Lamps = append(s.Lamps, v)
	}
	round := func(x float64) float64 { return math.Round(x*100) / 100 }
	for _, k := range c.circuits {
		s.KW += k.power / 1000
		s.Circuits = append(s.Circuits, circuitState{k.name, k.on, k.trip, k.leakage, round(k.power / 1000), round(k.energyForever / 1000)})
	}
	s.KW = round(s.KW)
	for _, z := range c.zones {
		s.Zones = append(s.Zones, zoneState{z.name, names["zoneMode"][z.mode], names["zoneSwitchMode"][z.switchMode], z.dim, len(z.members)})
	}
	return s
}

// Act carries out an action:
//
//	power (on), sensor (on: it works), main (on: the main breaker is in)
//	daylight (value: lux, -1 to follow the sun), skip (value: minutes)
//	fault (index: lamp; text: lamp, ballast, starter, cycling, tilt or link; empty to repair)
//	trip (index: circuit; on: tripped), leakage (index: circuit; value: mA)
func (c *Controller) Act(a simagent.Action) error {
	circuit := func() (*circuit, error) {
		if a.Index < 1 || a.Index > len(c.circuits) {
			return nil, errors.New("no such circuit")
		}
		return c.circuits[a.Index-1], nil
	}
	switch a.Do {
	case "power":
		if c.off = !a.On; a.On {
			c.followed = time.Time{}
		}
	case "sensor":
		c.noSensor = !a.On
	case "main":
		c.service.trip = !a.On
	case "daylight":
		if err := a.Within(-1, 100000); err != nil {
			return err
		}
		c.lux = a.Value
	case "skip":
		if err := a.Within(1, 1440); err != nil {
			return err
		}
		c.skip += time.Duration(a.Value) * time.Minute
	case "fault":
		if a.Index < 1 || a.Index > len(c.luminaires) {
			return errors.New("no such lamp")
		}
		faults := c.luminaires[a.Index-1].faults()
		if a.Text != "" && faults[a.Text] == nil {
			return fmt.Errorf("no such fault: %q", a.Text)
		}
		for k, p := range faults {
			*p = k == a.Text
		}
	case "trip":
		k, err := circuit()
		if err != nil {
			return err
		}
		k.trip = a.On
	case "leakage":
		k, err := circuit()
		if err != nil {
			return err
		}
		if err := a.Within(0, 1000); err != nil {
			return err
		}
		k.leakage = a.Value
	default:
		return fmt.Errorf("no such action: %q", a.Do)
	}
	return nil
}
