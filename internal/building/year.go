package building

import (
	"fmt"
	"time"
)

// Limit is how much carbon a building may give off, by the law of a city or
// a goal of its own.
type Limit struct {
	PerArea float64 `json:"perArea"`         // kg CO₂e per m² in a year
	Price   float64 `json:"price,omitempty"` // of each tonne above it
}

// YearMonth is a month of a year. Only days with readings of all meters are
// added up; if Days is less than Of, some are missing.
type YearMonth struct {
	From string `json:"from"`
	To   string `json:"to"`
	Of   int    `json:"of"` // days that it has, or has had so far
	Sum
	Fuels map[string]float64 `json:"fuels"` // kWh
}

// Over says whether a month is over and nothing of it is missing.
func (m YearMonth) Over(today string) bool { return m.To < today && m.Days == m.Of }

// Year adds up the days of a calendar year by month. Months that have not
// begun are left out.
func (s Setup) Year(days []DayUse, year int, today string) []YearMonth {
	out := []YearMonth{}
	for m := time.January; m <= time.December; m++ {
		from := time.Date(year, m, 1, 0, 0, 0, 0, time.UTC)
		to := from.AddDate(0, 1, -1)
		x := YearMonth{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Of: to.Day(), Fuels: map[string]float64{}}
		if x.From >= today {
			break
		}
		if x.To >= today {
			if t, err := time.Parse(time.DateOnly, today); err == nil {
				x.Of = t.Day() - 1
			}
		}
		var mine []DayUse
		for _, d := range days {
			if d.Day >= x.From && d.Day <= x.To && d.Day < today {
				mine = append(mine, d)
				if d.whole() {
					for id, e := range d.Fuels {
						x.Fuels[id] += e.Used
					}
				}
			}
		}
		x.Sum = s.Sum(mine, x.From, x.To)
		out = append(out, x)
	}
	return out
}

// Sold is the unit in which a building counts a fuel, and kWh in one of it:
// that of its first meter that counts.
func (s Setup) Sold(id string) (Unit, error) {
	f, ok := fuel(id)
	if !ok {
		return Unit{}, fmt.Errorf("%q is not a kind of energy that we know", id)
	}
	for _, m := range s.Meters {
		if u, ok := f.unit(m.Unit); ok && m.Fuel == id && !m.Now {
			return u, nil
		}
	}
	return Unit{"kWh", 1}, nil
}
