package flood

import "time"

// Bin is the time over which only the highest water counts for events.
const Bin = 10 * time.Minute

// apart is how long the water must be lower until the next high water is
// another event.
const apart = 3 * time.Hour

// Event is one time of high water.
type Event struct {
	Began   time.Time  `json:"began"`
	Last    time.Time  `json:"last"` // when the water was high last
	Ended   bool       `json:"ended"`
	Peak    float64    `json:"peak"` // m
	PeakAt  time.Time  `json:"peakAt"`
	Reached *time.Time `json:"reached,omitempty"` // when the water came onto the road
	Minutes int        `json:"minutes"`           // on the road
	Road    float64    `json:"road"`              // the height of the road then
	Warned  *time.Time `json:"warned,omitempty"`  // when it was first said that the road is at risk
}

// Events goes through the highest water of each Bin, the oldest first, and
// returns the events in it. open is one that has not ended yet, or nil.
func Events(bins []Reading, s Setup, open *Event) []Event {
	var out []Event
	if open != nil {
		out = append(out, *open)
	}
	for _, b := range bins {
		n := len(out)
		on := n > 0 && !out[n-1].Ended
		if on && b.Time.Sub(out[n-1].Last) > apart {
			out[n-1].Ended, on = true, false
		}
		if b.Value < *s.Watch {
			continue
		}
		if !on {
			out = append(out, Event{Began: b.Time, Peak: b.Value, PeakAt: b.Time})
			n++
		}
		x := &out[n-1]
		x.Last, x.Road = b.Time, s.Road
		if b.Value > x.Peak {
			x.Peak, x.PeakAt = b.Value, b.Time
		}
		x.Peak = round(x.Peak, 3)
		if b.Value >= s.Road {
			if x.Reached == nil {
				at := b.Time
				x.Reached = &at
			}
			x.Minutes += int(Bin.Minutes())
		}
	}
	return out
}
