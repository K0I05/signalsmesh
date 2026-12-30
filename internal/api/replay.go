package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Replay shows a moment of the past: ?at= on the overview, its map, systems,
// relations and floors. Readings and alarms are as they were. What people set
// is as it is now, except relations, which have dates.

const (
	maxReplay      = 31 * 24 * time.Hour // of one timeline
	maxReplaySpans = 1000                // alarms on it
	maxRewound     = 40                  // moments kept
	rewoundFor     = time.Minute         // readings of the past may still come in
	maxRewinding   = 4                   // moments read at the same time
)

func (s *Server) replayRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/replay", s.replay)
	auth("GET /api/v1/resources/{id}/replay", s.replayThing)
}

// moment reads ?at=, a time in the past. Without it, or when it is not past
// yet, the time is zero, which means now.
func (s *Server) moment(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	q := r.URL.Query().Get("at")
	if q == "" {
		return time.Time{}, true
	}
	at, err := time.Parse(time.RFC3339, q)
	if err != nil {
		writeError(w, http.StatusBadRequest, "at is a time like 2026-05-01T06:00:00Z")
		return at, false
	}
	at = at.UTC().Truncate(time.Second)
	if !at.Before(s.now()) {
		return time.Time{}, true
	}
	return at, true
}

func (s *Server) orNow(at time.Time) time.Time {
	if at.IsZero() {
		return s.now()
	}
	return at
}

// alarmsOn returns the alarms on some devices and assets that are open now,
// or that were at a time.
func (s *Server) alarmsOn(ctx context.Context, ids []string, at time.Time) ([]store.Alarm, error) {
	if at.IsZero() {
		return s.db.OpenAlarmsOn(ctx, ids)
	}
	return s.db.AlarmsThen(ctx, ids, at)
}

// rewound is a moment that was read, or is being read until done is closed.
type rewound struct {
	done  chan struct{}
	index *overview.Index
	err   error
	read  time.Time
}

var rewinding = make(chan struct{}, maxRewinding)

// lookBack returns how all was at a time in the workspaces of some owners,
// with those they are inside of and those inside them, so that every system
// has all of its equipment. People who look at the same moment share it.
func (s *Server) lookBack(ctx context.Context, c *caller, at time.Time, owners []string) (*overview.Index, error) {
	var roots []string
	for _, ws := range owners {
		if chain := c.chain(ws); len(chain) > 0 {
			roots = append(roots, chain[len(chain)-1])
		}
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	key := strconv.FormatInt(at.Unix(), 36) + "/" + strings.Join(roots, ",")

	l := &s.lookout
	l.mu.Lock()
	x := l.past[key]
	if x != nil && !x.read.IsZero() && time.Since(x.read) > rewoundFor {
		x = nil
	}
	if x == nil {
		x = &rewound{done: make(chan struct{})}
		if l.past == nil {
			l.past = map[string]*rewound{}
		}
		for len(l.past) >= maxRewound {
			old, first := "", true
			for k, y := range l.past {
				if first || !y.read.IsZero() && (l.past[old].read.IsZero() || y.read.Before(l.past[old].read)) {
					old, first = k, false
				}
			}
			delete(l.past, old)
		}
		l.past[key] = x
		go func() {
			// Others may wait for this one, so it goes on when who asked goes away.
			ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer stop()
			rewinding <- struct{}{}
			index, err := s.rewind(ctx, at, roots)
			<-rewinding
			l.mu.Lock()
			x.index, x.err, x.read = index, err, time.Now()
			if err != nil && l.past[key] == x {
				delete(l.past, key)
			}
			l.mu.Unlock()
			close(x.done)
		}()
	}
	l.mu.Unlock()
	select {
	case <-x.done:
		return x.index, x.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) rewind(ctx context.Context, at time.Time, roots []string) (*overview.Index, error) {
	var all []string
	for _, ws := range roots {
		tree, err := s.db.Descendants(ctx, ws)
		if err != nil {
			return nil, err
		}
		all = append(all, tree...)
	}
	g, err := s.db.LookBack(ctx, all, at, overview.PositionStreams, overview.PositionNotes)
	if err != nil {
		return nil, err
	}
	return overview.Build(g, at), nil
}

type replayIncident struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Severity string     `json:"severity"`
	OpenedAt time.Time  `json:"openedAt"`
	ClosedAt *time.Time `json:"closedAt,omitempty"`
}

// replay returns the alarms and incidents of ?workspace= and those inside it
// that were open between ?from= and ?to=, for the timeline.
func (s *Server) replay(w http.ResponseWriter, r *http.Request, c *caller) {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	to, err2 := time.Parse(time.RFC3339, q.Get("to"))
	if err1 != nil || err2 != nil || !from.Before(to) || to.Sub(from) > maxReplay+2*time.Hour {
		writeError(w, http.StatusBadRequest, "from and to are times like 2026-05-01T06:00:00Z, at most 31 days apart")
		return
	}
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	alarms, more, err := s.db.AlarmSpans(r.Context(), nonNil(wss), from, to, maxReplaySpans)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.db.IncidentsIn(r.Context(), nonNil(wss), from, to, 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	incidents := make([]replayIncident, len(list))
	for i, x := range list {
		incidents[i] = replayIncident{x.ID, x.Title, x.Severity, x.CreatedAt, x.ClosedAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alarms": nonNil(alarms), "more": more, "incidents": incidents})
}

type thenAlarm struct {
	ID       string    `json:"id"`
	Rule     string    `json:"rule"`
	Severity string    `json:"severity"`
	RaisedAt time.Time `json:"raisedAt"`
	Acked    bool      `json:"acked,omitempty"`
}

// replayThing returns a device or asset as it was ?at= a time: its status,
// all readings and the alarms that were open.
func (s *Server) replayThing(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	if d.Kind != model.KindDevice && d.Kind != model.KindAsset {
		writeError(w, http.StatusBadRequest, "only of a device or an asset")
		return
	}
	at = s.orNow(at)
	ctx := r.Context()
	fail := func(err error) { s.fail(w, r, err) }
	latest, err := s.db.LatestThen(ctx, []string{d.ID}, nil, at)
	if err != nil {
		fail(err)
		return
	}
	streams := map[string]store.Point{}
	var seen *time.Time
	gate := s.gate(c)
	for name, p := range latest[d.ID] {
		ok, err := gate.allowed(ctx, d, name, p.TS)
		if err != nil {
			fail(err)
			return
		}
		if ok {
			streams[name] = p
			if seen == nil || p.TS.After(*seen) {
				seen = &p.TS
			}
		}
	}
	alarms := []thenAlarm{}
	list, err := s.db.AlarmsThen(ctx, []string{d.ID}, at)
	if err != nil {
		fail(err)
		return
	}
	for _, a := range list {
		if c.visibleWorkspace(a.WorkspaceID) {
			alarms = append(alarms, thenAlarm{a.ID, a.RuleName, a.Severity, a.RaisedAt, a.AckedAt != nil})
		}
	}
	quiet := d.Kind == model.KindDevice && seen != nil && at.Sub(*seen) > overview.QuietAfter(d.Labels)
	writeJSON(w, http.StatusOK, map[string]any{"id": d.ID, "kind": d.Kind, "name": d.Name, "workspaceId": d.OwnerWorkspace, "labels": d.Labels, "at": at,
		"lastSeen": seen, "quiet": quiet, "streams": streams, "alarms": alarms})
}
