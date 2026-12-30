package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

// hallRooms are the rooms with a heater and a thermostat of their own, and
// their usual setpoints, °C. The council chamber is only warm for meetings.
var hallRooms = map[string]float64{"Front desk thermostat": 21, "Council chamber thermostat": 17, "Clerk's office thermostat": 21, "Meeting room thermostat": 20}

const (
	hallColdRoom = "Clerk's office thermostat" // its heater broke
	hallColdBy   = 3.2
	hallColdFor  = 5 * time.Hour // before the start
	hallSlow     = 25.0          // minutes until a room is most of the way to another setpoint
)

// roomPlay is the rooms over time.
type roomPlay struct {
	zone  *time.Location
	broke time.Time
	mu    sync.Mutex
	now   map[string]roomSet
}

type roomSet struct {
	to, from float64 // °C: the setpoint, and how warm it was when it was set
	at       time.Time
}

func newRooms(now time.Time, zone *time.Location) *roomPlay {
	p := &roomPlay{zone: zone, broke: now.Add(-hallColdFor), now: map[string]roomSet{}}
	for name, v := range hallRooms {
		p.now[name] = roomSet{to: v, from: v}
	}
	return p
}

func (p *roomPlay) warm(name string, t time.Time) float64 {
	s := p.now[name]
	v := s.to + (s.from-s.to)*math.Exp(-max(0, t.Sub(s.at).Minutes())/hallSlow)
	if name == hallColdRoom {
		v -= hallColdBy * (1 - math.Exp(-max(0, t.Sub(p.broke).Minutes())/hallSlow))
	}
	return v
}

// hallMeeting is where people sit close together all day, with too little
// fresh air.
const hallMeeting = "Meeting room thermostat"

// breath is the carbon dioxide in a room, ppm. Outside it is 430.
func (p *roomPlay) breath(name string, t time.Time) float64 {
	v := breathing(t.In(p.zone), 8.5, 16.5)
	switch name {
	case hallMeeting:
		v *= 920
	case "Council chamber thermostat":
		v = 0
	default:
		v *= 290
	}
	return 430 + v + 12*math.Sin(float64(t.Unix())/900+float64(len(name)))
}

// breathing goes from 0 to 1 while people are there on working days, and back
// in the hour after they leave.
func breathing(l time.Time, from, to float64) float64 {
	if l.Weekday() == time.Saturday || l.Weekday() == time.Sunday {
		return 0
	}
	h := float64(l.Hour()) + float64(l.Minute())/60
	return min(1, max(0, (h-from)/0.75)) * min(1, max(0, to+1-h))
}

func (p *roomPlay) set(name, stream string, value float64, t time.Time) error {
	if stream != "setpoint" || value < 5 || value > 30 {
		return errors.New("it takes a setpoint from 5 to 30 °C")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	from := p.warm(name, t)
	if name == hallColdRoom {
		from = value // its heater does nothing
	}
	p.now[name] = roomSet{to: value, from: from, at: t}
	return nil
}

func (p *roomPlay) at(t time.Time) map[string]map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]map[string]any{}
	for name, s := range p.now {
		v := p.warm(name, t) + 0.15*math.Sin(2*math.Pi*float64(t.Unix())/60/39+float64(len(name)))
		out[name] = map[string]any{"temperature": math.Round(v*10) / 10, "setpoint": s.to, "co2": math.Round(p.breath(name, t))}
	}
	return out
}

// Plans are 1200 by 700 pixels.
const planW, planH = 1200, 700

// hallFloors are the two floors of the town hall.
func hallFloors(ids map[string]string) map[string][]playFloor {
	low := 16.0
	at := func(x0, y0, x1, y1 float64) [][2]float64 {
		return [][2]float64{{x0 / planW, y0 / planH}, {x1 / planW, y0 / planH}, {x1 / planW, y1 / planH}, {x0 / planW, y1 / planH}}
	}
	room := func(name, device string, corners [][2]float64) building.Room {
		r := building.Room{Name: name, Corners: corners}
		if device == "" {
			return r
		}
		r.Inside = &building.Point{Device: ids[device], Stream: "temperature"}
		if usual, ok := hallRooms[device]; ok {
			r.Setpoint = &building.Setpoint{Point: building.Point{Device: ids[device], Stream: "setpoint"}, Min: 15, Max: 23, Usual: &usual}
		}
		return r
	}
	chamber := room("Council chamber", "Council chamber thermostat", at(40, 40, 620, 400))
	chamber.Low = &low // nobody is there but for meetings
	corner := [][2]float64{{40. / planW, 440. / planH}, {620. / planW, 440. / planH}, {620. / planW, 660. / planH}, {40. / planW, 660. / planH}}
	return map[string][]playFloor{"Town hall": {
		{building.Floor{Name: "Ground floor", Rooms: []building.Room{chamber, room("Front desk", "Front desk thermostat", at(620, 40, 1160, 300)), room("Lobby", "", at(620, 300, 1160, 660)),
			room("Plant room", "", corner)}},
			drawPlan([][4]int{{620, 40, 620, 660}, {40, 400, 620, 400}, {40, 440, 620, 440}, {620, 300, 1160, 300}},
				[][4]int{{620, 200, 620, 270}, {620, 510, 620, 580}, {1000, 300, 1100, 300}, {1000, 660, 1100, 660}})},
		{building.Floor{Name: "Upper floor", Rooms: []building.Room{room("Offices", "Office temperature", at(40, 40, 760, 380)), room("Clerk's office", "Clerk's office thermostat", at(760, 40, 1160, 380)),
			room("Meeting room", "Meeting room thermostat", at(40, 460, 560, 660)), room("Kitchen", "", at(560, 460, 1160, 660))}},
			drawPlan([][4]int{{760, 40, 760, 380}, {40, 380, 1160, 380}, {40, 460, 1160, 460}, {560, 460, 560, 660}},
				[][4]int{{340, 380, 420, 380}, {900, 380, 980, 380}, {260, 460, 340, 460}, {800, 460, 880, 460}})},
	}}
}

// drawPlan draws the outer walls, inner walls and the doors in them.
func drawPlan(walls, doors [][4]int) []byte {
	m := image.NewPaletted(image.Rect(0, 0, planW, planH), color.Palette{color.White, color.RGBA{60, 66, 78, 255}, color.RGBA{150, 158, 170, 255}})
	line := func(l [4]int, wide int, c uint8) {
		r := image.Rect(l[0]-wide, l[1]-wide, l[2]+wide, l[3]+wide)
		draw.Draw(m, r, image.NewUniform(m.Palette[c]), image.Point{}, draw.Src)
	}
	for _, l := range [][4]int{{40, 40, 1160, 40}, {40, 660, 1160, 660}, {40, 40, 40, 660}, {1160, 40, 1160, 660}} {
		line(l, 7, 1)
	}
	for _, l := range walls {
		line(l, 4, 1)
	}
	for _, l := range doors {
		// A gap in the wall, and the door open at a right angle.
		line(l, 7, 0)
		if l[1] == l[3] {
			line([4]int{l[0], l[1] - (l[2] - l[0]), l[0], l[1]}, 1, 2)
		} else {
			line([4]int{l[0] - (l[3] - l[1]), l[1], l[0], l[1]}, 1, 2)
		}
	}
	// Windows in the outer walls.
	for x := 130; x+90 < 1160; x += 200 {
		line([4]int{x, 40, x + 90, 40}, 3, 0)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m) // into memory
	return b.Bytes()
}
