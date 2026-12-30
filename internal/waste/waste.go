package waste

import (
	"math"
	"time"
)

const (
	// Quiet is after how long without a reading nothing is known of a bin.
	// Many sensors send once a day.
	Quiet = 50 * time.Hour
	// Brim is from how many % on a bin may run over.
	Brim = 95
	// jump is how many points at once are only believed when the next reading
	// says the same: a bag below the sensor looks like a full bin.
	jump = 30
	near = 15
	// memory is how much of the bin's past counts at each emptying.
	memory = 0.6
	// slowest is a pace, in points a day, below which no day is named.
	slowest = 0.3
)

// Reading is how full a bin is, in %.
type Reading struct {
	Time time.Time
	Fill float64
}

// Bin is what is known of one bin.
type Bin struct {
	Fill    float64    `json:"fill"`
	Seen    time.Time  `json:"seen"`
	Base    float64    `json:"base"`              // how full it was at Since
	Since   time.Time  `json:"since"`             // when it was emptied, or first seen
	Emptied bool       `json:"emptied,omitempty"` // it was, at Since
	Topped  *time.Time `json:"topped,omitempty"`  // since when it is full to the brim, so that it can't get fuller
	Doubt   *Reading   `json:"doubt,omitempty"`   // a jump that nothing confirms yet
	Rise    float64    `json:"rise"`              // points in Days, of the times before
	Days    float64    `json:"days"`
}

// Emptied is one time that a bin was emptied.
type Emptied struct {
	Time   time.Time `json:"time"`
	Before float64   `json:"before"` // % full
	After  float64   `json:"after"`
	Days   float64   `json:"days,omitempty"` // since the time before, if that is known
}

// Follow goes on with a bin by its readings, the oldest first, and returns
// when it was emptied.
func (b *Bin) Follow(list []Reading) []Emptied {
	var out []Emptied
	for _, r := range list {
		if b.Seen.IsZero() {
			b.Since, b.Base = r.Time, r.Fill
			b.take(r)
			continue
		}
		last := b.Seen
		if b.Doubt != nil {
			last = b.Doubt.Time
		}
		if !r.Time.After(last) {
			continue
		}
		if d := b.Doubt; d != nil {
			b.Doubt = nil
			if math.Abs(r.Fill-d.Fill) <= near {
				if e, ok := b.settle(*d); ok {
					out = append(out, e)
				}
				b.take(r)
				continue
			}
		}
		if by := r.Fill - b.Fill; by >= jump || by <= -jump || b.empties(r) {
			b.Doubt = &r
			continue
		}
		b.take(r)
	}
	return out
}

func (b *Bin) empties(r Reading) bool {
	return b.Fill-r.Fill >= jump || r.Fill <= 15 && b.Fill-r.Fill >= 10
}

func (b *Bin) take(r Reading) {
	b.Fill, b.Seen = r.Fill, r.Time
	if r.Fill < Brim {
		b.Topped = nil
	} else if b.Topped == nil {
		b.Topped = &r.Time
	}
}

// settle believes a jump.
func (b *Bin) settle(r Reading) (Emptied, bool) {
	if !b.empties(r) {
		b.take(r)
		return Emptied{}, false
	}
	e := Emptied{Time: r.Time, Before: b.Fill, After: r.Fill}
	if b.Emptied {
		e.Days = math.Round(r.Time.Sub(b.Since).Hours()/24*10) / 10
	}
	rise, days := b.now()
	b.Rise, b.Days = b.Rise*memory+rise, b.Days*memory+days
	b.Base, b.Since, b.Emptied, b.Topped = r.Fill, r.Time, true, nil
	b.take(r)
	return e, true
}

// now is how much it rose since it was emptied, and in how many days.
func (b *Bin) now() (rise, days float64) {
	end := b.Seen
	if b.Topped != nil {
		end = *b.Topped
	}
	return max(0, b.Fill-b.Base), end.Sub(b.Since).Hours() / 24
}

// Pace is how many points it rises in a day, if that is known.
func (b *Bin) Pace() (float64, bool) {
	rise, days := b.now()
	if days += b.Days; days < 1 {
		return 0, false
	}
	return (b.Rise + rise) / days, true
}

// Known says whether something is known of it now.
func (b *Bin) Known(now time.Time) bool {
	return b != nil && !b.Seen.IsZero() && now.Sub(b.Seen) <= Quiet
}

// At is when it reaches a limit at its usual pace. It returns false if
// nothing can be said.
func (b *Bin) At(limit float64) (time.Time, bool) {
	if b.Fill >= limit {
		return b.Seen, true
	}
	pace, ok := b.Pace()
	if !ok || pace < slowest {
		return time.Time{}, false
	}
	return b.Seen.Add(time.Duration((limit - b.Fill) / pace * 24 * float64(time.Hour))).Truncate(time.Minute), true
}

// State is how the bins of an area are doing.
type State struct {
	Time    time.Time `json:"time"`
	Bins    int       `json:"bins"`
	Due     int       `json:"due"`  // at the limit
	Soon    int       `json:"soon"` // or within the days that a round looks ahead
	Full    int       `json:"full"` // to the brim
	Silent  int       `json:"silent"`
	Average float64   `json:"average"`
	Wrote   time.Time `json:"wrote,omitzero"` // streams
}

// Judge counts them.
func Judge(bins map[string]*Bin, ids []string, s Setup, now time.Time) *State {
	x := &State{Time: now, Bins: len(ids)}
	sum := 0.0
	for _, id := range ids {
		b := bins[id]
		if !b.Known(now) {
			x.Silent++
			continue
		}
		sum += b.Fill
		if b.Fill >= Brim {
			x.Full++
		}
		if b.Fill >= s.Limit {
			x.Due++
		}
		if Needs(b, s, *s.Ahead, now) {
			x.Soon++
		}
	}
	if n := x.Bins - x.Silent; n > 0 {
		x.Average = math.Round(sum/float64(n)*10) / 10
	} else {
		return nil
	}
	return x
}

// Needs says whether a bin belongs on a round that looks some days ahead.
func Needs(b *Bin, s Setup, ahead float64, now time.Time) bool {
	at, ok := b.At(s.Limit)
	return ok && !at.After(now.Add(time.Duration(ahead*24*float64(time.Hour))))
}
