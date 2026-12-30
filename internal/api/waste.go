package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/waste"
)

func (s *Server) wasteRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/waste-areas", s.listWasteAreas)
	auth("GET /api/v1/waste-areas/{id}", s.wasteArea)
	auth("GET /api/v1/waste-areas/{id}/round.csv", s.wasteRoundCSV)
	auth("GET /api/v1/waste-areas/{id}/emptied.csv", s.wasteEmptiedCSV)
}

// wasteLook is how far back the page looks at when bins were emptied.
const wasteLook = 90 * 24 * time.Hour

type wasteView struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	WorkspaceID string       `json:"workspaceId"`
	Setup       *waste.Setup `json:"setup,omitempty"`
	State       *waste.State `json:"state,omitempty"`
	Problem     string       `json:"problem,omitempty"`
}

func viewWaste(d model.Resource, x store.WasteArea) wasteView {
	v := wasteView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Note}
	setup, err := waste.ParseSetup(x.Setup)
	if err != nil {
		v.Problem = err.Error()
		return v
	}
	v.Setup = &setup
	if !setup.Enabled {
		v.Problem = ""
		return v
	}
	v.State = x.State
	return v
}

// listWasteAreas returns the areas of ?workspace= and those inside it, for
// people of those workspaces.
func (s *Server) listWasteAreas(w http.ResponseWriter, r *http.Request, c *caller) {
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
	found, err := s.db.WasteAreas(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]wasteView, len(found))
	for i, x := range found {
		out[i] = viewWaste(by[x.ID], x)
	}
	slices.SortFunc(out, func(a, b wasteView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

type wasteBin struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Known    bool       `json:"known"` // it sent something lately
	Fill     float64    `json:"fill"`  // %
	Seen     *time.Time `json:"seen,omitempty"`
	Pace     *float64   `json:"pace,omitempty"`    // points a day
	Due      *time.Time `json:"due,omitempty"`     // when it reaches the limit
	Emptied  *time.Time `json:"emptied,omitempty"` // the last time
	Doubt    *float64   `json:"doubt,omitempty"`   // a jump that nothing confirms yet
	Position []float64  `json:"position,omitempty"`
}

type wasteRound struct {
	Ahead   float64  `json:"ahead"`
	Stops   []string `json:"stops"`   // bins in order
	Nowhere []string `json:"nowhere"` // to be emptied too, but not on the map
	Metres  float64  `json:"metres"`  // with the way back, in straight lines
	All     float64  `json:"all"`     // the same for every bin on the map
}

type wasteReport struct {
	wasteView
	Bins    []wasteBin           `json:"bins"`
	Round   wasteRound           `json:"round"`
	Emptied []store.WasteEmptied `json:"emptied"`           // the newest first
	Pending bool                 `json:"pending,omitempty"` // the past of some bins is still being worked out
	CanEdit bool                 `json:"canEdit"`
}

// ownWaste works out the page of the area in the path, for people of its
// workspace. Its streams can be shared; its settings and bins are not part of
// a share.
func (s *Server) ownWaste(w http.ResponseWriter, r *http.Request, c *caller, since time.Time) (*wasteReport, bool) {
	ctx := r.Context()
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return nil, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the workspace of this area see its page")
		return nil, false
	}
	x, err := s.db.WasteArea(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this asset is not an area with waste bins")
		return nil, false
	} else if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	now := s.now()
	out := &wasteReport{wasteView: viewWaste(d, x), Bins: []wasteBin{}, CanEdit: c.can(d.OwnerWorkspace, "editor")}
	set := out.Setup
	if set == nil {
		return out, true
	}
	out.Round = wasteRound{Ahead: *set.Ahead, Stops: []string{}, Nowhere: []string{}}
	if v := r.URL.Query().Get("ahead"); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || !(n >= 0 && n <= waste.MostAhead) {
			writeError(w, http.StatusBadRequest, "ahead is a number of days, 0 to 14")
			return nil, false
		}
		out.Round.Ahead = n
	}
	list, err := s.db.WasteBins(ctx, d.OwnerWorkspace, *set)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	ids := make([]string, len(list))
	for i, v := range list {
		ids[i] = v.ID
	}
	at, err := s.positions(r, ids)
	if err == nil {
		out.Emptied, err = s.db.Emptied(ctx, d.ID, since)
	}
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	out.Emptied = nonNil(out.Emptied)
	var need, all []waste.Place
	var stops []string
	for _, v := range list {
		b := wasteBin{ID: v.ID, Name: v.Name, Position: at[v.ID]}
		k := x.Bins[v.ID]
		if k == nil {
			out.Pending = out.Pending || set.Enabled && out.Problem == ""
		} else if !k.Seen.IsZero() {
			b.Known, b.Fill, b.Seen = k.Known(now), k.Fill, &k.Seen
			if k.Doubt != nil {
				b.Doubt = &k.Doubt.Fill
			}
			if k.Emptied {
				b.Emptied = &k.Since
			}
			if p, ok := k.Pace(); ok {
				p = math.Round(p*10) / 10
				b.Pace = &p
			}
			if due, ok := k.At(set.Limit); ok {
				b.Due = &due
			}
		}
		out.Bins = append(out.Bins, b)
		p := waste.Place{}
		if b.Position != nil {
			p = waste.Place{b.Position[0], b.Position[1]}
			all = append(all, p)
		}
		if k != nil && b.Known && waste.Needs(k, *set, out.Round.Ahead, now) {
			if b.Position == nil {
				out.Round.Nowhere = append(out.Round.Nowhere, b.ID)
			} else {
				need, stops = append(need, p), append(stops, b.ID)
			}
		}
	}
	var start *waste.Place
	if len(set.Start) == 2 {
		start = &waste.Place{set.Start[0], set.Start[1]}
	}
	order, m := waste.Round(start, need)
	for _, i := range order {
		out.Round.Stops = append(out.Round.Stops, stops[i])
	}
	_, whole := waste.Round(start, all)
	out.Round.Metres, out.Round.All = math.Round(m), math.Round(whole)
	return out, true
}

func (s *Server) wasteArea(w http.ResponseWriter, r *http.Request, c *caller) {
	if v, ok := s.ownWaste(w, r, c, s.now().Add(-wasteLook)); ok {
		writeJSON(w, http.StatusOK, v)
	}
}

func csvFile(w http.ResponseWriter, name string) *csv.Writer {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	return csv.NewWriter(w)
}

// wasteRoundCSV returns the bins to empty in order, for a printout or a
// navigation device.
func (s *Server) wasteRoundCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	v, ok := s.ownWaste(w, r, c, s.now())
	if !ok {
		return
	}
	by := map[string]wasteBin{}
	for _, b := range v.Bins {
		by[b.ID] = b
	}
	out := csvFile(w, "round-"+v.ID)
	_ = out.Write([]string{"stop", "bin", "full (%)", "latitude", "longitude"})
	for i, id := range slices.Concat(v.Round.Stops, v.Round.Nowhere) {
		b := by[id]
		row := []string{strconv.Itoa(i + 1), plainCell(b.Name), fmt.Sprintf("%.0f", b.Fill), "", ""}
		if b.Position != nil {
			row[3], row[4] = fmt.Sprintf("%.6f", b.Position[0]), fmt.Sprintf("%.6f", b.Position[1])
		}
		_ = out.Write(row)
	}
	out.Flush()
}

// wasteEmptiedCSV returns when bins were emptied in the last year.
func (s *Server) wasteEmptiedCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	v, ok := s.ownWaste(w, r, c, s.now().AddDate(-1, 0, 0))
	if !ok {
		return
	}
	names, zone := map[string]string{}, time.UTC
	for _, b := range v.Bins {
		names[b.ID] = b.Name
	}
	if v.Setup != nil {
		zone = v.Setup.Zone()
	}
	out := csvFile(w, "emptied-"+v.ID)
	_ = out.Write([]string{"bin", "emptied (" + zone.String() + ")", "full before (%)", "full after (%)", "days since the time before"})
	for _, e := range v.Emptied {
		days := ""
		if e.Days > 0 {
			days = fmt.Sprintf("%.1f", e.Days)
		}
		_ = out.Write([]string{plainCell(names[e.Device]), e.Time.In(zone).Format("2006-01-02 15:04"), fmt.Sprintf("%.0f", e.Before), fmt.Sprintf("%.0f", e.After), days})
	}
	out.Flush()
}
