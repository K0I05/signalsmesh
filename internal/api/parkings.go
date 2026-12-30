package api

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/parking"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) parkingRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/parkings", s.listParkings)
	auth("GET /api/v1/parkings/{id}", s.parking)
	auth("GET /api/v1/parkings/{id}/hours.csv", s.parkingHoursCSV)
}

// parkingUsual is from how long ago on the usual week is worked out.
const parkingUsual = 8 * 7 * 24 * time.Hour

type parkingView struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	WorkspaceID string         `json:"workspaceId"`
	Setup       *parking.Setup `json:"setup,omitempty"`
	State       *parking.State `json:"state,omitempty"`
	Problem     string         `json:"problem,omitempty"`
	Position    []float64      `json:"position,omitempty"`
}

func viewParking(d model.Resource, x store.Parking) parkingView {
	v := parkingView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Note}
	setup, err := parking.ParseSetup(x.Setup)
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

// positions says where some things are.
func (s *Server) positions(r *http.Request, ids []string) (map[string][]float64, error) {
	notes, err := s.db.AttributesOf(r.Context(), ids, overview.PositionNotes)
	if err != nil {
		return nil, err
	}
	out := map[string][]float64{}
	for _, id := range ids {
		if at := overview.PlaceOf(nil, notes[id]); at != nil {
			out[id] = []float64{at.Lat, at.Lon}
		}
	}
	return out, nil
}

// listParkings returns the places to park of ?workspace= and those inside it,
// for people of those workspaces.
func (s *Server) listParkings(w http.ResponseWriter, r *http.Request, c *caller) {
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
	found, err := s.db.Parkings(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]parkingView, len(found))
	ids = ids[:0]
	for i, x := range found {
		out[i] = viewParking(by[x.ID], x)
		ids = append(ids, x.ID)
	}
	at, err := s.positions(r, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range out {
		out[i].Position = at[out[i].ID]
	}
	slices.SortFunc(out, func(a, b parkingView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ownParking returns the place in the path to people of its workspace. Its
// streams can be shared; its settings and spaces are not part of a share.
func (s *Server) ownParking(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, store.Parking, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, store.Parking{}, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the workspace of this place see its page")
		return d, store.Parking{}, false
	}
	x, err := s.db.ParkingOf(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this asset is not a place to park")
		return d, x, false
	} else if err != nil {
		s.fail(w, r, err)
		return d, x, false
	}
	return d, x, true
}

type parkingSpace struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Kind     string     `json:"kind,omitempty"`
	Taken    *bool      `json:"taken,omitempty"` // left out: not known
	Since    *time.Time `json:"since,omitempty"`
	Seen     *time.Time `json:"seen,omitempty"`
	Until    *time.Time `json:"until,omitempty"` // when it stays too long, if it does
	Position []float64  `json:"position,omitempty"`
}

// parking returns one place with its spaces, its usual week and the last days.
func (s *Server) parking(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	d, x, ok := s.ownParking(w, r, c)
	if !ok {
		return
	}
	view, now := viewParking(d, x), s.now()
	spaces, names := []parkingSpace{}, map[string]string{}
	zone := "UTC"
	ids := []string{d.ID}
	var err error
	if set := view.Setup; set != nil {
		zone = set.TZ
		var devices []string
		switch set.Counts {
		case parking.Spaces:
			var list []model.Resource
			below, err2 := s.db.Descendants(ctx, d.OwnerWorkspace)
			if err = err2; err == nil {
				list, err = s.db.Labelled(ctx, below, model.KindDevice, set.Sensors)
			}
			for _, v := range list {
				p := parkingSpace{ID: v.ID, Name: v.Name, Kind: v.Labels[parking.KindLabel]}
				if k := x.Spaces[v.ID]; k != nil {
					p.Seen = &k.Seen
					if now.Sub(k.Seen) <= parking.Quiet {
						p.Taken, p.Since = &k.Taken, &k.Since
						if end, over := set.Overdue(*k, now); over {
							p.Until = &end
						}
					}
				}
				spaces = append(spaces, p)
				ids = append(ids, v.ID)
			}
		case parking.Gates:
			for _, g := range set.Gates {
				devices = append(devices, g.Device)
			}
		default:
			devices = append(devices, set.Device)
		}
		if err == nil {
			names, err = s.db.NamesWithin(ctx, d.OwnerWorkspace, devices)
		}
	}
	var at map[string][]float64
	if err == nil {
		at, err = s.positions(r, ids)
	}
	var week [][]*store.ParkingUsual
	if err == nil {
		week, err = s.db.ParkingWeek(ctx, d.ID, zone, now.Add(-parkingUsual))
	}
	var hours []parking.Hour
	if err == nil {
		hours, err = s.db.ParkingHours(ctx, d.ID, now.Add(-8*24*time.Hour), now)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view.Position = at[d.ID]
	for i := range spaces {
		spaces[i].Position = at[spaces[i].ID]
	}
	slices.SortFunc(spaces, func(a, b parkingSpace) int {
		return cmp.Or(cmp.Compare(len(a.Name), len(b.Name)), strings.Compare(a.Name, b.Name))
	})
	writeJSON(w, http.StatusOK, struct {
		parkingView
		Names   map[string]string       `json:"names"` // of its devices
		Spaces  []parkingSpace          `json:"spaces"`
		Week    [][]*store.ParkingUsual `json:"week"`
		Hours   []parking.Hour          `json:"hours"`
		Pending bool                    `json:"pending,omitempty"` // its past is still being worked out
		CanEdit bool                    `json:"canEdit"`
	}{view, names, spaces, week, nonNil(hours), x.Filled.Before(now.Add(-2 * time.Hour)), c.can(d.OwnerWorkspace, "editor")})
}

// parkingHoursCSV returns the hours of the last year, or since ?from=, as a
// table.
func (s *Server) parkingHoursCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownParking(w, r, c)
	if !ok {
		return
	}
	now := s.now()
	from := now.AddDate(-1, 0, 0)
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "from is a day, like 2026-01-31")
			return
		}
		from = t
	}
	setup, _ := parking.ParseSetup(x.Setup)
	hours, err := s.db.ParkingHours(r.Context(), d.ID, from, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	zone := setup.Zone()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="parking-%s.csv"`, d.ID))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"hour (UTC)", "hour (" + zone.String() + ")", "taken (%)", "minutes full", "minutes known", "cars that came"})
	for _, h := range hours {
		_ = out.Write([]string{h.Hour.UTC().Format("2006-01-02 15:04"), h.Hour.In(zone).Format("2006-01-02 15:04"), fmt.Sprintf("%.1f", h.Used), fmt.Sprint(h.Full), fmt.Sprint(h.Known), fmt.Sprint(h.Came)})
	}
	out.Flush()
}
