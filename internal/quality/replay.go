package quality

import (
	"cmp"
	"slices"
	"time"
)

// Sample is what a device sent at one time.
type Sample struct {
	TS     time.Time
	Values map[string]any
}

// Report is what the checks make of past readings.
type Report struct {
	From    time.Time      `json:"from"`
	To      time.Time      `json:"to"`
	Reports int            `json:"reports"`
	Cut     bool           `json:"cut"` // there were too many readings; the older ones are left out
	Streams []StreamReport `json:"streams"`
}

// StreamReport is that for one stream.
type StreamReport struct {
	Stream   string        `json:"stream"`
	Readings int           `json:"readings"`
	Suspect  int           `json:"suspect"`
	Bad      int           `json:"bad"`
	Checks   []CheckReport `json:"checks"` // that failed, most often first
}

// CheckReport is how often a check failed, and where first.
type CheckReport struct {
	Check string    `json:"check"`
	Count int       `json:"count"`
	First time.Time `json:"first"`
	Value any       `json:"value"`
}

// Replay checks samples, oldest first, as if they came in one after the
// other.
func (p *Profile) Replay(samples []Sample) Report {
	out := Report{Reports: len(samples), Streams: []StreamReport{}}
	last := map[string]Last{}
	at := map[string]int{}
	for _, sm := range samples {
		for stream, r := range p.Check(sm.TS, sm.TS, sm.Values, last) {
			i, ok := at[stream]
			if !ok {
				i = len(out.Streams)
				at[stream] = i
				out.Streams = append(out.Streams, StreamReport{Stream: stream, Checks: []CheckReport{}})
			}
			s := &out.Streams[i]
			s.Readings++
			switch r.Mark {
			case Suspect:
				s.Suspect++
			case Bad:
				s.Bad++
			}
			for _, c := range r.Checks {
				j := slices.IndexFunc(s.Checks, func(x CheckReport) bool { return x.Check == c })
				if j < 0 {
					j = len(s.Checks)
					s.Checks = append(s.Checks, CheckReport{Check: c, First: sm.TS, Value: sm.Values[stream]})
				}
				s.Checks[j].Count++
			}
		}
	}
	for _, s := range out.Streams {
		slices.SortStableFunc(s.Checks, func(a, b CheckReport) int { return cmp.Or(b.Count-a.Count, cmp.Compare(a.Check, b.Check)) })
	}
	slices.SortFunc(out.Streams, func(a, b StreamReport) int { return cmp.Compare(a.Stream, b.Stream) })
	return out
}
