package api

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
)

// lookout keeps how everything is doing, for all who look at the map. It is
// read again when someone asks and it is a few seconds old, or longer when
// reading it takes long.
type lookout struct {
	mu    sync.Mutex
	index *overview.Index
	read  time.Time           // when it was read
	keep  time.Duration       // for how long it is good
	every time.Duration       // at least
	past  map[string]*rewound // moments of the past, see replay.go
}

const lookEvery = 3 * time.Second

func (l *lookout) get(ctx context.Context, s *Server) (*overview.Index, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.index != nil && time.Since(l.read) < l.keep {
		return l.index, nil
	}
	start := time.Now()
	// Others wait for this one, so it goes on when who asked goes away.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer stop()
	g, err := s.db.LookAround(ctx, overview.PositionStreams, overview.PositionNotes)
	if err != nil {
		return nil, err
	}
	l.index = overview.Build(g, s.now())
	l.read = time.Now()
	l.keep = max(l.every, 5*l.read.Sub(start))
	if l.every < 0 {
		l.keep = 0
	}
	return l.index, nil
}

// forget makes the next one who asks see what was just changed.
func (l *lookout) forget() {
	l.mu.Lock()
	l.index, l.past = nil, nil
	l.mu.Unlock()
}

// rights are what the caller may see when looking at a workspace and those
// inside it, or at all of theirs if ws is empty.
func (s *Server) rights(ctx context.Context, c *caller, ws string) (overview.Rights, []string, error) {
	r := overview.Rights{Scope: map[string]bool{}, Full: map[string]bool{}, Shared: map[string]bool{}}
	all, err := s.db.ListWorkspaces(ctx)
	if err != nil {
		return r, nil, err
	}
	var scope []string
	for _, w := range all {
		if !c.visibleWorkspace(w.ID) {
			continue
		}
		r.Full[w.ID] = true
		if ws == "" || slices.Contains(c.chain(w.ID), ws) {
			r.Scope[w.ID] = true
			scope = append(scope, w.ID)
		}
	}
	who := access.Principal{UserID: c.user.ID, Teams: c.teams, Workspaces: scope}
	grants, err := s.db.GrantsFor(ctx, who, "", s.now())
	if err != nil {
		return r, nil, err
	}
	byOwner := map[string][]access.Grant{}
	for _, g := range grants {
		byOwner[g.OwnerWorkspace] = append(byOwner[g.OwnerWorkspace], g)
		r.Shared[g.OwnerWorkspace] = true
	}
	ask := func(res model.Resource, perm access.Permission, stream string, all bool) access.Decision {
		return access.Decide(who, access.Request{Resource: res, Permission: perm, Stream: stream, AllStreams: all, Now: s.now()}, nil, byOwner[res.OwnerWorkspace])
	}
	r.See = func(res model.Resource) bool { return ask(res, access.PermView, "", false).Allowed }
	r.Read = func(res model.Resource, stream string, at time.Time) bool {
		d := ask(res, access.PermReadData, stream, stream == "")
		return d.Allowed && (at.IsZero() || !at.Before(d.DataFrom))
	}
	return r, scope, nil
}

// look makes the caller's view of ?workspace= and the filters: label=key=value
// and status, both repeatable, deviceType, systemType and q. It returns the
// view without the filters too. With ?at= it is that of a past moment, which
// is returned as well.
func (s *Server) look(w http.ResponseWriter, r *http.Request, c *caller) (view, all *overview.View, scope []string, at time.Time, ok bool) {
	q := r.URL.Query()
	labels, fine := parseLabelQuery(r)
	if !fine {
		writeError(w, http.StatusBadRequest, "label filters look like label=key=value")
		return
	}
	f := overview.Filter{Labels: labels, DeviceType: q.Get("deviceType"), SystemType: q.Get("systemType"), Text: strings.TrimSpace(q.Get("q"))}
	for _, st := range q["status"] {
		if !slices.Contains(overview.Statuses, overview.Status(st)) {
			writeError(w, http.StatusBadRequest, "status is one of ok, none, quiet, attention, urgent, hidden")
			return
		}
		f.Statuses = append(f.Statuses, overview.Status(st))
	}
	at, fine = s.moment(w, r)
	if !fine {
		return
	}
	ws := q.Get("workspace")
	if ws != "" && !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	rights, scope, err := s.rights(r.Context(), c, ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var index *overview.Index
	if at.IsZero() {
		index, err = s.lookout.get(r.Context(), s)
	} else {
		index, err = s.lookBack(r.Context(), c, at, append(slices.Collect(maps.Keys(rights.Shared)), scope...))
		rights = rights.At(at)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	all = index.See(rights)
	return all.Only(f), all, scope, at, true
}

func (s *Server) overviewRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/overview", s.overview)
	auth("GET /api/v1/overview/map", s.overviewMap)
}

// maxNeeds is how much of what needs someone one answer holds.
const maxNeeds = 100

// overview counts everything by status, says what it can be narrowed by and
// lists what needs someone.
func (s *Server) overview(w http.ResponseWriter, r *http.Request, c *caller) {
	view, all, scope, at, ok := s.look(w, r, c)
	if !ok {
		return
	}
	needs := view.Needs()
	q := r.URL.Query()
	if len(q["label"]) == 0 && len(q["status"]) == 0 && q.Get("deviceType") == "" && q.Get("systemType") == "" && q.Get("q") == "" {
		more, err := s.peopleNeeds(r.Context(), scope, at)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		needs = append(needs, more...)
		overview.SortNeeds(needs)
	}
	n := len(needs)
	writeJSON(w, http.StatusOK, map[string]any{
		"at": view.At, "totals": view.Totals(), "facets": all.Facets(), "needs": needs[:min(n, maxNeeds)], "needsCount": n,
	})
}

// peopleNeeds are the commands that wait for a person, the open incidents and
// the instruments whose calibration is overdue.
func (s *Server) peopleNeeds(ctx context.Context, scope []string, at time.Time) ([]overview.Need, error) {
	var out []overview.Need
	var waiting []store.Approval
	var err error
	past := !at.IsZero()
	if past {
		waiting, err = s.db.ApprovalsThen(ctx, scope, at, maxNeeds)
	} else {
		waiting, err = s.db.Approvals(ctx, scope, true, s.now(), maxNeeds)
	}
	if err != nil {
		return nil, err
	}
	for _, a := range waiting {
		n := overview.Need{Kind: "approval", ID: a.ID, Name: a.AutomationName, WorkspaceID: a.WorkspaceID, Status: overview.Urgent, Label: a.ResourceName, Since: &a.CreatedAt}
		out = append(out, n)
	}
	var open []store.Incident
	var shared []incidentRow
	if past {
		open, err = s.db.IncidentsIn(ctx, scope, at, at, maxNeeds)
	} else if open, err = s.db.Incidents(ctx, scope, true, maxNeeds); err == nil {
		shared, err = s.sharedIncidents(ctx, scope, true, maxNeeds)
	}
	if err != nil {
		return nil, err
	}
	for _, i := range open {
		shared = append(shared, incidentRow{Incident: i})
	}
	for _, i := range shared {
		n := overview.Need{Kind: "incident", ID: i.ID, Name: i.Title, WorkspaceID: i.WorkspaceID, Status: overview.Attention, Label: i.Location, Since: &i.StartedAt, Lat: i.Lat, Lon: i.Lon}
		if i.SharedBy != "" {
			n.Label = strings.TrimSuffix("shared by "+i.SharedBy+", "+i.Location, ", ")
		}
		if i.Severity == "major" || i.Severity == "critical" {
			n.Status = overview.Urgent
		}
		out = append(out, n)
	}
	if past {
		return out, nil
	}
	due, err := s.db.CalibrationsDue(ctx, scope, s.now())
	if err != nil {
		return nil, err
	}
	for ws, count := range due {
		out = append(out, overview.Need{Kind: "calibration", WorkspaceID: ws, Status: overview.Attention, Count: count})
	}
	return out, nil
}

// overviewMap draws a part of the map: ?bbox=south,west,north,east&zoom=n.
func (s *Server) overviewMap(w http.ResponseWriter, r *http.Request, c *caller) {
	q := r.URL.Query()
	zoom, err := strconv.Atoi(q.Get("zoom"))
	var b [4]float64
	sides := strings.Split(q.Get("bbox"), ",")
	for i := 0; i < 4 && err == nil && len(sides) == 4; i++ {
		b[i], err = strconv.ParseFloat(sides[i], 64)
	}
	// The comparisons are false for NaN too.
	if err != nil || len(sides) != 4 || zoom < 0 || zoom > 22 || !(b[0] <= b[2]) || !(b[1] <= b[3]) {
		writeError(w, http.StatusBadRequest, "bbox is south,west,north,east in degrees, and zoom 0 to 22")
		return
	}
	view, _, _, _, ok := s.look(w, r, c)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, view.Map(overview.Box{South: b[0], West: b[1], North: b[2], East: b[3]}, zoom))
}
