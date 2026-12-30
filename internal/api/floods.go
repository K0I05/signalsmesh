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
	"github.com/K0I05/signalsmesh/internal/flood"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) floodRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/floods", s.listFloods)
	auth("GET /api/v1/floods/{id}", s.flood)
	auth("GET /api/v1/floods/{id}/events.csv", s.floodEventsCSV)
}

type floodView struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	WorkspaceID string           `json:"workspaceId"`
	Setup       *flood.Setup     `json:"setup,omitempty"`
	State       *flood.State     `json:"state,omitempty"`
	Lost        bool             `json:"lost,omitempty"` // no reading of late, so the state is that of then
	Rain        *store.FloodRain `json:"rain,omitempty"`
	Problem     string           `json:"problem,omitempty"`
	Position    []float64        `json:"position,omitempty"`
}

func (s *Server) floodView(d model.Resource, x store.Flood) floodView {
	v := floodView{ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Problem: x.Note}
	setup, err := flood.ParseSetup(x.Setup)
	if err != nil {
		v.Problem = err.Error()
		return v
	}
	v.Setup = &setup
	if !setup.Enabled {
		v.Problem = ""
		return v
	}
	v.State, v.Rain = x.State, x.Rain
	v.Lost = x.State != nil && s.now().Sub(x.State.Time) > flood.Quiet
	return v
}

// placeFloods says where the places are.
func (s *Server) placeFloods(r *http.Request, list []floodView) error {
	ids := make([]string, len(list))
	for i, v := range list {
		ids[i] = v.ID
	}
	notes, err := s.db.AttributesOf(r.Context(), ids, overview.PositionNotes)
	if err != nil {
		return err
	}
	for i, v := range list {
		if at := overview.PlaceOf(nil, notes[v.ID]); at != nil {
			list[i].Position = []float64{at.Lat, at.Lon}
		}
	}
	return nil
}

// listFloods returns the places of ?workspace= and those inside it that are
// watched for high water, for people of those workspaces.
func (s *Server) listFloods(w http.ResponseWriter, r *http.Request, c *caller) {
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
	found, err := s.db.Floods(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]floodView, len(found))
	for i, x := range found {
		out[i] = s.floodView(by[x.ID], x)
	}
	if err := s.placeFloods(r, out); err != nil {
		s.fail(w, r, err)
		return
	}
	slices.SortFunc(out, func(a, b floodView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ownFlood returns the place in the path to people of its workspace. Its
// streams can be shared; its settings and events are not part of a share.
func (s *Server) ownFlood(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, store.Flood, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, store.Flood{}, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the workspace of this place see its page")
		return d, store.Flood{}, false
	}
	x, err := s.db.FloodOf(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this asset is not watched for high water")
		return d, x, false
	} else if err != nil {
		s.fail(w, r, err)
		return d, x, false
	}
	return d, x, true
}

// flood returns one place with its events, the newest first.
func (s *Server) flood(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownFlood(w, r, c)
	if !ok {
		return
	}
	view := []floodView{s.floodView(d, x)}
	err := s.placeFloods(r, view)
	var events []flood.Event
	if err == nil {
		events, err = s.db.FloodEvents(r.Context(), d.ID, time.Unix(0, 0))
	}
	names := map[string]string{}
	if setup := view[0].Setup; err == nil && setup != nil {
		ids := []string{setup.Device}
		if setup.Rain != nil {
			ids = append(ids, setup.Rain.Device)
		}
		names, err = s.db.NamesWithin(r.Context(), d.OwnerWorkspace, ids)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slices.Reverse(events)
	writeJSON(w, http.StatusOK, struct {
		floodView
		Names   map[string]string `json:"names"` // of its devices
		Events  []flood.Event     `json:"events"`
		Pending bool              `json:"pending,omitempty"` // its past is still being worked out
		CanEdit bool              `json:"canEdit"`
	}{view[0], names, nonNil(events), x.Filled.IsZero(), c.can(d.OwnerWorkspace, "editor")})
}

// floodEventsCSV returns the events of a place as a table.
func (s *Server) floodEventsCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.ownFlood(w, r, c)
	if !ok {
		return
	}
	events, err := s.db.FloodEvents(r.Context(), d.ID, time.Unix(0, 0))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04")
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="high-water-%s.csv"`, d.ID))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"began (UTC)", "high until (UTC)", "highest (m)", "highest at (UTC)", "road at (m)", "on the road from (UTC)", "minutes on the road", "road said to be at risk from (UTC)"})
	for _, x := range events {
		until := ""
		if x.Ended {
			until = at(&x.Last)
		}
		_ = out.Write([]string{at(&x.Began), until, fmt.Sprintf("%.2f", x.Peak), at(&x.PeakAt), fmt.Sprintf("%.2f", x.Road), at(x.Reached), fmt.Sprint(x.Minutes), at(x.Warned)})
	}
	out.Flush()
}
