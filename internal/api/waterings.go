package api

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// wateringAhead is how far ahead water can be ordered. After that the soil
// is another one.
const wateringAhead = 48 * time.Hour

func (s *Server) wateringRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/fields/{id}/water.csv", s.waterCSV)
	auth("PUT /api/v1/fields/{id}/water-days/{day}", s.setWaterDay)
	auth("POST /api/v1/fields/{id}/waterings", s.orderWatering)
	auth("DELETE /api/v1/fields/{id}/waterings/{watering}", s.stopWatering)
}

type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// irrigation is the water of a field for its page.
type irrigation struct {
	Days      []farm.WaterDay  `json:"days"`
	Missing   int              `json:"missing"` // days without any weather
	Advice    *farm.Advice     `json:"advice,omitempty"`
	Crop      farm.CropWater   `json:"crop"`
	Holds     float64          `json:"holds"`
	Full      float64          `json:"full"`
	Valve     *named           `json:"valve,omitempty"`
	Meter     *named           `json:"meter,omitempty"`
	Probe     *named           `json:"probe,omitempty"`
	CanWater  bool             `json:"canWater"`
	Waterings []store.Watering `json:"waterings"`
	Problem   string           `json:"problem,omitempty"`
}

// latOf is the latitude of a field, near enough for the sun.
func latOf(x store.Field) (float64, bool) {
	if area, err := farm.ParseArea(x.Area); err == nil {
		lat, _ := farm.Middle(area)
		return lat, true
	}
	a, _, _ := strings.Cut(x.Cell, ",")
	lat, err := strconv.ParseFloat(a, 64)
	return lat, err == nil
}

func (s *Server) irrigation(r *http.Request, c *caller, d model.Resource, x store.Field, setup farm.Setup) (*irrigation, error) {
	if setup.Water == nil || !setup.Water.Enabled || !setup.Enabled {
		return nil, nil
	}
	ctx, w := r.Context(), *setup.Water
	out := &irrigation{Crop: w.Crop(setup.Crop), Days: []farm.WaterDay{}, Waterings: []store.Watering{}}
	out.Holds, out.Full = w.Ground()
	lat, ok := latOf(x)
	if !ok {
		out.Problem = "draw the field on the map, so that the server knows which weather to look at"
		return out, nil
	}
	days, missing, advice, err := engine.FieldWater(ctx, s.db, d.ID, setup, lat, s.now())
	if err != nil {
		return nil, err
	}
	out.Days, out.Missing, out.Advice = nonNil(days), missing, advice
	if days == nil {
		out.Problem = "the count begins on " + w.First()
	}
	list, err := s.db.Waterings(ctx, []string{d.ID}, 20)
	if err != nil {
		return nil, err
	}
	out.Waterings = nonNil(list)
	below, err := s.db.Descendants(ctx, d.OwnerWorkspace)
	if err != nil {
		return nil, err
	}
	for id, to := range map[string]**named{w.Valve: &out.Valve, w.Meter: &out.Meter, w.Probe: &out.Probe} {
		if id == "" {
			continue
		}
		t, err := s.db.GetResource(ctx, id)
		if errors.Is(err, store.ErrNotFound) || err == nil && !slices.Contains(below, t.OwnerWorkspace) {
			continue
		} else if err != nil {
			return nil, err
		}
		n := &named{t.ID, t.Name}
		*to = n
		if id == w.Valve {
			may, err := s.decide(ctx, c, t, access.PermCommand, "")
			if err != nil {
				return nil, err
			}
			out.CanWater = may.Allowed
		}
	}
	// One device may be more than one of them.
	for id, to := range map[string]**named{w.Valve: &out.Valve, w.Meter: &out.Meter, w.Probe: &out.Probe} {
		for _, have := range []*named{out.Valve, out.Meter, out.Probe} {
			if *to == nil && have != nil && have.ID == id {
				*to = have
			}
		}
	}
	return out, nil
}

// waterField loads a field whose water is counted.
func (s *Server) waterField(w http.ResponseWriter, r *http.Request, c *caller) (d model.Resource, x store.Field, setup farm.Setup, ok bool) {
	if d, x, ok = s.ownField(w, r, c); !ok {
		return d, x, setup, false
	}
	setup, err := farm.ParseSetup(x.Setup)
	if !s.valid(w, r, err) {
		return d, x, setup, false
	}
	if setup.Water == nil || !setup.Water.Enabled || !setup.Enabled {
		writeError(w, http.StatusConflict, "the water of this field is not counted; switch it on in its settings")
		return d, x, setup, false
	}
	return d, x, setup, true
}

// setWaterDay keeps rain and water that somebody read or gave by hand.
func (s *Server) setWaterDay(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, setup, ok := s.waterField(w, r, c)
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Rain  *float64 `json:"rain"`
		Water *float64 `json:"water"`
	}
	if !decode(w, r, &in) {
		return
	}
	day := r.PathValue("day")
	today := s.now().In(setup.Zone()).Format(time.DateOnly)
	if _, err := time.Parse(time.DateOnly, day); err != nil || day < setup.Water.First() || day > today {
		writeError(w, http.StatusBadRequest, "the day must be from "+setup.Water.First()+" to today")
		return
	}
	for _, v := range []*float64{in.Rain, in.Water} {
		if v != nil && !(*v >= 0 && *v <= 500) {
			writeError(w, http.StatusBadRequest, "rain and water are 0 to 500 mm")
			return
		}
	}
	if err := s.db.SetFieldDay(r.Context(), d.ID, day, in.Rain, in.Water); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "field.water_day", "asset:"+d.ID, nil, map[string]any{"day": day, "rain": in.Rain, "water": in.Water})
	w.WriteHeader(http.StatusNoContent)
}

// valveOf loads the valve of a field and checks that the caller may use it.
func (s *Server) valveOf(w http.ResponseWriter, r *http.Request, c *caller, d model.Resource, id string) (model.Resource, bool) {
	below, err := s.db.Descendants(r.Context(), d.OwnerWorkspace)
	if err != nil {
		s.fail(w, r, err)
		return model.Resource{}, false
	}
	v, err := s.db.GetResource(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || err == nil && (v.Kind != model.KindDevice || !slices.Contains(below, v.OwnerWorkspace)) {
		writeError(w, http.StatusConflict, "the valve of this field no longer exists or belongs to another workspace")
		return v, false
	} else if err != nil {
		s.fail(w, r, err)
		return v, false
	}
	may, err := s.decide(r.Context(), c, v, access.PermCommand, "")
	if err != nil {
		s.fail(w, r, err)
		return v, false
	} else if !may.Allowed {
		writeError(w, http.StatusForbidden, "you may not send commands to the valve of this field")
		return v, false
	}
	return v, true
}

// orderWatering is a person's word that a field gets water: when, and for how
// long. The server carries it out; see engine.runWaterings.
func (s *Server) orderWatering(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, setup, ok := s.waterField(w, r, c)
	if !ok {
		return
	}
	var in struct {
		StartsAt *time.Time `json:"startsAt"` // now if left out
		Minutes  float64    `json:"minutes"`
	}
	if !decode(w, r, &in) {
		return
	}
	wt := *setup.Water
	if wt.Valve == "" {
		writeError(w, http.StatusConflict, "this field has no valve; choose one in its settings")
		return
	}
	now := s.now().UTC()
	at := now
	if in.StartsAt != nil && in.StartsAt.After(now) {
		at = in.StartsAt.UTC()
	} else if in.StartsAt != nil && now.Sub(*in.StartsAt) > 10*time.Minute {
		writeError(w, http.StatusBadRequest, "the start is in the past")
		return
	}
	switch {
	case at.Sub(now) > wateringAhead:
		writeError(w, http.StatusBadRequest, "water can be ordered up to 48 hours ahead")
		return
	case !(in.Minutes >= 1 && in.Minutes <= wt.Most):
		writeError(w, http.StatusBadRequest, fmt.Sprintf("minutes must be 1 to %g, the longest that is set for this field", wt.Most))
		return
	}
	v, ok := s.valveOf(w, r, c, d, wt.Valve)
	if !ok {
		return
	}
	seconds := int(in.Minutes * 60)
	if wt.Unit == "min" {
		seconds = int(in.Minutes) * 60
	}
	params, _ := json.Marshal(map[string]any{wt.Param: seconds})
	if _, err := s.checkCommand(r.Context(), v, wt.Order, params, ""); !s.valid(w, r, err) {
		return
	}
	by := c.user.ID
	out, err := s.db.OrderWatering(r.Context(), store.Watering{FieldID: d.ID, Valve: v.ID, Pump: strings.TrimSpace(wt.Pump), StartsAt: at, Seconds: seconds,
		MM: float64(seconds) / 3600 * wt.Rate, Advice: x.Water, CreatedBy: &by, CreatedName: nameOf(c)})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this field has an order already; stop that one first")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "watering.order", "asset:"+d.ID, nil, map[string]any{"id": out.ID, "valve": v.ID, "startsAt": at, "seconds": seconds})
	writeJSON(w, http.StatusCreated, out)
}

func nameOf(c *caller) string {
	if c.user.Name != "" {
		return c.user.Name
	}
	return c.user.Email
}

// stopWatering calls an order off, and closes the valve if it may be open.
func (s *Server) stopWatering(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.ownField(w, r, c)
	if !ok {
		return
	}
	x, err := s.db.WateringOf(r.Context(), d.ID, r.PathValue("watering"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !x.Open() || x.Status == store.WaterRunning && x.StoppedName != "" {
		writeError(w, http.StatusConflict, "this order is over")
		return
	}
	if x.Status == store.WaterPlanned && c.can(d.OwnerWorkspace, "editor") {
		// Nothing has been sent, so the valve does not matter.
	} else if _, ok := s.valveOf(w, r, c, d, x.Valve); !ok {
		return
	}
	out, err := s.eng.StopWatering(r.Context(), x, c.user.ID, nameOf(c))
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this order changed just now; look again")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "watering.stop", "asset:"+d.ID, nil, map[string]any{"id": x.ID})
	writeJSON(w, http.StatusOK, out)
}

// waterCSV returns the water in the soil of a field day by day.
func (s *Server) waterCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, setup, ok := s.waterField(w, r, c)
	if !ok {
		return
	}
	i, err := s.irrigation(r, c, d, x, setup)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="field-water-%s.csv"`, d.ID))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"day", "weather from", "evaporation of a lawn (mm)", "crop coefficient", "used by the crop (mm)", "rain (mm)", "water given (mm)", "drained (mm)", "missing in the evening (mm)", "limit (mm)", "held by the soil (mm)", "root depth (m)", "missing by the probe (mm)"})
	num := func(v float64, digits int) string { return strconv.FormatFloat(v, 'f', digits, 64) }
	for _, x := range i.Days {
		probe := ""
		if x.Probe {
			probe = num(x.Soil, 1)
		}
		_ = out.Write([]string{x.Day, x.From, num(x.ETo, 1), num(x.Kc, 2), num(x.Used, 1), num(x.Rain, 1), num(x.Water, 1), num(x.Drained, 1), num(x.Short, 1), num(x.Limit, 1), num(x.Holds, 1), num(x.Root, 2), probe})
	}
	out.Flush()
}
