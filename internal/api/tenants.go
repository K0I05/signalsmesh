package api

import (
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) tenantRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/buildings/{id}/tenants", s.listTenants)
	auth("POST /api/v1/buildings/{id}/tenants", s.putTenant)
	auth("PUT /api/v1/buildings/{id}/tenants/{tenant}", s.putTenant)
	auth("DELETE /api/v1/buildings/{id}/tenants/{tenant}", s.deleteTenant)
	auth("GET /api/v1/tenancies", s.listTenancies)
	auth("GET /api/v1/tenancies/{id}", s.tenancy)
	auth("GET /api/v1/tenancies/{id}/energy.csv", s.tenancyCSV)
}

type tenantView struct {
	store.Tenant
	There bool         `json:"there"` // today
	Last  building.Sum `json:"last"`  // of the last whole days
}

// listTenants returns the tenants of a building to its people, and how much of
// its energy the others don't account for.
func (s *Server) listTenants(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	list, err := s.db.Tenants(ctx, d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, len(list))
	var meters []string
	for i, t := range list {
		ids[i] = t.ID
		for _, m := range t.Meters {
			meters = append(meters, m.Device)
		}
	}
	names, err := s.db.NamesWithin(ctx, d.OwnerWorkspace, meters)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	day := func(back int) string {
		return s.now().In(setup.Zone()).AddDate(0, 0, -back).Format(time.DateOnly)
	}
	from, to := day(buildingSpan), day(1)
	days, err := s.db.TenantHistory(ctx, ids, from)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	whole, err := s.db.BuildingHistory(ctx, []string{d.ID}, from)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]tenantView, len(list))
	used := map[string]map[string]float64{} // by all tenants on a day, of each fuel
	lacks := map[string]bool{}              // a day without readings of one of them
	for i, t := range list {
		out[i] = tenantView{Tenant: t, There: t.There(day(0)), Last: ofTenant(setup, t).Sum(days[t.ID], from, to)}
		had := map[string]bool{}
		for _, x := range days[t.ID] {
			if x.Known >= building.Whole {
				if used[x.Day] == nil {
					used[x.Day] = map[string]float64{}
				}
				for f, e := range x.Fuels {
					used[x.Day][f] += e.Used
				}
				had[x.Day] = true
			}
		}
		for b := 1; b <= buildingSpan; b++ {
			if t.There(day(b)) && !had[day(b)] {
				lacks[day(b)] = true
			}
		}
	}
	// What is left over is only known on days when everything was counted.
	var rest struct {
		Days  int                `json:"days"`
		Used  float64            `json:"used"`
		Fuels map[string]float64 `json:"rest"` // without the tenants
	}
	rest.Fuels = map[string]float64{}
	for _, x := range whole[d.ID] {
		if x.Day <= to && x.Known >= building.Whole && !lacks[x.Day] {
			rest.Days, rest.Used = rest.Days+1, rest.Used+x.Total()
			for f, e := range x.Fuels {
				rest.Fuels[f] += e.Used
			}
			for f, v := range used[x.Day] {
				rest.Fuels[f] -= v
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "span": buildingSpan, "whole": rest, "names": names, "canEdit": c.can(d.OwnerWorkspace, "admin")})
}

// ofTenant is the setup of a building for the figures of a tenant.
func ofTenant(s building.Setup, t store.Tenant) building.Setup {
	s.Area = t.Area
	return s
}

// tenantBuilding returns the building in the path to its admins: a tenant
// lets people of another workspace see something, like a share.
func (s *Server) tenantBuilding(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, store.Building, bool) {
	d, x, ok := s.ownBuilding(w, r, c)
	if ok && !c.can(d.OwnerWorkspace, "admin") {
		writeError(w, http.StatusForbidden, "only admins change the tenants of a building")
		return d, x, false
	}
	return d, x, ok
}

// errTenant is why a tenant can't be saved.
type errTenant struct{ error }

func (s *Server) putTenant(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.tenantBuilding(w, r, c)
	if !ok {
		return
	}
	var t building.Tenant
	if !decode(w, r, &t) {
		return
	}
	if err := t.Check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if t.WorkspaceID != "" {
		if t.WorkspaceID == d.OwnerWorkspace {
			writeError(w, http.StatusBadRequest, "the people of this workspace see all tenants already")
			return
		}
		if _, err := s.db.GetWorkspace(ctx, t.WorkspaceID); err != nil {
			writeError(w, http.StatusBadRequest, "the workspace of the tenant was not found")
			return
		}
	}
	var ids []string
	for _, m := range t.Meters {
		ids = append(ids, m.Device)
	}
	names, err := s.db.NamesWithin(ctx, d.OwnerWorkspace, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, m := range t.Meters {
		if _, ok := names[m.Device]; !ok {
			writeError(w, http.StatusBadRequest, "a meter is not in the workspace of this building")
			return
		}
		if i := slices.IndexFunc(setup.Meters, func(o building.Meter) bool { return o.Point == m.Point }); i >= 0 && setup.Meters[i] != m {
			writeError(w, http.StatusBadRequest, "a meter counts something else for the whole building")
			return
		}
	}
	id, code := r.PathValue("tenant"), http.StatusOK
	if id == "" {
		code = http.StatusCreated
	}
	id, err = s.db.SaveTenant(ctx, d.ID, id, t, func(others []store.Tenant) error {
		if len(others) >= building.MaxTenants {
			return errTenant{errors.New("a building has at most " + strconv.Itoa(building.MaxTenants) + " tenants")}
		}
		for _, o := range others {
			if err := t.Clash(o.Tenant); err != nil {
				return errTenant{err}
			}
		}
		return nil
	})
	if bad, ok := errors.AsType[errTenant](err); ok {
		writeError(w, http.StatusConflict, bad.Error())
		return
	}
	if !s.tenantDone(w, r, err) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "building.tenant", "asset:"+d.ID, nil, map[string]any{"tenant": t.Name, "starts": t.Starts, "ends": t.Ends, "meters": len(t.Meters), "workspace": t.WorkspaceID})
	writeJSON(w, code, map[string]any{"id": id})
}

func (s *Server) tenantDone(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "tenant not found")
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

func (s *Server) deleteTenant(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.tenantBuilding(w, r, c)
	if !ok || !s.tenantDone(w, r, s.db.DeleteTenant(r.Context(), d.ID, r.PathValue("tenant"))) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "building.tenant.delete", "asset:"+d.ID, nil, map[string]any{"tenant": r.PathValue("tenant")})
	w.WriteHeader(http.StatusNoContent)
}

// listTenancies returns what the people of ?workspace= rent, and those of the
// workspaces inside it.
func (s *Server) listTenancies(w http.ResponseWriter, r *http.Request, c *caller) {
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.Tenancies(r.Context(), nonNil(wss))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ids []string
	for _, t := range list {
		ids = append(ids, t.BuildingID)
	}
	at, err := s.db.Resources(r.Context(), nonNil(ids))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		ID       string `json:"id"`
		Building string `json:"building"`
		Name     string `json:"name"`
		Place    string `json:"place,omitempty"`
		Starts   string `json:"starts"`
		Ends     string `json:"ends,omitempty"`
	}
	out := []item{}
	for _, t := range list {
		if b, ok := at[t.BuildingID]; ok {
			out = append(out, item{t.ID, b.Name, t.Name, t.Place, t.Starts, t.Ends})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ownTenancy returns the tenancy in the path to the people of the tenant and
// those of the building. It is not found for anybody else.
func (s *Server) ownTenancy(w http.ResponseWriter, r *http.Request, c *caller) (t store.Tenant, d model.Resource, setup building.Setup, x store.Building, ok bool) {
	t, err := s.db.TenantOf(r.Context(), r.PathValue("id"))
	if err == nil {
		d, err = s.db.GetResource(r.Context(), t.BuildingID)
	}
	if err == nil && !c.visibleWorkspace(d.OwnerWorkspace) && (t.WorkspaceID == "" || !c.visibleWorkspace(t.WorkspaceID)) {
		err = store.ErrNotFound
	}
	if err == nil {
		x, err = s.db.BuildingOf(r.Context(), t.BuildingID)
	}
	if !s.tenantDone(w, r, err) {
		return
	}
	if setup, err = building.ParseSetup(x.Setup); err != nil {
		writeError(w, http.StatusConflict, "the settings of the building have a mistake")
		return
	}
	return t, d, ofTenant(setup, t), x, true
}

// tenancy returns what a tenant uses. It says nothing about the other tenants
// or the building as a whole, and nothing about days before and after.
func (s *Server) tenancy(w http.ResponseWriter, r *http.Request, c *caller) {
	t, d, setup, x, ok := s.ownTenancy(w, r, c)
	if !ok {
		return
	}
	ctx, now := r.Context(), s.now().In(setup.Zone())
	by, err := s.db.TenantHistory(ctx, []string{t.ID}, now.AddDate(0, 0, -buildingShown).Format(time.DateOnly))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	days := nonNil(by[t.ID])
	parts, err := s.db.BuildingUse(ctx, d.ID, now.AddDate(0, 0, -engine.EpisodesBack), now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var hours [][]building.Use
	rates := map[string]building.Rate{}
	for _, m := range t.Meters {
		rates[m.Fuel] = setup.Rate(m.Fuel)
		i := slices.IndexFunc(parts, func(p store.PartUse) bool { return p.Meter && p.Point == m.Point })
		var list []building.Use
		if i >= 0 {
			list = parts[i].Hours
		}
		hours = append(hours, list)
	}
	day := func(back int) string { return now.AddDate(0, 0, -back).Format(time.DateOnly) }
	whole := days
	if i := slices.IndexFunc(days, func(x building.DayUse) bool { return x.Day >= day(0) }); i >= 0 {
		whole = days[:i]
	}
	base, change := building.Learn(whole, day(building.Recent))
	writeJSON(w, http.StatusOK, map[string]any{
		"id": t.ID, "building": d.Name, "name": t.Name, "place": t.Place, "area": t.Area, "starts": t.Starts, "ends": t.Ends, "tz": setup.TZ, "currency": setup.Currency,
		"span": buildingSpan, "last": setup.Sum(days, day(buildingSpan), day(1)), "before": setup.Sum(days, day(2*buildingSpan), day(buildingSpan+1)), "months": setup.Months(whole),
		"days": days, "today": day(0), "shape": setup.ShapeOf(hours, t.There), "rates": rates, "baseline": base, "change": change, "meters": len(t.Meters),
		"pending": setup.Enabled && (x.Filled.IsZero() || now.Sub(x.Filled) > time.Hour), "watched": setup.Enabled,
	})
}

// tenancyCSV returns the energy of a tenant for a spreadsheet or a bill, by
// ?by=month or day.
func (s *Server) tenancyCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	t, _, setup, _, ok := s.ownTenancy(w, r, c)
	if !ok {
		return
	}
	by, err := s.db.TenantHistory(r.Context(), []string{t.ID}, s.now().AddDate(0, 0, -store.BuildingDays).Format(time.DateOnly))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	days := by[t.ID]
	if i := slices.IndexFunc(days, func(x building.DayUse) bool { return x.Day >= s.now().In(setup.Zone()).Format(time.DateOnly) }); i >= 0 {
		days = days[:i]
	}
	var rows []building.Month
	head := []string{"day", "days with readings", "days"}
	if r.URL.Query().Get("by") == "month" {
		head[0], rows = "month", setup.Months(days)
	} else {
		for i := range days {
			m := setup.Months(days[i : i+1])[0]
			m.Month = days[i].Day
			rows = append(rows, m)
		}
	}
	var fuels []building.Fuel
	for _, f := range building.Fuels {
		if slices.ContainsFunc(t.Meters, func(m building.Meter) bool { return m.Fuel == f.ID }) {
			fuels = append(fuels, f)
			head = append(head, f.Name+" (kWh)", f.Name+" while the building was closed (kWh)", f.Name+" cost ("+setup.Currency+")")
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tenant-energy.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write(append(head, "cost ("+setup.Currency+")", "carbon (kg CO2e)"))
	num := func(v *float64, places int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', places, 64)
	}
	for _, m := range rows {
		row := []string{m.Month, strconv.Itoa(m.Days), strconv.Itoa(m.Of)}
		for _, f := range fuels {
			e := m.Fuels[f.ID]
			var cost *float64
			if rate := setup.Rate(f.ID); rate.Cost != nil {
				v := e.Used * *rate.Cost
				cost = &v
			}
			row = append(row, num(&e.Used, 1), num(&e.Off, 1), num(cost, 2))
		}
		_ = out.Write(append(row, num(m.Cost, 2), num(m.Carbon, 1)))
	}
	out.Flush()
}
