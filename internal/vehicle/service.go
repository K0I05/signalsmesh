package vehicle

import "time"

// Side is how one direction of a road was served.
type Side struct {
	PlowedAt  *time.Time `json:"plowedAt,omitempty"`  // since when all of it has been plowed
	TreatedAt *time.Time `json:"treatedAt,omitempty"` // and treated
	// How much of it was, 0 to 1, since the oldest pass looked at.
	PlowedShare  float64    `json:"plowedShare"`
	TreatedShare float64    `json:"treatedShare"`
	LastPass     *time.Time `json:"lastPass,omitempty"`
}

// Service is how a road was served.
type Service struct {
	Length  float64 `json:"length"` // metres
	Along   Side    `json:"along"`  // in the direction of its path
	Against *Side   `json:"against,omitempty"`
}

// ServiceOf sums up passes over a road, the newest first.
func ServiceOf(r *Road, passes []Pass) Service {
	s := Service{Length: r.Length()}
	side := func(back bool) Side {
		var mine []Pass
		for _, p := range passes {
			if p.Back == back {
				mine = append(mine, p)
			}
		}
		var out Side
		at := func(part func(Pass) []Range, share *float64) *time.Time {
			t, x := Since(s.Length, mine, part)
			*share = tidy(x)
			if t.IsZero() {
				return nil
			}
			return &t
		}
		out.PlowedAt = at(func(p Pass) []Range { return p.Plowed }, &out.PlowedShare)
		out.TreatedAt = at(func(p Pass) []Range { return p.Treated }, &out.TreatedShare)
		if len(mine) > 0 {
			out.LastPass = &mine[0].End
		}
		return out
	}
	s.Along = side(false)
	if !r.OneWay {
		x := side(true)
		s.Against = &x
	}
	return s
}

// Plowed is since when the whole road has been plowed, in both directions if
// it has two. It is zero if it has not.
func (s Service) Plowed() time.Time {
	return s.older(func(x Side) *time.Time { return x.PlowedAt })
}

// Treated is the same for salt and other material.
func (s Service) Treated() time.Time {
	return s.older(func(x Side) *time.Time { return x.TreatedAt })
}

func (s Service) older(of func(Side) *time.Time) time.Time {
	a := of(s.Along)
	if a == nil {
		return time.Time{}
	}
	if s.Against == nil {
		return *a
	}
	if b := of(*s.Against); b == nil {
		return time.Time{}
	} else if b.Before(*a) {
		return *b
	}
	return *a
}
