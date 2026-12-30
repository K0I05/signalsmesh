package building

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxTenants is how many tenants a building can have, those of the past
// included.
const MaxTenants = 400

// Tenant is who rents a part of a building.
type Tenant struct {
	Name  string  `json:"name"`
	Place string  `json:"place,omitempty"` // its floors or its suite
	Area  float64 `json:"area,omitempty"`  // m²
	// Starts and Ends are its first and its last day. It sees no other days:
	// before and after, the same meters count for somebody else.
	Starts string  `json:"starts"`
	Ends   string  `json:"ends,omitempty"`
	Meters []Meter `json:"meters"`
	// WorkspaceID is the workspace whose people see this tenant's energy.
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// Check looks for mistakes, and fills in what is usual.
func (t *Tenant) Check() error {
	t.Name, t.Place = strings.TrimSpace(t.Name), strings.TrimSpace(t.Place)
	_, err := time.Parse(time.DateOnly, t.Starts)
	_, err2 := time.Parse(time.DateOnly, t.Ends)
	switch {
	case t.Name == "" || len(t.Name) > 200 || len(t.Place) > 200:
		return errors.New("a tenant needs a name of at most 200 characters")
	case !(t.Area >= 0 && t.Area <= 5e6):
		return errors.New("area is in m², up to 5,000,000")
	case err != nil || t.Ends != "" && err2 != nil:
		return errors.New("a tenant needs its first day, like 2026-05-01")
	case t.Ends != "" && t.Ends < t.Starts:
		return errors.New("the last day comes before the first")
	case len(t.Meters) > maxParts:
		return fmt.Errorf("at most %d meters", maxParts)
	}
	seen := map[Point]bool{}
	for i := range t.Meters {
		m := &t.Meters[i]
		if err := m.check(); err != nil {
			return err
		}
		if seen[m.Point] {
			return errors.New("each meter needs its own device and stream")
		}
		seen[m.Point] = true
	}
	if t.Meters == nil {
		t.Meters = []Meter{}
	}
	return nil
}

// There reports whether it is a tenant on a day.
func (t Tenant) There(day string) bool {
	return day >= t.Starts && (t.Ends == "" || day <= t.Ends)
}

// Clash says why two tenants of a building can't both be as they are, and
// nothing if they can: a meter counts for one of them on a day, and always
// the same.
func (t Tenant) Clash(o Tenant) error {
	together := (o.Ends == "" || t.Starts <= o.Ends) && (t.Ends == "" || o.Starts <= t.Ends)
	for _, m := range t.Meters {
		i := slices.IndexFunc(o.Meters, func(x Meter) bool { return x.Point == m.Point })
		if i < 0 {
			continue
		}
		if together {
			return fmt.Errorf("a meter also counts for %s at that time", o.Name)
		}
		if o.Meters[i] != m {
			return fmt.Errorf("a meter counts something else for %s", o.Name)
		}
	}
	return nil
}

// Month is what somebody used in a month.
type Month struct {
	Month string `json:"month"` // like 2026-12
	Of    int    `json:"of"`    // how many days of it there are to count
	Sum
	Fuels map[string]Energy `json:"fuels"`
}

// Months adds up days by month, the oldest first. Days without readings of
// all meters are counted in Of, and not added.
func (s Setup) Months(days []DayUse) []Month {
	out := []Month{}
	for len(days) > 0 {
		m := Month{Month: days[0].Day[:7], Fuels: map[string]Energy{}}
		for m.Of < len(days) && days[m.Of].Day[:7] == m.Month {
			if d := days[m.Of]; d.whole() {
				for id, e := range d.Fuels {
					v := m.Fuels[id]
					m.Fuels[id] = Energy{v.Used + e.Used, v.Off + e.Off}
				}
			}
			m.Of++
		}
		m.Sum = s.Sum(days[:m.Of], days[0].Day, days[m.Of-1].Day)
		out, days = append(out, m), days[m.Of:]
	}
	return out
}

// Shape is the usual power in each hour of the day, kW.
type Shape struct {
	Open   [24]*float64 `json:"open"`
	Closed [24]*float64 `json:"closed"` // on days when the building is closed
}

// ShapeOf works it out from the hours of some meters on days that count.
// Each hour of a day only counts with readings of all meters.
func (s Setup) ShapeOf(meters [][]Use, counts func(day string) bool) Shape {
	type sum struct{ used, known, n float64 }
	z := s.Zone()
	at := map[time.Time]*sum{}
	for _, list := range meters {
		for _, u := range list {
			x := at[u.Hour]
			if x == nil {
				x = &sum{known: 1}
				at[u.Hour] = x
			}
			x.used, x.known, x.n = x.used+u.Used, min(x.known, u.Known), x.n+1
		}
	}
	var sums [2][24]sum
	open := map[string]int{}
	for t, x := range at {
		l := t.In(z)
		day := l.Format(time.DateOnly)
		if x.known < 0.9 || int(x.n) != len(meters) || !counts(day) {
			continue
		}
		k, ok := open[day]
		if !ok {
			y, m, d := l.Date()
			if len(s.On(time.Date(y, m, d, 0, 0, 0, 0, z)).Open) == 0 {
				k = 1
			}
			open[day] = k
		}
		c := &sums[k][l.Hour()]
		c.used, c.known = c.used+x.used, c.known+x.known
	}
	var out Shape
	for k, to := range []*[24]*float64{&out.Open, &out.Closed} {
		for h, c := range sums[k] {
			if c.known > 0 {
				v := c.used / c.known
				to[h] = &v
			}
		}
	}
	return out
}
