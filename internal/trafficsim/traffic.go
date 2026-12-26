package trafficsim

import (
	"fmt"
	"math/rand/v2"
	"time"
)

// vehicle is one that reaches a point on the road.
type vehicle struct {
	at     time.Time // when its front arrives
	class  int       // 1 to 4, see classNames
	length float64   // meters
	speed  float64   // km/h
}

// Kinds of vehicles, their share and length in meters.
var (
	classNames = []string{"motorcycles", "cars", "trucks", "long trucks"}
	classes    = []struct {
		share     float64
		low, high float64
	}{{0.02, 1.8, 2.4}, {0.83, 3.8, 5.6}, {0.10, 7, 12}, {0.05, 14, 22}}
)

// lane is a stream of vehicles past a point.
type lane struct {
	Flow     int  `json:"flow"`  // vehicles an hour wanted
	Speed    int  `json:"speed"` // km/h
	Standing bool `json:"standing"`

	rng     *rand.Rand
	next    time.Time // when the next one arrives
	stopped time.Time // since when one stands here
}

// levels of traffic for the web page: flow and speed in each lane.
var levels = []struct {
	name        string
	flow, speed int
}{{"none", 0, 100}, {"light", 400, 108}, {"normal", 1000, 100}, {"heavy", 1700, 78}, {"queue", 900, 14}, {"standing", 0, 0}}

func levelNames() (out []string) {
	for _, l := range levels {
		out = append(out, l.name)
	}
	return out
}

func newLanes(n int, seed uint64, start time.Time) []*lane {
	if seed == 0 {
		seed = rand.Uint64()
	}
	var out []*lane
	for i := range n {
		l := &lane{Flow: 1000, Speed: 104 - 6*i, rng: rand.New(rand.NewPCG(seed, uint64(i)))}
		l.schedule(start)
		out = append(out, l)
	}
	return out
}

// set changes the traffic from now on.
func (l *lane) set(now time.Time, flow, speed int, standing bool) {
	if standing && !l.Standing {
		l.stopped = now
	}
	l.Flow, l.Speed, l.Standing = flow, speed, standing
	l.schedule(now)
}

func (l *lane) level(now time.Time, name string) error {
	for _, v := range levels {
		if v.name == name {
			l.set(now, v.flow, v.speed, name == "standing")
			return nil
		}
	}
	return fmt.Errorf("traffic is one of %v", levelNames())
}

// levelName is the level that the lane's traffic is at, if it is one.
func (l *lane) levelName() string {
	for _, v := range levels {
		if l.Flow == v.flow && l.Speed == v.speed || l.Standing && v.name == "standing" {
			return v.name
		}
	}
	return ""
}

// schedule decides when the next vehicle comes, counting from t: never
// closer than drivers follow each other, and otherwise at random.
func (l *lane) schedule(t time.Time) {
	if l.Flow <= 0 || l.Speed <= 0 || l.Standing {
		l.next = time.Time{}
		return
	}
	mean := 3600 / float64(l.Flow)
	closest := min(1.0+7/(float64(l.Speed)/3.6), 0.9*mean)
	gap := closest + l.rng.ExpFloat64()*(mean-closest)
	l.next = t.Add(time.Duration(gap * float64(time.Second)))
}

// until gives the vehicles that arrive before t.
func (l *lane) until(t time.Time, f func(vehicle)) {
	for !l.next.IsZero() && l.next.Before(t) {
		v := vehicle{at: l.next, speed: max(float64(l.Speed)*(1+0.07*l.rng.NormFloat64()), 3)}
		p := l.rng.Float64()
		for i, c := range classes {
			if p -= c.share; p < 0 || i == len(classes)-1 {
				v.class, v.length = i+1, c.low+l.rng.Float64()*(c.high-c.low)
				break
			}
		}
		// The gap runs from the back of this one, so that no two overlap.
		l.schedule(v.at.Add(v.over(0) / 2))
		f(v)
	}
}

// over is how long the vehicle covers a zone of a length in meters.
func (v vehicle) over(zone float64) time.Duration {
	return time.Duration((v.length + zone) / (v.speed / 3.6) * float64(time.Second))
}
