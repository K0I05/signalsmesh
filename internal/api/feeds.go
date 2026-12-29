package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// feedAdds is the most stations that one request adds.
const feedAdds = 200

func (s *Server) feedClient() *feeds.Client {
	if s.eng == nil {
		return nil
	}
	return s.eng.Feeds
}

// feedSources lists where public stations can come from.
func (s *Server) feedSources(w http.ResponseWriter, r *http.Request, c *caller) {
	out := feeds.Sources
	if s.feedClient() == nil {
		out = []*feeds.Source{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// findFeed reads the source and the area of a request and looks for stations.
func (s *Server) findFeed(w http.ResponseWriter, r *http.Request, area string) (src *feeds.Source, found []feeds.Station, more, ok bool) {
	src = feeds.Get(r.PathValue("source"))
	client := s.feedClient()
	if src == nil || client == nil {
		writeError(w, http.StatusNotFound, "this server has no such source of stations")
		return nil, nil, false, false
	}
	var at [4]float64
	parts := strings.Split(area, ",")
	bad := len(parts) != 4
	for i := 0; !bad && i < 4; i++ {
		var err error
		at[i], err = strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
		bad = err != nil
	}
	if bad {
		writeError(w, http.StatusBadRequest, "area is south,west,north,east in degrees")
		return nil, nil, false, false
	}
	box := feeds.Box{South: at[0], West: at[1], North: at[2], East: at[3]}
	if err := box.Check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, nil, false, false
	}
	found, more, err := client.Find(r.Context(), src, box)
	if r.Context().Err() != nil {
		return nil, nil, false, false // the caller has gone
	} else if err != nil {
		slog.Warn("public stations cannot be listed", "source", src.ID, "err", err)
		writeError(w, http.StatusBadGateway, "the stations cannot be listed now: "+err.Error())
		return nil, nil, false, false
	}
	return src, found, more, true
}

// feedStations lists the stations of a source in ?area=south,west,north,east.
func (s *Server) feedStations(w http.ResponseWriter, r *http.Request, c *caller) {
	if _, found, more, ok := s.findFeed(w, r, r.URL.Query().Get("area")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"items": found, "more": more})
	}
}

// addFeedStations makes devices for stations. Where a station is and what it
// is called comes from the source again, not from the caller.
func (s *Server) addFeedStations(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Area     string            `json:"area"`
		Stations []string          `json:"stations"`
		Labels   map[string]string `json:"labels"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Stations) == 0 || len(in.Stations) > feedAdds {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("choose 1 to %d stations at a time", feedAdds))
		return
	}
	if msg := validLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	src, found, _, ok := s.findFeed(w, r, in.Area)
	if !ok {
		return
	}
	found = slices.DeleteFunc(found, func(x feeds.Station) bool { return !slices.Contains(in.Stations, x.ID) })
	if len(found) == 0 {
		writeError(w, http.StatusBadRequest, "none of these stations is in this area")
		return
	}
	if !s.checkCapacity(w, r, ws, string(model.KindDevice), len(found)) {
		return
	}
	made, had, err := s.db.AddFeedStations(r.Context(), ws, src.ID, found, in.Labels)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a device with the name of one of these stations was added just now; try again")
		return
	} else if !s.valid(w, r, err) {
		return
	}
	for _, d := range made {
		s.audit(r, c, ws, "device.create", "device:"+d.ID, nil, map[string]any{"feed": src.ID})
	}
	if made == nil {
		made = []model.Resource{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"items": made, "had": had})
}

// deviceFeed says which public station a device is read from, if any.
func (s *Server) deviceFeed(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return
	}
	out := struct {
		Feed  *store.FeedStation `json:"feed"` // null for a device of our own
		From  *feeds.Source      `json:"from,omitempty"`
		Units map[string]string  `json:"units,omitempty"`
	}{}
	x, err := s.db.Feed(r.Context(), d.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	} else if err == nil {
		out.Feed, out.From, out.Units = &x, feeds.Get(x.Source), feeds.Units
		if s.feedClient() == nil {
			x.Problem = "this server does not read public stations"
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// readOnly answers the request, and returns true, when a device is a station
// of others: it takes no commands and has no token.
func (s *Server) readOnly(w http.ResponseWriter, r *http.Request, d model.Resource) bool {
	_, err := s.db.Feed(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return true
	}
	writeError(w, http.StatusConflict, "this is a public station of others: it can only be read")
	return true
}
