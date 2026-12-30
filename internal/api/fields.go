package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// fieldOld is how old an outlook may be to say something about now.
const fieldOld = 4 * time.Hour

func (s *Server) fieldRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/crops", s.listCrops)
	auth("GET /api/v1/fields", s.listFields)
	auth("GET /api/v1/fields/{id}", s.field)
	auth("GET /api/v1/fields/{id}/days.csv", s.fieldDaysCSV)
	s.wateringRoutes(auth)
}

// listCrops returns the crops with the frost that they stand at each stage.
func (s *Server) listCrops(w http.ResponseWriter, _ *http.Request, _ *caller) {
	writeJSON(w, http.StatusOK, map[string]any{"items": farm.Crops, "soils": farm.Soils})
}

type fieldView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	WorkspaceID string        `json:"workspaceId"`
	Setup       *farm.Setup   `json:"setup,omitempty"`
	Area        [][2]float64  `json:"area,omitempty"`
	Hectares    float64       `json:"hectares,omitempty"`
	Limits      farm.Limits   `json:"limits"`
	Level       int           `json:"level"`
	Outlook     *farm.Outlook `json:"outlook,omitempty"`
	Now         *farm.Now     `json:"now,omitempty"`
	Problem     string        `json:"problem,omitempty"`
	Note        string        `json:"note,omitempty"`
	Water       *farm.Advice  `json:"water,omitempty"`
}

func (s *Server) fieldView(d model.Resource, x store.Field) fieldView {
	v := fieldView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Problem, Note: x.Note}
	if area, err := farm.ParseArea(x.Area); err == nil {
		v.Area, v.Hectares = area, farm.Hectares(area)
	}
	setup, err := farm.ParseSetup(x.Setup)
	if err != nil {
		v.Problem = err.Error()
		return v
	}
	v.Setup, v.Limits = &setup, setup.Limits()
	if !setup.Enabled {
		v.Problem, v.Note = "", ""
		return v
	}
	if setup.Water != nil && setup.Water.Enabled {
		v.Water = x.Water
	}
	now := s.now()
	if x.Outlook != nil {
		if now.Sub(x.Outlook.Made) <= fieldOld {
			v.Outlook, v.Level = x.Outlook, x.Outlook.Level
		} else if v.Problem == "" {
			v.Problem = "there is no new outlook since " + x.Outlook.Made.UTC().Format("2006-01-02 15:04") + " UTC"
		}
	}
	if x.Now != nil && now.Sub(x.Now.Time) <= fieldOld {
		v.Now, v.Level = x.Now, max(v.Level, x.Now.Level)
	}
	return v
}

// ownField returns the field in the path to people of its workspace. The
// streams of a field can be shared; its setup and nights are not part of a
// share.
func (s *Server) ownField(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, store.Field, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, store.Field{}, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the field's workspace see its outlook")
		return d, store.Field{}, false
	}
	x, err := s.db.FieldOf(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this asset is not a field")
		return d, x, false
	} else if err != nil {
		s.fail(w, r, err)
		return d, x, false
	}
	return d, x, true
}

// fieldHistory returns the days of a field with the warmth of each. Without a start
// of the degree days there are those of the last 30.
func (s *Server) fieldHistory(r *http.Request, x store.Field, setup farm.Setup) (days []farm.Day, today string, missing int, err error) {
	now := s.now().In(setup.Zone())
	today = now.Format(time.DateOnly)
	from := now.AddDate(0, 0, -30).Format(time.DateOnly)
	if setup.Since != "" && setup.Since < from {
		from = setup.Since
	}
	if days, err = s.db.FieldHistory(r.Context(), x.ID, from); err != nil {
		return nil, "", 0, err
	}
	// Of the days to come there is only what the water needs.
	days = slices.DeleteFunc(days, func(d farm.Day) bool { return d.Day > today && d.Said == nil })
	return days, today, farm.Sum(days, setup, today), nil
}

// listFields returns the fields of ?workspace= and those inside it, with the
// outlook for each.
func (s *Server) listFields(w http.ResponseWriter, r *http.Request, c *caller) {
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
	fields, err := s.db.Fields(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	latest, err := s.db.LatestOf(ctx, ids, []string{"gdd.total"})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		fieldView
		Degrees  *float64        `json:"degrees,omitempty"`  // since the start
		Watering *store.Watering `json:"watering,omitempty"` // that is to come or under way
	}
	open, err := s.db.OpenWaterings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]item, len(fields))
	for i, x := range fields {
		out[i].fieldView = s.fieldView(by[x.ID], x)
		if v := &out[i]; v.Outlook != nil {
			o := *v.Outlook // the list needs no hours
			o.Hours = nil
			v.Outlook = &o
		}
		for j := range open {
			if open[j].FieldID == x.ID {
				out[i].Watering = &open[j]
			}
		}
		if p, ok := latest[x.ID]["gdd.total"]; ok && out[i].Setup != nil && out[i].Setup.Since != "" {
			out[i].Degrees = p.Num
		}
	}
	slices.SortFunc(out, func(a, b item) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// field returns one field with its outlook by hours and its days.
func (s *Server) field(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownField(w, r, c)
	if !ok {
		return
	}
	out := struct {
		fieldView
		Station *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"station,omitempty"`
		Day     string              `json:"day"` // today where the field is
		Days    []farm.Day          `json:"days"`
		Missing int                 `json:"missing"` // days since the start without enough readings
		Score   *farm.Score         `json:"score,omitempty"`
		CanEdit bool                `json:"canEdit"`
		Soil    *irrigation         `json:"soil,omitempty"`
		Credits []map[string]string `json:"credits"`
	}{fieldView: s.fieldView(d, x), Days: []farm.Day{}, CanEdit: c.can(d.OwnerWorkspace, "editor"), Credits: lineCredits[:len(lineCredits)-1]}
	if out.Setup != nil {
		days, today, missing, err := s.fieldHistory(r, x, *out.Setup)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Days, out.Day, out.Missing = nonNil(days), today, missing
		if out.Soil, err = s.irrigation(r, c, d, x, *out.Setup); err != nil {
			s.fail(w, r, err)
			return
		}
		recent := days[max(0, len(days)-31):]
		out.Score = farm.ScoreOf(recent, today)
		if out.Setup.Station != "" {
			below, err := s.db.Descendants(r.Context(), d.OwnerWorkspace)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if t, err := s.db.GetResource(r.Context(), out.Setup.Station); err == nil && slices.Contains(below, t.OwnerWorkspace) {
				out.Station = &struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}{t.ID, t.Name}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// fieldDaysCSV returns the days of a field as a table.
func (s *Server) fieldDaysCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownField(w, r, c)
	if !ok {
		return
	}
	setup, err := farm.ParseSetup(x.Setup)
	if !s.valid(w, r, err) {
		return
	}
	days, _, _, err := s.fieldHistory(r, x, setup)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	num := func(v *float64) string {
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%.1f", *v)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="field-%s.csv"`, d.ID))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"day", "low", "high", "hours with readings", "degree days", "degree days since start", "low of the night", "expected the evening before", "weather forecast alone", "low wet bulb of the night", "limit", "hours at or under the limit"})
	for _, x := range days {
		_ = out.Write([]string{x.Day, num(x.Low), num(x.High), fmt.Sprint(x.Hours), num(x.Degrees), num(x.Total), num(x.Night), num(x.Said), num(x.Raw), num(x.Wet), num(x.Some), num(x.Under)})
	}
	out.Flush()
}
