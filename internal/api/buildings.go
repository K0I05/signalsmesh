package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/twin"
)

const (
	// buildingSpan is over how many whole days buildings are compared.
	buildingSpan = 30
	// buildingShown is how many days of a building are sent.
	buildingShown = 400
	// buildingComing is how far ahead it lists days that are not usual.
	buildingComing = 60
	// longest is how many episodes of a piece of equipment are sent.
	longest = 5
)

func (s *Server) buildingRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/building-options", s.buildingOptions)
	auth("GET /api/v1/buildings", s.listBuildings)
	auth("GET /api/v1/buildings/{id}", s.building)
	auth("GET /api/v1/buildings/{id}/days.csv", s.buildingDaysCSV)
	auth("GET /api/v1/buildings/{id}/year", s.buildingYear)
	auth("GET /api/v1/buildings/{id}/year.csv", s.buildingYearCSV)
	auth("GET /api/v1/resources/{id}/contains", s.contents)
}

// buildingOptions returns what the settings of a building can say.
func (s *Server) buildingOptions(w http.ResponseWriter, _ *http.Request, _ *caller) {
	writeJSON(w, http.StatusOK, map[string]any{"types": building.Types, "kinds": building.Kinds, "fuels": building.Fuels, "regions": building.Regions, "holidays": building.Holidays})
}

type buildingView struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	WorkspaceID string           `json:"workspaceId"`
	Setup       *building.Setup  `json:"setup,omitempty"`
	Open        bool             `json:"open"`
	InUse       bool             `json:"inUse"`          // equipment may run
	Next        *time.Time       `json:"next,omitempty"` // when it opens or closes
	Running     []engine.Running `json:"running"`        // although it is closed
	RunningCost []*float64       `json:"runningCost"`
	Last        building.Sum     `json:"last"` // of the last whole days
	Change      *building.Change `json:"change,omitempty"`
	Problem     string           `json:"problem,omitempty"`
	Pending     bool             `json:"pending,omitempty"` // its past is still being worked out
	Floors      bool             `json:"floors,omitempty"`  // has some, only in the list
}

// buildingView puts one building together. days are those that it has, in
// order.
func (s *Server) buildingView(r *http.Request, d model.Resource, x store.Building, days []building.DayUse) (v buildingView, own building.Setup, names map[string]string, base *building.Baseline, err error) {
	v = buildingView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Note, Running: []engine.Running{}, RunningCost: []*float64{}}
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		v.Problem = err.Error()
		return v, setup, nil, nil, nil
	}
	v.Setup = &setup
	if own, names, _, err = s.eng.OwnParts(r.Context(), d.OwnerWorkspace, setup); err != nil {
		return
	}
	if !setup.Enabled {
		v.Problem = ""
		return
	}
	now := s.now()
	var next time.Time
	v.Open, v.InUse, next, _ = setup.Now(now)
	if !next.IsZero() {
		v.Next = &next
	}
	v.Pending = x.Filled.IsZero() || now.Sub(x.Filled) > time.Hour
	if v.Running, err = s.eng.RunsClosed(r.Context(), d.ID, own, names, now); err != nil {
		return
	}
	for _, run := range v.Running {
		var cost *float64
		i := slices.IndexFunc(own.Equipment, func(e building.Item) bool { return e.Point == run.Point })
		if rate := own.Rate(own.Equipment[i].Fuel); rate.Cost != nil && run.KWh > 0 {
			c := *rate.Cost * run.KWh
			cost = &c
		}
		v.RunningCost = append(v.RunningCost, cost)
	}
	day := func(back int) string { return now.In(setup.Zone()).AddDate(0, 0, -back).Format(time.DateOnly) }
	v.Last = setup.Sum(days, day(buildingSpan), day(1))
	// Today is not over.
	whole := days
	if i := slices.IndexFunc(days, func(x building.DayUse) bool { return x.Day >= day(0) }); i >= 0 {
		whole = days[:i]
	}
	base, v.Change = building.Learn(whole, day(building.Recent))
	return
}

// listBuildings returns the buildings of ?workspace= and those inside it, for
// people of those workspaces.
func (s *Server) listBuildings(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.ResourcesIn(ctx, nonNil(wss), model.KindAsset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by := map[string]model.Resource{}
	ids := make([]string, len(list))
	for i, d := range list {
		ids[i], by[d.ID] = d.ID, d
	}
	found, err := s.db.Buildings(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids = ids[:0]
	for _, x := range found {
		ids = append(ids, x.ID)
	}
	days, err := s.db.BuildingHistory(ctx, ids, s.now().AddDate(0, 0, -buildingShown).Format(time.DateOnly))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	floors, err := s.db.WithFloors(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]buildingView, len(found))
	for i, x := range found {
		if out[i], _, _, _, err = s.buildingView(r, by[x.ID], x, days[x.ID]); err != nil {
			s.fail(w, r, err)
			return
		}
		out[i].Floors = floors[x.ID]
	}
	slices.SortFunc(out, func(a, b buildingView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "span": buildingSpan})
}

// ownBuilding returns the building in the path to people of its workspace.
// A share of its asset shows its streams, not its settings and its days.
func (s *Server) ownBuilding(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, store.Building, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, store.Building{}, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the building's workspace see its energy and equipment")
		return d, store.Building{}, false
	}
	x, err := s.db.BuildingOf(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this asset is not a building")
		return d, x, false
	} else if err != nil {
		s.fail(w, r, err)
		return d, x, false
	}
	return d, x, true
}

type equipmentView struct {
	building.Item
	Name     string                `json:"name"`
	Week     [7][24]*building.Cell `json:"week"`     // from Monday, on average
	Findings []building.Finding    `json:"findings"` // what looks wrong in its schedule
	Episodes []building.Episode    `json:"episodes"` // the longest in the last weeks, the newest first
	Used     float64               `json:"used"`     // kWh in the last weeks
	Lost     float64               `json:"lost"`     // of that while closed
	LostCost *float64              `json:"lostCost,omitempty"`
	Hours    float64               `json:"hours"` // while closed
	// Since when it does so again and again. SinceFirst is set when that is as
	// far back as its hours are kept, or as there are readings.
	Since      string `json:"since,omitempty"`
	SinceFirst bool   `json:"sinceFirst,omitempty"`
}

// building returns one building with its equipment and its days.
func (s *Server) building(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	days, err := s.db.BuildingHistory(ctx, []string{d.ID}, s.now().AddDate(0, 0, -buildingShown).Format(time.DateOnly))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := struct {
		buildingView
		Names     map[string]string        `json:"names"` // of its devices
		Equipment []equipmentView          `json:"equipment"`
		Baseline  *building.Baseline       `json:"baseline,omitempty"`
		Days      []building.DayUse        `json:"days"`
		Rates     map[string]building.Rate `json:"rates"`
		Coming    []building.Day           `json:"coming"` // days that are not usual
		Today     string                   `json:"today"`
		CanEdit   bool                     `json:"canEdit"`
	}{Days: nonNil(days[d.ID]), Equipment: []equipmentView{}, Rates: map[string]building.Rate{}, Coming: []building.Day{}, CanEdit: c.can(d.OwnerWorkspace, "editor")}
	var own building.Setup
	if out.buildingView, own, out.Names, out.Baseline, err = s.buildingView(r, d, x, out.Days); err != nil {
		s.fail(w, r, err)
		return
	}
	if out.Setup == nil || !out.Setup.Enabled {
		writeJSON(w, http.StatusOK, out)
		return
	}
	now := s.now().In(own.Zone())
	out.Today, out.Coming = now.Format(time.DateOnly), own.Coming(now, buildingComing)
	for _, f := range building.Fuels {
		out.Rates[f.ID] = own.Rate(f.ID)
	}
	// Whole days, so that each day of the week is in it as often.
	y, m, day := now.Date()
	to := time.Date(y, m, day, 0, 0, 0, 0, now.Location())
	from := to.AddDate(0, 0, -engine.EpisodesBack)
	parts, err := s.db.BuildingUse(ctx, d.ID, to.AddDate(0, 0, -store.BuildingHours), now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, e := range own.Equipment {
		v := equipmentView{Item: e, Name: out.Names[e.Device], Episodes: []building.Episode{}, Findings: []building.Finding{}}
		if i := slices.IndexFunc(parts, func(p store.PartUse) bool { return !p.Meter && p.Point == e.Point }); i >= 0 {
			all := parts[i].Hours
			v.Since, v.SinceFirst = own.Since(all)
			if j := slices.IndexFunc(all, func(u building.Use) bool { return !u.Hour.Before(from) }); j >= 0 {
				all = all[j:]
			} else {
				all = nil
			}
			whole := all[:slices.IndexFunc(append(slices.Clone(all), building.Use{Hour: to}), func(u building.Use) bool { return !u.Hour.Before(to) })]
			v.Week, v.Findings = own.Week(whole), own.Findings(whole)
			for _, u := range whole {
				v.Used, v.Lost, v.Hours = v.Used+u.Used, v.Lost+u.UsedOff, v.Hours+u.Off
			}
			if rate := own.Rate(e.Fuel); rate.Cost != nil && v.Used > 0 {
				cost := v.Lost * *rate.Cost
				v.LostCost = &cost
			}
			eps := building.Episodes(all, own.Used(from, now))
			slices.SortFunc(eps, func(a, b building.Episode) int { return int(b.Hours*60) - int(a.Hours*60) })
			eps = eps[:min(len(eps), longest)]
			slices.SortFunc(eps, func(a, b building.Episode) int { return b.Start.Compare(a.Start) })
			v.Episodes = append(v.Episodes, eps...)
		}
		out.Equipment = append(out.Equipment, v)
	}
	slices.SortStableFunc(out.Equipment, func(a, b equipmentView) int { return int(b.Hours*60) - int(a.Hours*60) })
	writeJSON(w, http.StatusOK, out)
}

// buildingDaysCSV returns the days of a building for a spreadsheet.
func (s *Server) buildingDaysCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	by, err := s.db.BuildingHistory(r.Context(), []string{d.ID}, s.now().AddDate(0, 0, -store.BuildingDays).Format(time.DateOnly))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	days := by[d.ID]
	var fuels []building.Fuel
	for _, f := range building.Fuels {
		if slices.ContainsFunc(days, func(x building.DayUse) bool { _, ok := x.Fuels[f.ID]; return ok }) {
			fuels = append(fuels, f)
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="building-days.csv"`)
	out := csv.NewWriter(w)
	head := []string{"day", "open", "hours with readings"}
	for _, f := range fuels {
		head = append(head, f.Name+" (kWh)", f.Name+" while closed (kWh)")
	}
	head = append(head, "equipment while closed (kWh)", "outside (°C)", "cost ("+setup.Currency+")", "carbon (kg CO2e)")
	_ = out.Write(head)
	num := func(v *float64, places int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', places, 64)
	}
	for _, x := range days {
		open := "no"
		if x.Open {
			open = "yes"
		}
		row := []string{x.Day, open, fmt.Sprintf("%.1f", x.Known)}
		for _, f := range fuels {
			e := x.Fuels[f.ID]
			row = append(row, num(&e.Used, 1), num(&e.Off, 1))
		}
		sum := setup.Sum([]building.DayUse{x}, x.Day, x.Day)
		_ = out.Write(append(row, num(&sum.Lost, 1), num(x.Outside, 1), num(sum.Cost, 2), num(sum.Carbon, 1)))
	}
	out.Flush()
}

// contents returns the devices that a place contains, by the relationships
// that the caller may see, also those in the places inside it.
func (s *Server) contents(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	ctx := r.Context()
	known := map[string]bool{d.ID: true}
	next, all := []string{d.ID}, []string{}
	for len(next) > 0 && len(all) < twin.MaxNodes {
		edges, err := s.db.EdgesOf(ctx, next, s.now())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		at := map[string]bool{}
		for _, id := range next {
			at[id] = true
		}
		next = nil
		for _, e := range edges {
			if e.Kind == twin.Contains && at[e.From] && !known[e.To] {
				known[e.To] = true
				next, all = append(next, e.To), append(all, e.To)
			}
		}
	}
	seen, err := s.things(ctx, c, all)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []string{}
	for _, id := range all {
		if x, ok := seen[id]; ok && x.Kind == model.KindDevice {
			out = append(out, id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}
