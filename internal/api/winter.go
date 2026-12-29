package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/winter"
)

const (
	maxWinterPeriod = 92 * 24 * time.Hour
	maxWinterLog    = 2000
)

func (s *Server) winterRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/winter-routes", s.listWinterRoutes)
	auth("GET /api/v1/winter-routes/{id}", s.winterRoute)
	auth("GET /api/v1/winter-routes/{id}/log", s.winterLog)
	auth("GET /api/v1/winter-routes/{id}/log.csv", s.winterLogCSV)
	auth("POST /api/v1/winter-routes/{id}/log", s.addWinterRound)
	auth("PUT /api/v1/winter-routes/{id}/log/{entry}", s.decideWinter)
	auth("DELETE /api/v1/winter-routes/{id}/log/{entry}", s.deleteWinterRound)
	auth("GET /api/v1/workspaces/{id}/winter-guide", s.winterGuide)
	auth("PUT /api/v1/workspaces/{id}/winter-guide", s.putWinterGuide)
	auth("DELETE /api/v1/workspaces/{id}/winter-guide", s.deleteWinterGuide)
}

type winterView struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	WorkspaceID string          `json:"workspaceId"`
	Setup       *winter.Setup   `json:"setup,omitempty"`
	At          *time.Time      `json:"at,omitempty"` // the hour of the plan
	Problem     string          `json:"problem,omitempty"`
	Note        string          `json:"note,omitempty"`
	Km          float64         `json:"km,omitempty"`
	Round       float64         `json:"round,omitempty"`
	Options     []winter.Option `json:"options,omitempty"`
	Risk        *winter.Risk    `json:"risk,omitempty"`
}

func (s *Server) winterView(d model.Resource, x store.WinterRoute) winterView {
	v := winterView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Problem, Note: x.Note}
	setup, err := winter.ParseSetup(x.Setup)
	if err != nil {
		v.Problem = err.Error()
		return v
	}
	if setup.Roads == nil {
		setup.Roads = []string{}
	}
	v.Setup = &setup
	if !setup.Enabled {
		v.Problem = ""
		return v
	}
	if x.Plan == nil {
		return v
	}
	if s.now().Sub(x.Hour) > stretchOld {
		if v.Problem == "" {
			v.Problem = "there is no new plan since " + x.Hour.UTC().Format("2006-01-02 15:04") + " UTC"
		}
		return v
	}
	v.At, v.Km, v.Round, v.Options, v.Risk = &x.Hour, x.Plan.Km, x.Plan.Round, x.Plan.Options, x.Plan.Risk
	return v
}

// ownRoute returns the route in the path to people of its workspace, with
// the role if one is given. Plans and records are not part of a share.
func (s *Server) ownRoute(w http.ResponseWriter, r *http.Request, c *caller, role string) (model.Resource, store.WinterRoute, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, store.WinterRoute{}, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the route's workspace see its plan")
		return d, store.WinterRoute{}, false
	}
	if role != "" && !c.can(d.OwnerWorkspace, role) {
		writeError(w, http.StatusForbidden, "you need the "+role+" role on this workspace")
		return d, store.WinterRoute{}, false
	}
	x, err := s.db.WinterRoute(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return d, x, false
	}
	return d, x, true
}

// listWinterRoutes returns the routes of ?workspace= and those inside it,
// with the advice for each.
func (s *Server) listWinterRoutes(w http.ResponseWriter, r *http.Request, c *caller) {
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
	routes, err := s.db.WinterRoutes(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]winterView, len(routes))
	for i, x := range routes {
		out[i] = s.winterView(by[x.ID], x)
		// The list needs the advice and what happens without it, by hours.
		out[i].Options = slices.DeleteFunc(slices.Clone(out[i].Options), func(o winter.Option) bool { return o.Key != winter.Advised && o.Key != winter.Nothing })
	}
	slices.SortFunc(out, func(a, b winterView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// winterRoute returns one route with all choices. ?wait= sets how many hours
// the choice to wait waits.
func (s *Server) winterRoute(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	d, x, ok := s.ownRoute(w, r, c, "")
	if !ok {
		return
	}
	v := s.winterView(d, x)
	if q := r.URL.Query().Get("wait"); q != "" && v.At != nil {
		wait, err := strconv.Atoi(q)
		if err != nil || wait < 1 || wait > 12 {
			writeError(w, http.StatusBadRequest, "wait must be 1 to 12 hours")
			return
		}
		if wait != engine.WinterWait {
			in, _, _, err := engine.WinterInput(ctx, s.db, x, s.now().UTC())
			if err == nil && in.At.Equal(*v.At) {
				v.Options = winter.Make(in, wait).Options
			} else if err != nil {
				s.fail(w, r, err)
				return
			}
		}
	}
	guide, err := s.db.WinterGuide(ctx, d.OwnerWorkspace)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type road struct {
		ID       string  `json:"id"`
		Name     string  `json:"name"`
		Km       float64 `json:"km,omitempty"`
		Forecast bool    `json:"forecast"`
	}
	roads := []road{}
	if v.Setup != nil {
		names, err1 := engine.WinterRoads(ctx, s.db, d.OwnerWorkspace, *v.Setup)
		lines, err2 := s.db.RoadLines(ctx, v.Setup.Roads)
		if err := errors.Join(err1, err2); err != nil {
			s.fail(w, r, err)
			return
		}
		for _, id := range v.Setup.Roads {
			if names[id] == "" {
				continue
			}
			y := road{ID: id, Name: names[id]}
			if k := slices.IndexFunc(lines, func(l store.RoadLine) bool { return l.ID == id }); k >= 0 {
				if n := len(lines[k].Stretches); n > 0 {
					y.Forecast, y.Km = true, math.Round(lines[k].Stretches[n-1].To/100)/10
				}
			}
			roads = append(roads, y)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		winterView
		Roads   []road              `json:"roads"`
		Guide   store.WinterGuide   `json:"guide"`
		CanEdit bool                `json:"canEdit"`
		Credits []map[string]string `json:"credits"`
	}{v, roads, guide, c.can(d.OwnerWorkspace, "editor"), lineCredits})
}

// ---- the record ----

type winterItem struct {
	store.WinterEntry
	// Served is what vehicles did in the time that this advice was for.
	Served *engine.WinterServed `json:"served,omitempty"`
}

type winterSums struct {
	AdvisedKg   float64 `json:"advisedKg"` // of salt, brine included
	SpreadKg    float64 `json:"spreadKg"`  // by vehicles, brine as salt
	RecordedKg  float64 `json:"recordedKg"`
	Advised     int     `json:"advised"`
	Followed    int     `json:"followed"`
	Changed     int     `json:"changed"`
	Declined    int     `json:"declined"`
	VehicleKm   float64 `json:"vehicleKm"` // plowed or treated
	AmountKnown bool    `json:"amountKnown"`
}

func (s *Server) loadWinterLog(w http.ResponseWriter, r *http.Request, c *caller) (d model.Resource, items []winterItem, sums winterSums, from, to time.Time, ok bool) {
	d, x, ok := s.ownRoute(w, r, c, "")
	if !ok {
		return d, nil, sums, from, to, false
	}
	from, to, ok = s.period(w, r, maxWinterPeriod, "three months")
	if !ok {
		return d, nil, sums, from, to, false
	}
	ctx := r.Context()
	list, err := s.db.WinterLog(ctx, []string{d.ID}, from, to, maxWinterLog)
	if err != nil {
		s.fail(w, r, err)
		return d, nil, sums, from, to, false
	}
	setup, _ := winter.ParseSetup(x.Setup)
	names, err := engine.WinterRoads(ctx, s.db, d.OwnerWorkspace, setup)
	if err != nil {
		s.fail(w, r, err)
		return d, nil, sums, from, to, false
	}
	setup.Roads = slices.DeleteFunc(setup.Roads, func(id string) bool { return names[id] == "" })
	roads, err := s.db.RoadsByID(ctx, nonNil(setup.Roads))
	if err != nil {
		s.fail(w, r, err)
		return d, nil, sums, from, to, false
	}
	lengths := map[string]float64{}
	for _, y := range roads {
		if path := y.Corners(); path != nil {
			lengths[y.Asset.ID] = (&vehicle.Road{Path: path}).Length()
		}
	}
	passes, err := s.db.RoadPasses(ctx, setup.Roads, from.Add(-time.Hour), to.Add(24*time.Hour), 200_000)
	if err != nil {
		s.fail(w, r, err)
		return d, nil, sums, from, to, false
	}
	next := time.Time{} // when the next advice began; the list goes backwards
	for _, e := range list {
		it := winterItem{WinterEntry: e}
		if e.Kind == "done" {
			if e.Act.Material != "sand" {
				sums.RecordedKg += e.Act.Kg
			}
		} else {
			last := e.At
			if e.Again != nil {
				last = *e.Again
			}
			until := last.Add(time.Duration((e.Act.Hours + 2) * float64(time.Hour)))
			if !next.IsZero() && next.Before(until) {
				until = next
			}
			next = e.At.Add(-time.Hour)
			it.Served = engine.ServedFor(e.Act, until, setup, lengths, passes)
			sums.Advised++
			if e.Act.Material != "sand" {
				sums.AdvisedKg += e.Act.Kg
			}
			switch e.Decision {
			case "follow":
				sums.Followed++
			case "change":
				sums.Changed++
			case "decline":
				sums.Declined++
			}
		}
		items = append(items, it)
	}
	for _, p := range passes {
		if p.End.Before(from) || !p.End.Before(to) || len(p.Plowed)+len(p.Treated) == 0 {
			continue
		}
		sums.VehicleKm += p.Metres / 1000
		if p.Kg != nil && p.Material != "sand" {
			sums.SpreadKg += *p.Kg
			sums.AmountKnown = true
		}
		if p.Litres != nil {
			sums.SpreadKg += winter.BrineSalt(*p.Litres)
			sums.AmountKnown = true
		}
	}
	for _, v := range []*float64{&sums.AdvisedKg, &sums.SpreadKg, &sums.RecordedKg, &sums.VehicleKm} {
		*v = math.Round(*v)
	}
	return d, items, sums, from, to, true
}

func (s *Server) winterLog(w http.ResponseWriter, r *http.Request, c *caller) {
	_, items, sums, from, to, ok := s.loadWinterLog(w, r, c)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "items": nonNil(items), "sums": sums, "more": len(items) == maxWinterLog})
}

func (s *Server) winterLogCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, items, _, _, _, ok := s.loadWinterLog(w, r, c)
	if !ok {
		return
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="winter-%s.csv"`, d.ID))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"time", "kind", "plow", "material", "kg per lane-km", "litres per lane-km", "lane-km", "kg", "weather", "road temperature", "decision", "note", "by", "vehicles from", "vehicles plowed share", "vehicles treated share", "vehicles kg", "vehicles litres"})
	for _, x := range items {
		row := []string{x.At.UTC().Format(time.RFC3339), x.Kind, strconv.FormatBool(x.Act.Plow), x.Act.Material, num(x.Act.Rate), num(x.Act.Litres), num(x.Act.LaneKm), num(x.Act.Kg), x.Act.Why.Kind, "", x.Decision, plainCell(x.Note), plainCell(x.By)}
		if x.Kind == "advice" {
			row[9] = num(x.Act.Why.Temp)
		}
		if v := x.Served; v != nil {
			row = append(row, v.First.UTC().Format(time.RFC3339), num(v.Plowed), num(v.Treated), num(v.Kg), num(v.Litres))
		} else {
			row = append(row, "", "", "", "", "")
		}
		_ = out.Write(row)
	}
	out.Flush()
}

// addWinterRound records a round that no vehicle reported.
func (s *Server) addWinterRound(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownRoute(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		At       time.Time `json:"at"`
		Plow     bool      `json:"plow"`
		Material string    `json:"material"`
		Rate     float64   `json:"rate"` // kg on a km of lane; of brine, litres
		Note     string    `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.now().UTC()
	setup, err := winter.ParseSetup(x.Setup)
	if !s.valid(w, r, err) {
		return
	}
	text, err := note("the note", in.Note, false)
	if !s.valid(w, r, err) {
		return
	}
	switch {
	case in.At.After(now.Add(5*time.Minute)) || in.At.Before(now.Add(-7*24*time.Hour)):
		err = errors.New("the round must have begun within the last 7 days")
	case !slices.Contains([]string{"", "salt", "brine", "sand"}, in.Material):
		err = errors.New("material must be salt, brine or sand, or left out")
	case !in.Plow && in.Material == "":
		err = errors.New("say whether the round plowed, spread something, or both")
	case in.Material != "" && !(in.Rate > 0 && in.Rate <= 1000):
		err = errors.New("say how much was spread on a km of lane, up to 1000")
	case x.Plan == nil || x.Plan.Km == 0:
		err = errors.New("this route has no plan yet, so its length is not known")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a := winter.Round(setup, x.Plan.Km, in.At.UTC(), in.Plow, in.Material, in.Rate)
	e := store.WinterEntry{RouteID: d.ID, Kind: "done", At: a.At, Act: a, Note: text, By: c.user.Email, SaidAt: &now}
	if !s.valid(w, r, s.db.AddWinterEntry(r.Context(), &e)) {
		return
	}
	s.planAgain(r, d.ID)
	s.audit(r, c, d.OwnerWorkspace, "winter.round", "asset:"+d.ID, nil, map[string]any{"at": a.At, "plow": a.Plow, "material": a.Material, "rate": in.Rate})
	writeJSON(w, http.StatusCreated, e)
}

// planAgain has the plan made anew at once. If that fails, it is within the
// hour.
func (s *Server) planAgain(r *http.Request, id string) {
	if err := s.db.PlanAgain(r.Context(), id, s.now().UTC()); err != nil {
		slog.Warn("winter plan", "route", id, "error", err)
	}
}

// decideWinter notes whether advice is followed.
func (s *Server) decideWinter(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.ownRoute(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	text, err := note("the note", in.Note, false)
	if err == nil && !slices.Contains([]string{"follow", "change", "decline"}, in.Decision) {
		err = &store.InvalidError{Msg: "decision must be follow, change or decline"}
	}
	if !s.valid(w, r, err) {
		return
	}
	e, err := s.db.DecideWinter(r.Context(), d.ID, r.PathValue("entry"), in.Decision, text, c.user.Email, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "advice not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "winter.decide", "asset:"+d.ID, nil, map[string]any{"advice": e.At, "decision": e.Decision, "note": e.Note})
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) deleteWinterRound(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.ownRoute(w, r, c, "editor")
	if !ok {
		return
	}
	err := s.db.DeleteWinterRound(r.Context(), d.ID, r.PathValue("entry"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no such recorded round; advice stays in the record")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.planAgain(r, d.ID)
	s.audit(r, c, d.OwnerWorkspace, "winter.round_delete", "asset:"+d.ID, nil, map[string]any{"round": r.PathValue("entry")})
	w.WriteHeader(http.StatusNoContent)
}

// ---- the guide ----

func (s *Server) winterGuide(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	g, err := s.db.WinterGuide(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if g.Workspace != "" && !c.visibleWorkspace(g.Workspace) {
		g.UpdatedBy = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"guide": g, "usual": winter.Usual(), "canEdit": c.can(ws, "admin")})
}

func (s *Server) putWinterGuide(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var g winter.Guide
	if !decode(w, r, &g) {
		return
	}
	if err := g.Check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	g.Rates = nonNil(g.Rates)
	if !s.valid(w, r, s.db.SetWinterGuide(r.Context(), ws, &g, c.user.Email, s.now().UTC())) {
		return
	}
	s.audit(r, c, ws, "winter.guide", "workspace:"+ws, nil, map[string]any{"guide": g})
	s.winterGuide(w, r, c)
}

func (s *Server) deleteWinterGuide(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if !s.valid(w, r, s.db.SetWinterGuide(r.Context(), ws, nil, "", s.now().UTC())) {
		return
	}
	s.audit(r, c, ws, "winter.guide", "workspace:"+ws, nil, map[string]any{"guide": nil})
	s.winterGuide(w, r, c)
}
