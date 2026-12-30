package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

// yearOf returns the building in the path to its people, with the months of
// ?year=, or of this year.
func (s *Server) yearOf(w http.ResponseWriter, r *http.Request, c *caller) (setup building.Setup, months []building.YearMonth, year int, today string, ok bool) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return setup, nil, 0, "", false
	}
	now := s.now().In(setup.Zone())
	if year = now.Year(); r.URL.Query().Has("year") {
		if year, err = strconv.Atoi(r.URL.Query().Get("year")); err != nil || year < 2000 || year > now.Year() {
			writeError(w, http.StatusBadRequest, "year is one like 2026, and not in the future")
			return setup, nil, 0, "", false
		}
	}
	by, err := s.db.BuildingHistory(r.Context(), []string{d.ID}, strconv.Itoa(year)+"-01-01")
	if err != nil {
		s.fail(w, r, err)
		return setup, nil, 0, "", false
	}
	today = now.Format(time.DateOnly)
	return setup, setup.Year(by[d.ID], year, today), year, today, true
}

type yearFuel struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Unit string  `json:"unit"` // as its meter counts
	KWh  float64 `json:"kwh"`  // in one of it
}

// buildingYear returns the months of a year, as a city asks for them, and
// what the building may give off.
func (s *Server) buildingYear(w http.ResponseWriter, r *http.Request, c *caller) {
	setup, months, year, today, ok := s.yearOf(w, r, c)
	if !ok {
		return
	}
	fuels := []yearFuel{}
	for _, f := range building.Fuels {
		for _, m := range setup.Meters {
			if m.Fuel == f.ID {
				u, _ := setup.Sold(f.ID)
				fuels = append(fuels, yearFuel{f.ID, f.Name, u.ID, u.KWh})
				break
			}
		}
	}
	out := map[string]any{"year": year, "today": today, "currency": setup.Currency, "months": months, "fuels": fuels}
	if l := setup.Limit; l != nil && setup.Area > 0 {
		out["limit"] = map[string]any{"carbon": l.PerArea * setup.Area, "price": l.Price}
	}
	writeJSON(w, http.StatusOK, out)
}

// buildingYearCSV returns the months of ?fuel= like bills: first day, last
// day, use and cost. Cities want no estimates, so months that are not over or
// miss a day are left out.
func (s *Server) buildingYearCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	setup, months, year, today, ok := s.yearOf(w, r, c)
	if !ok {
		return
	}
	id := r.URL.Query().Get("fuel")
	u, err := setup.Sold(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+"-"+strconv.Itoa(year)+`.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write([]string{"Start Date", "End Date", "Usage (" + u.ID + ")", "Cost (" + setup.Currency + ")"})
	rate := setup.Rate(id)
	for _, m := range months {
		if !m.Over(today) {
			continue
		}
		cost := ""
		if rate.Cost != nil {
			cost = strconv.FormatFloat(m.Fuels[id]**rate.Cost, 'f', 2, 64)
		}
		_ = out.Write([]string{m.From, m.To, strconv.FormatFloat(m.Fuels[id]/u.KWh, 'f', 1, 64), cost})
	}
	out.Flush()
}
