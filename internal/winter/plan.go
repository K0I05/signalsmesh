package winter

import (
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// Hours is how far a plan reaches.
const Hours = int(roadcast.Ahead / time.Hour)

// Piece is a stretch of a route as it is now, and what comes.
type Piece struct {
	RoadID   string
	From, To float64 // m from the beginning of that road
	Road     roadcast.Road
	On       roadcast.Lying
	Sky      []roadcast.Sky // Hours+1 of them, from now on
	Ice      []float64      // how likely something frozen is, 0 to 1
}

func (p Piece) length() float64 { return p.To - p.From }

// Part is a piece of a road of the route.
type Part struct {
	Road string  `json:"road"`
	From float64 `json:"from"` // m
	To   float64 `json:"to"`
}

// Why is what a treatment rests on.
type Why struct {
	Kind string `json:"kind"`
	// Temp is the road's lowest temperature until the next round, where it is
	// among the coldest.
	Temp  float64 `json:"temp"`
	Water float64 `json:"water"` // mm that fall until the next round
	// From is when the road is not as it should be, if nothing is done.
	From      time.Time `json:"from"`
	Condition string    `json:"condition"` // what it is then
	SnowCm    float64   `json:"snowCm,omitempty"`
	Least     float64   `json:"least,omitempty"` // the guide's range
	Most      float64   `json:"most,omitempty"`
	Cold      bool      `json:"cold,omitempty"`   // too cold for salt by the guide
	NoHelp    bool      `json:"noHelp,omitempty"` // salt would hardly change anything
}

// Act is a treatment of the route, or of parts of it.
type Act struct {
	At       time.Time `json:"at"`
	Hours    float64   `json:"hours"` // it takes
	Plow     bool      `json:"plow"`
	Material string    `json:"material,omitempty"` // salt, brine or sand
	Rate     float64   `json:"rate,omitempty"`     // kg on a km of lane
	Litres   float64   `json:"litres,omitempty"`   // of brine on a km of lane
	Whole    bool      `json:"whole"`
	Parts    []Part    `json:"parts,omitempty"` // if not
	LaneKm   float64   `json:"laneKm"`
	Kg       float64   `json:"kg,omitempty"` // of salt or sand in all
	Why      Why       `json:"why"`
}

// Hour sums up the route at one hour, as shares of its length.
type Hour struct {
	Good float64 `json:"good"` // as it should be
	Snow float64 `json:"snow"` // snow or slush
	Ice  float64 `json:"ice"`  // ice or frost
	Grip float64 `json:"grip"` // on average
}

// Choices to compare.
const (
	Advised  = "advised"
	Now      = "now"
	Wait     = "wait"
	PlowOnly = "plow"
	Nothing  = "nothing"
)

// Option is one choice and what it leads to.
type Option struct {
	Key   string `json:"key"`
	Wait  int    `json:"wait,omitempty"` // hours
	Same  bool   `json:"same,omitempty"` // as advised
	Acts  []Act  `json:"acts"`
	Hours []Hour `json:"hours"`
	// Bad is for how many hours the route is not as it should be, on average
	// over its length.
	Bad    float64 `json:"bad"`
	IceBad float64 `json:"ice"`    // hours with ice or frost
	Salt   float64 `json:"salt"`   // t, with that in brine
	Sand   float64 `json:"sand"`   // t
	LaneKm float64 `json:"laneKm"` // driven while working

	badKm, gripKm float64 // km of route times hours in a bad state, and times grip
	saltKm        float64 // km of route that are salted, over all rounds
}

// Risk is when ice is possible without being likely enough to treat for.
type Risk struct {
	At     time.Time `json:"at"`
	Chance float64   `json:"chance"`
}

// Plan is the advice for a route.
type Plan struct {
	At      time.Time `json:"at"`
	Km      float64   `json:"km"`
	Round   float64   `json:"round"` // hours
	Options []Option  `json:"options"`
	Risk    *Risk     `json:"risk,omitempty"`
}

// Input is what advice is made from.
type Input struct {
	Setup  Setup
	Guide  Guide
	At     time.Time // a full hour
	Pieces []Piece
	Done   [][]roadcast.Work // on each piece since At; may be nil
}

// Make works out the advice and compares it with other choices.
func Make(in Input, wait int) Plan {
	p := in.start()
	out := Plan{At: in.At, Km: math.Round(p.length/100) / 10, Round: math.Round(p.round*10) / 10}
	plow := p.run(Option{Key: PlowOnly}, nil)
	best := p.run(Option{Key: Advised}, nil)
	if best.Salt > 0 && !best.better(plow) {
		// All that salt changes nothing that anyone would notice.
		p.noSalt = true
		best = p.run(Option{Key: Advised}, nil)
	}
	out.Options = []Option{best}
	now := Option{Key: Now}
	if len(best.Acts) == 0 || best.Acts[0].At.Equal(in.At) {
		now.Same, now.Acts = true, []Act{}
		out.Options = append(out.Options, now)
	} else {
		out.Options = append(out.Options, p.run(now, &best.Acts[0]))
	}
	later := Option{Key: Wait, Wait: wait}
	if len(best.Acts) == 0 || !best.Acts[0].At.Before(in.At.Add(time.Duration(wait)*time.Hour)) {
		later.Same, later.Acts = true, []Act{}
		out.Options = append(out.Options, later)
	} else {
		out.Options = append(out.Options, p.run(later, nil))
	}
	out.Options = append(out.Options, plow, p.run(Option{Key: Nothing}, nil))

	// Ice that is possible where nothing is to be done.
	most := Risk{}
	for h := 1; h <= Hours; h++ {
		chance := 0.0
		for _, x := range in.Pieces {
			if h < len(x.Ice) {
				chance += x.Ice[h] * x.length() / p.length
			}
		}
		if chance > most.Chance {
			most = Risk{At: in.At.Add(time.Duration(h) * time.Hour), Chance: math.Round(chance*100) / 100}
		}
	}
	if len(best.Acts) == 0 && most.Chance >= 0.2 {
		out.Risk = &most
	}
	return out
}

type planner struct {
	Input
	length float64 // m
	round  float64 // hours
	every  int     // hours from one round to the next
	noSalt bool    // salt was found to change nothing
}

// better tells whether a choice is worth its salt when compared with another:
// for each km that a round salts, less time in a bad state or more grip.
func (o Option) better(than Option) bool {
	return than.badKm-o.badKm >= worthBad*o.saltKm || o.gripKm-than.gripKm >= worthGrip*o.saltKm
}

func (in Input) start() *planner {
	p := &planner{Input: in}
	for _, x := range in.Pieces {
		p.length += x.length()
	}
	p.round = in.Setup.RoundHours(p.length / 1000)
	p.every = min(max(int(math.Ceil(p.round-0.05)), p.Guide.Between, 1), 12)
	return p
}

// run goes through the hours and treats the road when the choice says so.
// first is a treatment to begin with.
func (p *planner) run(o Option, first *Act) Option {
	on := make([]roadcast.Lying, len(p.Pieces))
	works := make([][]roadcast.Work, len(p.Pieces))
	for i, x := range p.Pieces {
		on[i] = x.On
		if p.Done != nil {
			works[i] = slices.Clip(p.Done[i])
		}
	}
	o.Acts, o.Hours = []Act{}, []Hour{p.look(on)}
	next, sanded := p.rest(), -99
	do := func(h int, a Act, treated []int) {
		o.Acts = append(o.Acts, a)
		p.schedule(works, a, treated)
		next = h + p.every
		if a.Material == "sand" {
			sanded = h
			o.Sand += a.Kg / 1000
		} else {
			o.Salt += a.Kg / 1000
			if a.Material != "" {
				o.saltKm += a.LaneKm / float64(p.Setup.Lanes)
			}
		}
		o.LaneKm += a.LaneKm
	}
	for h := range Hours {
		switch {
		case h == 0 && first != nil:
			a := *first
			a.At = p.At
			do(h, a, p.within(a))
		case o.Key != Nothing && h >= next && h >= o.Wait:
			if a, treated := p.decide(o.Key, h, on, works, h-sanded); a != nil {
				do(h, *a, treated)
			}
		}
		for i, x := range p.Pieces {
			on[i] = x.Road.Lay(on[i], p.hour(h), x.Sky[h:h+2], works[i])[1]
			if !p.Setup.good(on[i]) {
				o.badKm += x.length() / 1000
			}
			o.gripKm += on[i].Grip(0) * x.length() / 1000
		}
		s := p.look(on)
		o.Hours = append(o.Hours, s)
		o.Bad += 1 - s.Good
		o.IceBad += s.Ice
	}
	tenth := func(v *float64) { *v = math.Round(*v*10) / 10 }
	for _, v := range []*float64{&o.Bad, &o.IceBad, &o.Sand, &o.LaneKm} {
		tenth(v)
	}
	o.Salt = math.Round(o.Salt*100) / 100
	return o
}

const (
	servedPlow = 0.5 // of the lanes, for a piece to count as plowed
	servedSalt = 3.0 // g/m2, for one to count as salted
)

// rest is for how many hours from now on no round leaves, because one was
// just done: when most of the route was served, and the time between rounds.
func (p *planner) rest() int {
	type done struct {
		at time.Time
		m  float64
	}
	var all []done
	for i, works := range p.Done {
		plow, salt := 0.0, 0.0
		for _, w := range slices.Backward(works) {
			plow += w.Plow
			if salt += w.Salt; plow >= servedPlow || salt >= servedSalt {
				all = append(all, done{w.At, p.Pieces[i].length()})
				break
			}
		}
	}
	slices.SortFunc(all, func(a, b done) int { return b.at.Compare(a.at) })
	m := 0.0
	for _, d := range all {
		if m += d.m; m >= wholeShare*p.length {
			return max(0, int(math.Ceil(d.at.Sub(p.At).Hours()))+p.every)
		}
	}
	return 0
}

func (p *planner) hour(h int) time.Time { return p.At.Add(time.Duration(h) * time.Hour) }

func (p *planner) look(on []roadcast.Lying) Hour {
	var s Hour
	for i, x := range p.Pieces {
		part := x.length() / p.length
		if p.Setup.good(on[i]) {
			s.Good += part
		}
		switch on[i].Condition() {
		case roadcast.Snow, roadcast.Slush:
			s.Snow += part
		case roadcast.Ice, roadcast.Frost:
			s.Ice += part
		}
		s.Grip += part * on[i].Grip(0)
	}
	for _, v := range []*float64{&s.Good, &s.Snow, &s.Ice, &s.Grip} {
		*v = math.Round(*v*100) / 100
	}
	return s
}

// schedule adds what a treatment does to each piece, when the trucks get there.
func (p *planner) schedule(works [][]roadcast.Work, a Act, treated []int) {
	total, done := 0.0, 0.0
	for _, i := range treated {
		total += p.Pieces[i].length()
	}
	for _, i := range treated {
		l := p.Pieces[i].length()
		w := roadcast.Work{At: a.At.Add(time.Duration((done + l/2) / total * a.Hours * float64(time.Hour)))}
		done += l
		if a.Plow {
			w.Plow = 1
		}
		switch a.Material {
		case "salt":
			w.Salt = p.Setup.grams(a.Rate)
		case "brine":
			w.Salt = a.Rate / LaneWidth
		}
		works[i] = append(slices.Clip(works[i]), w)
	}
}

// within returns the pieces that a treatment covers.
func (p *planner) within(a Act) (out []int) {
	for i, x := range p.Pieces {
		if a.Whole || slices.ContainsFunc(a.Parts, func(q Part) bool { return q.Road == x.RoadID && x.From >= q.From && x.To <= q.To }) {
			out = append(out, i)
		}
	}
	return out
}

const (
	needShare  = 0.05 // of the route has to need it
	wholeShare = 0.6  // from which on all of it is treated
	sandAgain  = 4    // hours until sand is spread again
	thick      = 0.15 // of the grip that a mm of ice or snow counts for beyond what it takes
	helps      = 0.03 // of what is wrong has to get better for salt to be worth it
	worthHours = 0.2  // hours less in a bad state make a round of salt worth it
	worthBad   = 0.1  // the same for all rounds together, for each km they salt
	worthGrip  = 0.05 // or this much more grip, times hours
	fewLeft    = 0.1  // mm of ice and snow; with less, the road clears by itself as soon as with salt
	enough     = 0.25 // of what the most salt gains may be left out for less of it
)

// decide says what to do at hour h, if anything. It is time once the road
// would not be as it should be before a round that leaves now is done.
func (p *planner) decide(key string, h int, on []roadcast.Lying, works [][]roadcast.Work, sinceSand int) (*Act, []int) {
	look := min(p.every+1, Hours-h)
	lead := min(max(int(math.Ceil(p.round-0.05)), 1), look)
	var bad []int
	need, bridge := 0.0, false
	first, cond := look+1, ""
	snow, ice := 0.0, 0.0
	runs := make([][]roadcast.Lying, len(p.Pieces))
	for i, x := range p.Pieces {
		runs[i] = x.Road.Lay(on[i], p.hour(h), x.Sky[h:h+look+1], works[i])
		for k, s := range runs[i][:lead+1] {
			if p.Setup.good(s) {
				continue
			}
			bad = append(bad, i)
			need += x.length()
			bridge = bridge || x.Road.Bridge
			if k < first {
				first, cond = k, s.Condition()
			}
			break
		}
	}
	if len(bad) == 0 || need < needShare*p.length && !bridge {
		return nil, nil
	}

	// The weather there until the next round.
	why := Why{From: p.hour(h + first), Condition: cond}
	var temps []float64
	water, white, most := 0.0, 0.0, 0.0
	for _, i := range bad {
		x := p.Pieces[i]
		low, part := math.Inf(1), x.length()/need
		for k := h; k <= h+look; k++ {
			low = min(low, x.Sky[k].Road)
			if k > h {
				water += part * x.Sky[k].Precip
				white += part * x.Sky[k].Precip * x.Sky[k].Snow
				most = max(most, x.Sky[k].Precip)
			}
		}
		temps = append(temps, low)
		snow = max(snow, runs[i][0].Snow, runs[i][min(1, look)].Snow)
		ice += part * runs[i][0].Ice
	}
	slices.Sort(temps)
	why.Temp = math.Round(temps[len(temps)/5]*10) / 10
	why.Water = math.Round(water*10) / 10
	switch {
	case water < 0.1 && snow >= 0.5:
		why.Kind = LightSnow
	case water < 0.1 && ice >= 0.3:
		why.Kind = Ice
	case water < 0.1:
		why.Kind = Frost
	case white >= 0.8*water && most > heavySnow:
		why.Kind = Snow
	case white >= 0.8*water:
		why.Kind = LightSnow
	case white <= 0.2*water:
		why.Kind = FreezingRain
	default:
		why.Kind = Mixed
	}

	treated := bad
	a := &Act{At: p.hour(h), Why: why}
	if need >= wholeShare*p.length {
		treated, a.Whole = make([]int, len(p.Pieces)), true
		need = p.length
		for i := range treated {
			treated[i] = i
		}
	} else {
		a.Parts = p.parts(bad)
	}
	a.LaneKm = math.Round(need/1000*float64(p.Setup.Lanes)*10) / 10
	a.Hours = math.Round(p.round*need/p.length*10) / 10
	if snow >= p.Guide.Plough { // a cm of fresh snow is about a mm of water
		a.Plow, a.Why.SnowCm = true, math.Round(snow*10)/10
	}

	// How slippery each choice leaves the road until the round after this one
	// is done, and how much is still on it.
	reach := min(2*p.every+1, Hours-h)
	slick := func(a Act) (sum, bad, left float64) {
		w := make([][]roadcast.Work, len(works))
		copy(w, works)
		p.schedule(w, a, treated)
		for _, i := range treated {
			x := p.Pieces[i]
			part := x.length() / need
			run := x.Road.Lay(on[i], p.hour(h), x.Sky[h:h+reach+1], w[i])[1:]
			for _, s := range run {
				sum += part * (roadcast.Surface{}.Grip(0) - s.Grip(0) + thick*min(s.Ice+s.Snow, 4))
				if !p.Setup.good(s) {
					bad += part
				}
			}
			if s := run[len(run)-1]; !p.Setup.good(s) {
				left += part * (s.Ice + s.Snow + s.Frost)
			}
		}
		return sum, bad, left
	}
	switch {
	case key == PlowOnly || !p.Setup.Salt && !p.Setup.Brine:
	case p.noSalt:
		a.Why.NoHelp = true
	default:
		if rate, ok := p.Guide.rate(why.Kind, why.Temp); !ok {
			a.Why.Cold = true
		} else {
			try := *a
			try.Material = "salt"
			// Brine is for a road that is to stay free of frost.
			if p.Setup.Brine && why.Kind == Frost && why.Temp >= brineLeast && !a.Plow {
				try.Material = "brine"
			}
			if try.Material == "brine" || p.Setup.Salt {
				a.Why.Least, a.Why.Most = rate.Least, rate.Most
				without, badWithout, leftWithout := slick(*a)
				try.Rate = rate.Most
				best, bad, _ := slick(try)
				if gain := without - best; gain < helps*without || badWithout-bad < worthHours && leftWithout < fewLeft {
					a.Why.NoHelp = true
				} else {
					for _, kg := range []float64{rate.Least, (rate.Least + rate.Most) / 2} {
						less := try
						less.Rate = math.Round(kg)
						if s, _, _ := slick(less); s <= best+enough*gain {
							try = less
							break
						}
					}
					try.Why = a.Why
					try.Kg = math.Round(try.Rate * a.LaneKm)
					if try.Material == "brine" {
						try.Litres = math.Round(try.Rate / brineKg)
					}
					return &try, treated
				}
			}
		}
	}
	slippery := slices.Contains([]string{roadcast.Ice, roadcast.Frost}, cond) || a.Plow
	if key != PlowOnly && p.Setup.Sand && p.Guide.Sand > 0 && slippery && sinceSand >= sandAgain {
		a.Material, a.Rate, a.Kg = "sand", p.Guide.Sand, math.Round(p.Guide.Sand*a.LaneKm)
		return a, treated
	}
	if !a.Plow {
		return nil, nil
	}
	return a, treated
}

// parts joins pieces that follow each other.
func (p *planner) parts(list []int) (out []Part) {
	for _, i := range list {
		x := p.Pieces[i]
		if n := len(out); n > 0 && out[n-1].Road == x.RoadID && out[n-1].To == x.From {
			out[n-1].To = x.To
			continue
		}
		out = append(out, Part{x.RoadID, x.From, x.To})
	}
	return out
}

// Round is one that somebody recorded, over all of a route. rate is in kg on
// a km of lane, or litres of brine.
func Round(s Setup, km float64, at time.Time, plow bool, material string, rate float64) Act {
	a := Act{At: at, Hours: math.Round(s.RoundHours(km)*10) / 10, Plow: plow, Material: material, Rate: rate, Whole: true, LaneKm: math.Round(km*float64(s.Lanes)*10) / 10}
	switch material {
	case "":
		a.Rate = 0
	case "brine":
		a.Litres, a.Rate = rate, math.Round(rate*brineKg*10)/10
	}
	a.Kg = math.Round(a.Rate * a.LaneKm)
	return a
}

// BrineSalt is how much salt is in some litres of brine, in kg.
func BrineSalt(litres float64) float64 { return litres * brineKg }
