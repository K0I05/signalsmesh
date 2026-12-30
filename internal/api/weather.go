package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

const (
	alertStream   = "weather_alert.level" // what shares call the alerts at a place
	alertsKept    = time.Minute           // how long areas stay in memory for maps, if nothing is new
	maxMapAlerts  = 1500
	maxPreviewRow = 20
)

func (s *Server) weatherRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/workspaces/{id}/weather", s.getWeather)
	auth("PUT /api/v1/workspaces/{id}/weather", s.putWeather)
	auth("DELETE /api/v1/workspaces/{id}/weather", s.deleteWeather)
	auth("POST /api/v1/workspaces/{id}/weather/preview", s.previewWeather)
	auth("GET /api/v1/workspaces/{id}/weather-alerts", s.listWeatherAlerts)
	auth("GET /api/v1/workspaces/{id}/weather-alerts/map", s.weatherMap)
	auth("GET /api/v1/resources/{id}/weather-alerts", s.resourceWeatherAlerts)
	auth("GET /api/v1/weather-alerts/{source}/{alert}", s.getWeatherAlert)
}

// alertCache keeps the alerts with their areas: maps ask for them often, and
// they are some megabytes.
type alertCache struct {
	mu   sync.Mutex
	at   time.Time
	of   string // what they were read from
	list []wxalert.Alert
	gaps map[string]bool // zones whose area is not read yet
}

func (s *Server) alertsWithAreas(ctx context.Context) ([]wxalert.Alert, map[string]bool, error) {
	of, err := s.db.AlertsVersion(ctx)
	if err != nil {
		return nil, nil, err
	}
	m := &s.alerts
	m.mu.Lock()
	defer m.mu.Unlock()
	if age := s.now().Sub(m.at); of == m.of && age >= 0 && age < alertsKept {
		return m.list, m.gaps, nil
	}
	list, gaps, err := s.db.Alerts(ctx, s.now(), true)
	if err != nil {
		return nil, nil, err
	}
	slices.SortStableFunc(list, wxalert.Compare)
	m.list, m.gaps, m.at, m.of = list, gaps, s.now(), of
	return list, gaps, nil
}

func (s *Server) hasAlerts() bool { return s.eng != nil && s.eng.Alerts != nil }

// alertSource is a source as pages show it.
type alertSource struct {
	*wxalert.Source
	ReadAt  *time.Time `json:"readAt,omitempty"`
	Problem string     `json:"problem,omitempty"`
	Late    bool       `json:"late,omitempty"` // alerts may be missing
	// Pending is how many of its alerts have areas that are not read yet, so
	// that places in them are not known.
	Pending int `json:"pending,omitempty"`
}

// alertSources tells how reading some sources goes, or all if ids is nil.
func (s *Server) alertSources(ctx context.Context, ids []string, set wxalert.AlertSettings) ([]alertSource, error) {
	states, err := s.db.WeatherSources(ctx)
	if err != nil {
		return nil, err
	}
	pending := map[string]int{}
	if slices.Contains(ids, wxalert.US) {
		list, gaps, err := s.alertsWithAreas(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			if set.Wants(a) && slices.ContainsFunc(a.Zones, func(z string) bool { return gaps[z] }) {
				pending[a.Source]++
			}
		}
	}
	out := []alertSource{}
	for _, x := range wxalert.Sources {
		if ids != nil && !slices.Contains(ids, x.ID) {
			continue
		}
		row, st := alertSource{Source: x}, states[x.ID]
		if ids != nil {
			row.Problem, row.Late, row.Pending = st.Problem, engine.AlertsLate(st, s.now()), pending[x.ID]
		}
		if st.ReadAt.Unix() > 0 {
			row.ReadAt = &st.ReadAt
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *Server) memberOf(w http.ResponseWriter, r *http.Request, c *caller, role string) (string, bool) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return ws, false
	}
	if !c.can(ws, role) {
		writeError(w, http.StatusForbidden, "you need the "+role+" role on this workspace")
		return ws, false
	}
	return ws, true
}

// getWeather returns what a workspace goes by, and what there is to choose.
func (s *Server) getWeather(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "viewer")
	if !ok {
		return
	}
	ctx := r.Context()
	choices, err := s.db.WeatherChoices(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sources, err := s.alertSources(ctx, nil, wxalert.AlertSettings{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	x := choices.Of(ws)
	out := map[string]any{"alertsAvailable": s.hasAlerts(), "radarAvailable": s.hasRadar(), "usRadarAvailable": s.hasRadar() && s.eng.Nexrad != nil,
		"mail": s.eng != nil && s.eng.Mail != nil, "own": x.WorkspaceID == ws, "canEdit": c.can(ws, "editor"),
		"sources": sources, "regions": wxalert.Regions, "hazards": wxalert.Hazards, "levels": wxalert.LevelNames}
	if x.WorkspaceID != "" && x.WorkspaceID != ws {
		from := map[string]string{"id": x.WorkspaceID}
		// Not everybody inside may know what is above.
		if up, err := s.db.GetWorkspace(ctx, x.WorkspaceID); err == nil && c.visibleWorkspace(up.ID) {
			from["name"] = up.Name
		}
		out["from"] = from
	}
	if c.can(cmp.Or(x.WorkspaceID, ws), "editor") {
		out["mailProblem"] = x.MailProblem
	} else {
		x.Settings.Alerts.Notify.Emails = nil
	}
	out["settings"] = x.Settings
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) weatherInput(w http.ResponseWriter, r *http.Request) (wxalert.Settings, bool) {
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return wxalert.Settings{}, false
	}
	in, err := wxalert.ParseSettings(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return in, false
	}
	return in, true
}

func (s *Server) putWeather(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "editor")
	if !ok {
		return
	}
	in, ok := s.weatherInput(w, r)
	if !ok {
		return
	}
	s.setWeather(w, r, c, ws, &in)
}

// deleteWeather has the workspace go by the one above it again.
func (s *Server) deleteWeather(w http.ResponseWriter, r *http.Request, c *caller) {
	if ws, ok := s.memberOf(w, r, c, "editor"); ok {
		s.setWeather(w, r, c, ws, nil)
	}
}

func (s *Server) setWeather(w http.ResponseWriter, r *http.Request, c *caller, ws string, in *wxalert.Settings) {
	choices, err := s.db.WeatherChoices(r.Context())
	if err == nil {
		err = s.db.SetWeather(r.Context(), ws, in)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	detail := map[string]any{"settings": in}
	if x, ok := choices.By[ws]; ok {
		detail["before"] = x.Settings
	}
	s.audit(r, c, ws, "weather.update", "workspace:"+ws, nil, detail)
	s.getWeather(w, r, c)
}

// previewWeather tells what settings that are not saved would do now.
func (s *Server) previewWeather(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "editor")
	if !ok {
		return
	}
	in, ok := s.weatherInput(w, r)
	if !ok {
		return
	}
	ctx, now := r.Context(), s.now()
	fail := func(err error) { s.fail(w, r, err) }
	choices, err := s.db.WeatherChoices(ctx)
	if err != nil {
		fail(err)
		return
	}
	states, err := s.db.WeatherSources(ctx)
	if err != nil {
		fail(err)
		return
	}
	unread := engine.Unread(choices, states, in.Alerts)
	choices.By = maps.Clone(choices.By)
	choice := store.WeatherChoice{WorkspaceID: ws, Settings: in}
	choices.By[ws] = choice
	tree, err := s.db.Descendants(ctx, ws)
	if err != nil {
		fail(err)
		return
	}
	// Those inside with a choice of their own go by that.
	tree = slices.DeleteFunc(tree, func(id string) bool { return choices.Of(id).WorkspaceID != ws })
	sites, err := s.eng.AlertSites(ctx, tree)
	if err != nil {
		fail(err)
		return
	}
	list, _, err := s.alertsWithAreas(ctx)
	if err != nil {
		fail(err)
		return
	}
	type row struct {
		Name   string `json:"name"`
		Level  int    `json:"level"`
		Places int    `json:"places"` // chosen ones that it touches
	}
	out := struct {
		Unread []string `json:"unread"`
		Alerts int      `json:"alerts"`
		Sites  int      `json:"sites"`
		Chosen int      `json:"chosen"`
		Alarms int      `json:"alarms"`
		Mails  int      `json:"mails"`
		Rows   []row    `json:"rows"`
	}{Unread: unread, Sites: len(sites), Rows: []row{}}
	for _, a := range list {
		if in.Alerts.Wants(a) {
			out.Alerts++
		}
	}
	at := map[string]int{}
	mails := map[string]bool{}
	for _, h := range engine.Touching(sites, func(string) store.WeatherChoice { return choice }, list, now) {
		if !h.Chosen() {
			continue
		}
		out.Chosen++
		seen := map[string]bool{}
		for _, a := range h.Alerts() {
			name := a.In(in.Alerts.Language).Name
			if key := name + "|" + strconv.Itoa(a.Level); !seen[key] {
				seen[key] = true
				if _, ok := at[key]; !ok {
					at[key] = len(out.Rows)
					out.Rows = append(out.Rows, row{Name: name, Level: a.Level})
				}
				out.Rows[at[key]].Places++
				if f := in.Alerts.Alarm.From; f > 0 && a.Level >= f && in.Alerts.ActsNow(a, now) {
					out.Alarms++
				}
			}
			if f := in.Alerts.Notify.From; f > 0 && a.Level >= f && in.Alerts.ActsNow(a, now) {
				mails[a.Key] = true
			}
		}
	}
	out.Mails = len(mails)
	slices.SortStableFunc(out.Rows, func(a, b row) int { return b.Level - a.Level })
	out.Rows = out.Rows[:min(len(out.Rows), maxPreviewRow)]
	writeJSON(w, http.StatusOK, out)
}

// alertRow is an alert in a list, with the places that it touches.
type alertRow struct {
	wxalert.Alert
	Until  time.Time    `json:"until,omitzero"`
	Gone   bool         `json:"gone,omitempty"`
	Places []alertPlace `json:"places,omitempty"`
}

type alertPlace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Workspace string `json:"workspaceId"`
	Acts      bool   `json:"acts"`
}

// alertsFor lists the alerts that matter to workspaces: those that the first
// one chose, and those that touch a place in any.
func (s *Server) alertsFor(ctx context.Context, tree []string, list []wxalert.Alert) (rows []alertRow, set wxalert.AlertSettings, on bool, err error) {
	choices, err := s.db.WeatherChoices(ctx)
	if err != nil {
		return nil, set, false, err
	}
	set = choices.Of(tree[0]).Settings.Alerts
	for _, id := range tree {
		on = on || choices.Of(id).Settings.Alerts.Enabled
	}
	touched, err := s.db.TouchedIn(ctx, tree)
	if err != nil {
		return nil, set, false, err
	}
	places := map[[2]string][]alertPlace{}
	for _, x := range touched {
		k := [2]string{x.Source, x.AlertID}
		places[k] = append(places[k], alertPlace{ID: x.ResourceID, Name: x.Name, Kind: x.Kind, Workspace: x.Workspace, Acts: x.Acts})
	}
	for _, a := range list {
		if p := places[[2]string{a.Source, a.ID}]; len(p) > 0 || set.Wants(a) {
			rows = append(rows, alertRow{Alert: a, Until: a.Until(), Places: p})
		}
	}
	return rows, set, on, nil
}

// listWeatherAlerts lists them, the worst first.
func (s *Server) listWeatherAlerts(w http.ResponseWriter, r *http.Request, c *caller) {
	tree, ok := s.workTree(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	list, _, err := s.db.Alerts(ctx, s.now(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slices.SortStableFunc(list, wxalert.Compare)
	rows, set, on, err := s.alertsFor(ctx, rootFirst(tree, r.PathValue("id")), list)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sources, err := s.alertSources(ctx, sourcesOf(set, rows), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": s.hasAlerts(), "enabled": on && s.hasAlerts(), "language": set.Language, "items": nonNil(rows), "sources": sources})
}

func rootFirst(tree []string, root string) []string {
	return append([]string{root}, slices.DeleteFunc(slices.Clone(tree), func(x string) bool { return x == root })...)
}

// sourcesOf are those whose problems matter here.
func sourcesOf(set wxalert.AlertSettings, rows []alertRow) []string {
	out := []string{}
	if set.Enabled {
		out = append(out, set.Sources...)
	}
	for _, x := range rows {
		if !slices.Contains(out, x.Source) {
			out = append(out, x.Source)
		}
	}
	return out
}

// mapAlert is an alert as an area on a map.
type mapAlert struct {
	Source string        `json:"source"`
	ID     string        `json:"id"`
	Level  int           `json:"level"`
	Hazard string        `json:"hazard"`
	Words  wxalert.Words `json:"words"`
	Sent   time.Time     `json:"sent"`
	Begins time.Time     `json:"begins,omitzero"`
	Until  time.Time     `json:"until,omitzero"`
	URL    string        `json:"url,omitempty"`
	Places int           `json:"places"`
	Shape  wxalert.Shape `json:"shape"`
}

func (s *Server) weatherMap(w http.ResponseWriter, r *http.Request, c *caller) {
	if tree, ok := s.workTree(w, r, c); ok {
		s.sendWeatherMap(w, r, rootFirst(tree, r.PathValue("id")))
	}
}

// sharedWeatherMap is for visitors of a dashboard with alerts on its map.
func (s *Server) sharedWeatherMap(w http.ResponseWriter, r *http.Request, c *caller) {
	if !boardMapHas(c, "alerts") {
		writeError(w, http.StatusNotFound, "there are no weather alerts here")
		return
	}
	s.sendWeatherMap(w, r, []string{c.link.OwnerWorkspace})
}

// sendWeatherMap sends the areas in ?bbox=south,west,north,east, as fine as
// ?zoom= can show them.
func (s *Server) sendWeatherMap(w http.ResponseWriter, r *http.Request, tree []string) {
	box, err := parseBox(r.URL.Query().Get("bbox"))
	zoom, zerr := strconv.Atoi(r.URL.Query().Get("zoom"))
	if err != nil || zerr != nil || zoom < 0 || zoom > 25 {
		writeError(w, http.StatusBadRequest, "give bbox as south,west,north,east in degrees, and zoom")
		return
	}
	list, _, err := s.alertsWithAreas(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, set, on, err := s.alertsFor(r.Context(), tree, list)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sources, err := s.alertSources(r.Context(), sourcesOf(set, rows), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pixel := 360 / (256 * math.Pow(2, float64(zoom)))
	out, more := []mapAlert{}, false
	for _, a := range rows {
		if b := a.Shape.Box(); len(a.Shape) == 0 || b[0] > box[3] || b[2] < box[1] || b[1] > box[2] || b[3] < box[0] {
			continue
		}
		if len(out) == maxMapAlerts {
			more = true
			break
		}
		shape := a.Shape
		if pixel > wxalert.Fine {
			shape = shape.Simplify(pixel)
		}
		words := a.In(set.Language)
		words.Text, words.Instruction = "", "" // long; the alert itself has them
		out = append(out, mapAlert{Source: a.Source, ID: a.ID, Level: a.Level, Hazard: a.Hazard, Words: words, Sent: a.Sent, Begins: a.Begins, Until: a.Until, URL: a.URL, Places: len(a.Places), Shape: shape})
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": on && s.hasAlerts(), "items": out, "more": more, "sources": sources})
}

// resourceWeatherAlerts lists those that touch one device or asset.
func (s *Server) resourceWeatherAlerts(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, alertStream)
	if !ok {
		return
	}
	ctx := r.Context()
	choices, err := s.db.WeatherChoices(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set := choices.Of(d.OwnerWorkspace).Settings.Alerts
	touched, err := s.db.AlertPlaces(ctx, []string{d.ID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, _, err := s.db.Alerts(ctx, s.now(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slices.SortStableFunc(list, wxalert.Compare)
	rows := []alertRow{}
	for _, a := range list {
		if slices.ContainsFunc(touched, func(x store.AlertPlace) bool { return x.Source == a.Source && x.AlertID == a.ID }) {
			rows = append(rows, alertRow{Alert: a, Until: a.Until()})
		}
	}
	sources, err := s.alertSources(ctx, sourcesOf(set, rows), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": s.hasAlerts(), "enabled": set.Enabled && s.hasAlerts(), "chosen": set.Enabled && set.Places.Chooses(d.Kind == model.KindAsset, d.Labels),
		"language": set.Language, "items": rows, "sources": sources})
}

// getWeatherAlert returns one, also for a while after it is over. Everybody
// may read them: they are public.
func (s *Server) getWeatherAlert(w http.ResponseWriter, r *http.Request, _ *caller) {
	a, gone, err := s.db.Alert(r.Context(), r.PathValue("source"), r.PathValue("alert"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this alert is no longer kept")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, alertRow{Alert: a, Until: a.Until(), Gone: gone || a.Over(s.now())})
}
