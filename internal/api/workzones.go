package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wzdx"
)

func (s *Server) workZoneRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/workspaces/{id}/work-zones", s.listWorkZones)
	auth("POST /api/v1/workspaces/{id}/work-zones", s.createWorkZone)
	auth("GET /api/v1/workspaces/{id}/work-zones/map", s.workZoneMap)
	auth("GET /api/v1/work-zones/{id}", s.getWorkZone)
	auth("PUT /api/v1/work-zones/{id}", s.updateWorkZone)
	auth("PATCH /api/v1/work-zones/{id}", s.progressWorkZone)
	auth("DELETE /api/v1/work-zones/{id}", s.deleteWorkZone)

	auth("GET /api/v1/workspaces/{id}/work-zone-feed", s.getWorkZoneOutput)
	auth("PUT /api/v1/workspaces/{id}/work-zone-feed", s.putWorkZoneOutput)
	auth("DELETE /api/v1/workspaces/{id}/work-zone-feed", s.deleteWorkZoneOutput)

	auth("GET /api/v1/workspaces/{id}/work-zone-sources", s.listWorkZoneFeeds)
	auth("POST /api/v1/workspaces/{id}/work-zone-sources", s.createWorkZoneFeed)
	auth("PUT /api/v1/work-zone-sources/{id}", s.updateWorkZoneFeed)
	auth("DELETE /api/v1/work-zone-sources/{id}", s.deleteWorkZoneFeed)
	auth("POST /api/v1/work-zone-sources/{id}/read", s.readWorkZoneFeed)
}

// workZoneRow is a work zone as the caller sees it.
type workZoneRow struct {
	model.WorkZone
	State    string `json:"state"`
	Effect   string `json:"effect"`
	SharedBy string `json:"sharedBy,omitempty"` // the workspace that shares it, if it is not one's own
}

func (s *Server) workZoneRow(z model.WorkZone, sharedBy string) workZoneRow {
	row := workZoneRow{WorkZone: z, State: z.Spec.State(s.now()), Effect: z.Spec.Effect(), SharedBy: sharedBy}
	if sharedBy != "" { // the equipment has shares of its own
		row.Labels, row.Spec.Devices, row.Spec.Publish = map[string]string{}, nil, false
	}
	return row
}

// workZonesIn lists the work zones of workspaces and those shared with them
// or with the caller.
func (s *Server) workZonesIn(ctx context.Context, c *caller, tree []string) ([]workZoneRow, error) {
	grants, err := s.db.GrantsFor(ctx, access.Principal{UserID: c.user.ID, Teams: c.teams, Workspaces: tree}, "", s.now())
	if err != nil {
		return nil, err
	}
	shared := map[string]string{}
	if err := s.granted(ctx, grants, model.KindWorkZone, shared); err != nil {
		return nil, err
	}
	ids := []string{}
	for id := range shared {
		ids = append(ids, id)
	}
	list, err := s.db.WorkZones(ctx, tree, ids)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if len(ids) > 0 {
		all, err := s.db.ListWorkspaces(ctx)
		if err != nil {
			return nil, err
		}
		for _, w := range all {
			names[w.ID] = w.Name
		}
	}
	out := make([]workZoneRow, len(list))
	for i, z := range list {
		by := ""
		if !slices.Contains(tree, z.OwnerWorkspace) {
			by = names[z.OwnerWorkspace]
		}
		out[i] = s.workZoneRow(z, by)
	}
	return out, nil
}

// workTree returns the workspace in the path and, with ?below=true, those
// inside it.
func (s *Server) workTree(w http.ResponseWriter, r *http.Request, c *caller) ([]string, bool) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return nil, false
	}
	if r.URL.Query().Get("below") != "true" {
		return []string{id}, true
	}
	tree, err := s.db.Descendants(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return tree, true
}

func over(state string) bool { return state == model.WorkEnded || state == model.WorkCancelled }

// listWorkZones lists those that are planned or going on, or with ?over=true
// those that are not.
func (s *Server) listWorkZones(w http.ResponseWriter, r *http.Request, c *caller) {
	tree, ok := s.workTree(w, r, c)
	if !ok {
		return
	}
	list, err := s.workZonesIn(r.Context(), c, tree)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	want := r.URL.Query().Get("over") == "true"
	list = slices.DeleteFunc(list, func(z workZoneRow) bool { return over(z.State) != want })
	slices.SortStableFunc(list, func(a, b workZoneRow) int {
		if want {
			return b.Spec.Ends.Compare(a.Spec.Ends)
		}
		return a.Spec.Starts.Compare(b.Spec.Starts)
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

// mapZone is a work zone on the map.
type mapZone struct {
	ID          string           `json:"id,omitempty"` // empty for those of feeds
	Name        string           `json:"name"`
	State       string           `json:"state"`
	Effect      string           `json:"effect"`
	Path        [][2]float64     `json:"path"`
	Starts      time.Time        `json:"starts"`
	Ends        time.Time        `json:"ends,omitzero"`
	Description string           `json:"description,omitempty"`
	Workers     *bool            `json:"workers,omitempty"`
	Lanes       []model.WorkLane `json:"lanes,omitempty"`
	From        string           `json:"from,omitempty"` // the feed or workspace, when it is not one's own
}

// maxMapZones is how many work zones one answer of the map holds, and
// feedLapse how long what a feed said counts without reading it again.
const (
	maxMapZones = 1000
	feedLapse   = 24 * time.Hour
)

// workZoneMap returns the work zones in ?bbox=south,west,north,east that are
// planned for the next days or going on, those of feeds too.
func (s *Server) workZoneMap(w http.ResponseWriter, r *http.Request, c *caller) {
	tree, ok := s.workTree(w, r, c)
	if !ok {
		return
	}
	box, err := parseBox(r.URL.Query().Get("bbox"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, now := r.Context(), s.now()
	out, more := []mapZone{}, false
	add := func(id, name, from string, z model.WorkZoneSpec) {
		state := z.State(now)
		b := z.Bounds()
		// What is weeks away would only hide what matters now.
		if over(state) || state == model.WorkPlanned && z.Starts.Sub(now) > 7*24*time.Hour || b[0] > box[2] || b[2] < box[0] || b[1] > box[3] || b[3] < box[1] {
			return
		}
		if len(out) == maxMapZones {
			more = true
			return
		}
		out = append(out, mapZone{ID: id, Name: name, State: state, Effect: z.Effect(), Path: z.Path, Starts: z.Starts, Ends: z.Ends, Description: z.Description, Workers: z.Workers, Lanes: z.Lanes, From: from})
	}
	own, err := s.workZonesIn(ctx, c, tree)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, z := range own {
		add(z.ID, z.Name, z.SharedBy, z.Spec)
	}
	// Feeds of the workspaces above are for those inside too.
	outside, err := s.db.OutsideWorkZones(ctx, append(c.chain(r.PathValue("id")), tree...), box, now.Add(-feedLapse), 3*maxMapZones)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, z := range outside {
		add("", z.Name, z.FeedName, z.Spec)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "more": more || len(outside) == 3*maxMapZones})
}

func parseBox(v string) (b [4]float64, err error) {
	sides := strings.Split(v, ",")
	for i := 0; i < 4 && err == nil && len(sides) == 4; i++ {
		b[i], err = strconv.ParseFloat(sides[i], 64)
	}
	// The comparisons are false for NaN too.
	if err != nil || len(sides) != 4 || !(b[0] <= b[2]) || !(b[1] <= b[3]) {
		return b, errors.New("bbox is south,west,north,east in degrees")
	}
	return b, nil
}

type workZoneInput struct {
	Name   string             `json:"name"`
	Labels map[string]string  `json:"labels"`
	Spec   model.WorkZoneSpec `json:"spec"`
}

// checkWorkZone checks what a work zone of a workspace would become.
func (s *Server) checkWorkZone(ctx context.Context, ws string, in *workZoneInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return invalid("name is required (max 200 characters)")
	}
	if msg := validLabels(in.Labels); msg != "" {
		return invalid("%s", msg)
	}
	slices.Sort(in.Spec.Devices)
	in.Spec.Devices = slices.Compact(in.Spec.Devices)
	if err := in.Spec.Validate(); err != nil {
		return invalid("%v", err)
	}
	if len(in.Spec.Devices) > 0 {
		tree, err := s.db.Descendants(ctx, ws)
		if err != nil {
			return err
		}
		list, err := s.db.ListDevices(ctx, store.DeviceFilter{Workspaces: tree, Only: in.Spec.Devices})
		if err != nil {
			return err
		}
		if len(list) != len(in.Spec.Devices) {
			return invalid("the devices of a work zone are in its workspace or in one inside it")
		}
	}
	return nil
}

func (s *Server) workZoneSaved(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a work zone with that name already exists in this workspace")
		return false
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "work zone not found")
		return false
	}
	return s.valid(w, r, err)
}

func (s *Server) createWorkZone(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in workZoneInput
	if !decode(w, r, &in) {
		return
	}
	noProgress(&in.Spec, model.WorkZoneSpec{})
	if err := s.checkWorkZone(r.Context(), ws, &in); !s.valid(w, r, err) {
		return
	}
	z, err := s.db.CreateWorkZone(r.Context(), model.WorkZone{Resource: model.Resource{OwnerWorkspace: ws, Name: in.Name, Labels: in.Labels}, Spec: in.Spec})
	if !s.workZoneSaved(w, r, err) {
		return
	}
	s.audit(r, c, ws, "work_zone.create", "work_zone:"+z.ID, nil, map[string]any{"name": z.Name, "publish": z.Spec.Publish})
	writeJSON(w, http.StatusCreated, s.workZoneRow(z, ""))
}

// noProgress keeps what happened as it is: that has a call of its own, so
// that someone with an old form open does not take it back.
func noProgress(to *model.WorkZoneSpec, was model.WorkZoneSpec) {
	to.BeganAt, to.EndedAt, to.Cancelled, to.Workers, to.WorkersAt = was.BeganAt, was.EndedAt, was.Cancelled, was.Workers, was.WorkersAt
}

// loadWorkZone returns a work zone that the caller may see, and whether it is
// one of their own.
func (s *Server) loadWorkZone(w http.ResponseWriter, r *http.Request, c *caller, edit bool) (z model.WorkZone, own, ok bool) {
	z, err := s.db.GetWorkZone(r.Context(), r.PathValue("id"))
	if err == nil {
		var d access.Decision
		if d, err = s.decide(r.Context(), c, z.Resource, access.PermView, ""); err == nil && !d.Allowed {
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "work zone not found")
		return z, false, false
	} else if err != nil {
		s.fail(w, r, err)
		return z, false, false
	}
	if edit && !c.can(z.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return z, false, false
	}
	return z, c.visibleWorkspace(z.OwnerWorkspace), true
}

func (s *Server) getWorkZone(w http.ResponseWriter, r *http.Request, c *caller) {
	z, own, ok := s.loadWorkZone(w, r, c, false)
	if !ok {
		return
	}
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := struct {
		workZoneRow
		CanEdit bool   `json:"canEdit"`
		Devices []item `json:"devices"` // that still exist
	}{CanEdit: c.can(z.OwnerWorkspace, "editor"), Devices: []item{}}
	by := ""
	if !own {
		ws, err := s.db.GetWorkspace(r.Context(), z.OwnerWorkspace)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		by = ws.Name
	} else if len(z.Spec.Devices) > 0 {
		list, err := s.db.ListDevices(r.Context(), store.DeviceFilter{Only: z.Spec.Devices})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		z.Spec.Devices = nil
		for _, d := range list {
			if c.visibleWorkspace(d.OwnerWorkspace) { // one may have moved away
				out.Devices = append(out.Devices, item{d.ID, d.Name})
				z.Spec.Devices = append(z.Spec.Devices, d.ID)
			}
		}
	}
	out.workZoneRow = s.workZoneRow(z, by)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateWorkZone(w http.ResponseWriter, r *http.Request, c *caller) {
	z, _, ok := s.loadWorkZone(w, r, c, true)
	if !ok {
		return
	}
	var in workZoneInput
	if !decode(w, r, &in) {
		return
	}
	noProgress(&in.Spec, z.Spec)
	if err := s.checkWorkZone(r.Context(), z.OwnerWorkspace, &in); !s.valid(w, r, err) {
		return
	}
	out, err := s.db.ChangeWorkZone(r.Context(), z.ID, func(z *model.WorkZone) error {
		noProgress(&in.Spec, z.Spec)
		z.Name, z.Labels, z.Spec = in.Name, in.Labels, in.Spec
		return nil
	})
	if !s.workZoneSaved(w, r, err) {
		return
	}
	s.audit(r, c, z.OwnerWorkspace, "work_zone.update", "work_zone:"+z.ID, nil, map[string]any{"name": out.Name, "publish": out.Spec.Publish})
	writeJSON(w, http.StatusOK, s.workZoneRow(out, ""))
}

// progressWorkZone notes what happened: beganAt and endedAt (a time, or null
// to take it back), cancelled, and workers (true, false, or null for not known).
func (s *Server) progressWorkZone(w http.ResponseWriter, r *http.Request, c *caller) {
	z, _, ok := s.loadWorkZone(w, r, c, true)
	if !ok {
		return
	}
	var in struct {
		BeganAt   json.RawMessage `json:"beganAt"`
		EndedAt   json.RawMessage `json:"endedAt"`
		Workers   json.RawMessage `json:"workers"`
		Cancelled *bool           `json:"cancelled"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.now().UTC().Truncate(time.Second)
	when := func(raw json.RawMessage, to **time.Time) error {
		if raw == nil {
			return nil
		}
		var t *time.Time
		if err := json.Unmarshal(raw, &t); err != nil {
			return invalid("beganAt and endedAt are times, or null")
		}
		if t != nil && t.After(now.Add(time.Minute)) {
			return invalid("that time is still to come")
		}
		*to = t
		return nil
	}
	out, err := s.db.ChangeWorkZone(r.Context(), z.ID, func(z *model.WorkZone) error {
		p := &z.Spec
		if err := errors.Join(when(in.BeganAt, &p.BeganAt), when(in.EndedAt, &p.EndedAt)); err != nil {
			return invalid("%v", err)
		}
		if p.BeganAt != nil && p.EndedAt != nil && p.EndedAt.Before(*p.BeganAt) {
			return invalid("it cannot have ended before it began")
		}
		if in.Cancelled != nil {
			p.Cancelled = *in.Cancelled
		}
		if in.Workers != nil {
			if err := json.Unmarshal(in.Workers, &p.Workers); err != nil {
				return invalid("workers is true, false or null")
			}
			p.WorkersAt = &now
		}
		if p.EndedAt != nil || p.Cancelled || p.Workers == nil {
			p.Workers, p.WorkersAt = nil, nil
		}
		return nil
	})
	if !s.workZoneSaved(w, r, err) {
		return
	}
	s.audit(r, c, z.OwnerWorkspace, "work_zone.progress", "work_zone:"+z.ID, nil,
		map[string]any{"beganAt": out.Spec.BeganAt, "endedAt": out.Spec.EndedAt, "cancelled": out.Spec.Cancelled, "workers": out.Spec.Workers})
	writeJSON(w, http.StatusOK, s.workZoneRow(out, ""))
}

func (s *Server) deleteWorkZone(w http.ResponseWriter, r *http.Request, c *caller) {
	z, _, ok := s.loadWorkZone(w, r, c, true)
	if !ok {
		return
	}
	if err := s.db.DeleteResource(r.Context(), z.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, z.OwnerWorkspace, "work_zone.delete", "work_zone:"+z.ID, nil, map[string]any{"name": z.Name})
	w.WriteHeader(http.StatusNoContent)
}

// ---- the feed for others ----

// getWorkZoneOutput returns how a workspace publishes, or nulls. Everyone in
// it may know that it does; the address is for editors.
func (s *Server) getWorkZoneOutput(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	o, err := s.db.GetWorkZoneOutput(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"feed": nil})
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(id, "editor") {
		o.Token = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"feed": o})
}

func (s *Server) putWorkZoneOutput(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in struct {
		Publisher    string `json:"publisher"`
		ContactName  string `json:"contactName"`
		ContactEmail string `json:"contactEmail"`
		PublicDomain bool   `json:"publicDomain"`
		Renew        bool   `json:"renew"` // a new address; the old one stops
	}
	if !decode(w, r, &in) {
		return
	}
	o := store.WorkZoneOutput{WorkspaceID: id, Publisher: strings.TrimSpace(in.Publisher), ContactName: strings.TrimSpace(in.ContactName),
		ContactEmail: strings.TrimSpace(in.ContactEmail), PublicDomain: in.PublicDomain}
	if o.Publisher == "" || len(o.Publisher) > 200 || len(o.ContactName) > 200 {
		writeError(w, http.StatusBadRequest, "publisher is required (max 200 characters)")
		return
	}
	if o.ContactEmail != "" {
		if a, err := mail.ParseAddress(o.ContactEmail); err != nil || a.Address != o.ContactEmail {
			writeError(w, http.StatusBadRequest, "contactEmail is an email address")
			return
		}
	}
	o, err := s.db.PutWorkZoneOutput(r.Context(), o, in.Renew)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "work_zone_feed.publish", "workspace:"+id, nil, map[string]any{"publisher": o.Publisher, "newAddress": in.Renew})
	writeJSON(w, http.StatusOK, map[string]any{"feed": o})
}

func (s *Server) deleteWorkZoneOutput(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.DeleteWorkZoneOutput(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "work_zone_feed.stop", "workspace:"+id, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// outputEvery is how often readers of the published feed should come back.
const outputEvery = time.Minute

// publishedWorkZones is the feed of a workspace and those inside it, for
// anyone who has its address.
func (s *Server) publishedWorkZones(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), s.now()
	w.Header().Set("Access-Control-Allow-Origin", "*") // maps in browsers read it too
	o, err := s.db.WorkZoneOutputByToken(ctx, r.PathValue("token"), now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no feed at this address any more; ask for a new one")
		return
	}
	var raw []byte
	if err == nil {
		var tree []string
		if tree, err = s.db.Descendants(ctx, o.WorkspaceID); err == nil {
			var zones []model.WorkZone
			if zones, err = s.db.WorkZones(ctx, tree, nil); err == nil {
				raw, err = wzdx.Encode(wzdx.Publisher{ID: o.WorkspaceID, Name: o.Publisher, ContactName: o.ContactName, ContactEmail: o.ContactEmail,
					PublicDomain: o.PublicDomain, Every: outputEvery}, zones, now)
			}
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Cache-Control", "public, max-age=30")
	_, _ = w.Write(raw)
}

// ---- feeds of others ----

// listWorkZoneFeeds lists the feeds that a workspace reads, those of the
// workspaces above it too.
func (s *Server) listWorkZoneFeeds(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	list, err := s.db.WorkZoneFeeds(r.Context(), c.chain(id))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range list {
		if !c.can(list[i].WorkspaceID, "admin") {
			list[i].URL = ""
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

type workFeedInput struct {
	Name    string    `json:"name"`
	URL     string    `json:"url"`
	Area    []float64 `json:"area"`
	Enabled *bool     `json:"enabled"`
}

func (in workFeedInput) into(f *store.WorkZoneFeed) error {
	f.Name, f.URL, f.Area, f.Enabled = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), in.Area, in.Enabled == nil || *in.Enabled
	if f.Name == "" || len(f.Name) > 200 {
		return invalid("name is required (max 200 characters)")
	}
	u, err := url.Parse(f.URL)
	if err != nil && secrets.HasRefs(f.URL) { // ${secret:NAME} may stand where a parser does not take it
		u, err = url.Parse(strings.NewReplacer("${", "", "}", "").Replace(f.URL))
	}
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(f.URL) > 2000 {
		return invalid("url is an address that starts with https:// or http://")
	}
	if len(f.Area) == 0 {
		f.Area = nil
	} else if a := f.Area; len(a) != 4 || !model.OnEarth(a[0], a[1]) || !model.OnEarth(a[2], a[3]) || a[0] >= a[2] || a[1] >= a[3] {
		return invalid("area is [south, west, north, east] in degrees")
	}
	return nil
}

func (s *Server) workFeedSaved(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a feed with that name already exists in this workspace")
		return false
	}
	return s.valid(w, r, err)
}

func (s *Server) createWorkZoneFeed(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in workFeedInput
	if !decode(w, r, &in) {
		return
	}
	f := store.WorkZoneFeed{WorkspaceID: id}
	if err := in.into(&f); !s.valid(w, r, err) {
		return
	}
	f, err := s.db.CreateWorkZoneFeed(r.Context(), f)
	if !s.workFeedSaved(w, r, err) {
		return
	}
	s.audit(r, c, id, "work_zone_source.create", "work_zone_source:"+f.ID, nil, map[string]any{"name": f.Name})
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) loadWorkZoneFeed(w http.ResponseWriter, r *http.Request, c *caller) (store.WorkZoneFeed, bool) {
	f, err := s.db.GetWorkZoneFeed(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || err == nil && !c.visibleWorkspace(f.WorkspaceID) {
		writeError(w, http.StatusNotFound, "feed not found")
		return f, false
	} else if err != nil {
		s.fail(w, r, err)
		return f, false
	}
	if !c.can(f.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return f, false
	}
	return f, true
}

func (s *Server) updateWorkZoneFeed(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadWorkZoneFeed(w, r, c)
	if !ok {
		return
	}
	var in workFeedInput
	if !decode(w, r, &in) {
		return
	}
	if err := in.into(&f); !s.valid(w, r, err) {
		return
	}
	f, err := s.db.UpdateWorkZoneFeed(r.Context(), f)
	if !s.workFeedSaved(w, r, err) {
		return
	}
	s.audit(r, c, f.WorkspaceID, "work_zone_source.update", "work_zone_source:"+f.ID, nil, map[string]any{"name": f.Name, "enabled": f.Enabled})
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) deleteWorkZoneFeed(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadWorkZoneFeed(w, r, c)
	if !ok {
		return
	}
	if err := s.db.DeleteWorkZoneFeed(r.Context(), f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, f.WorkspaceID, "work_zone_source.delete", "work_zone_source:"+f.ID, nil, map[string]any{"name": f.Name})
	w.WriteHeader(http.StatusNoContent)
}

// readWorkZoneFeed reads a feed now, and returns how that went.
func (s *Server) readWorkZoneFeed(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadWorkZoneFeed(w, r, c)
	if !ok {
		return
	}
	if s.eng == nil || !f.Enabled {
		writeError(w, http.StatusConflict, "this feed is switched off")
		return
	}
	err := s.eng.ReadWorkZoneFeed(r.Context(), f)
	if err == nil {
		f, err = s.db.GetWorkZoneFeed(r.Context(), f.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}
