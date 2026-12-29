package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxLiveIDs = 500

// LiveHeartbeat is how often an idle live stream sends a comment line, so
// proxies keep it open and clients notice a dead connection.
var LiveHeartbeat = 25 * time.Second

// LiveRecheck is how often an open live stream checks that the caller may
// still have what it sends.
var LiveRecheck = time.Minute

// liveStream sends Server-Sent Events while the request is open: one
// "change" event ({"k": kind, "id": resource}) per change to the resources
// (or incidents) in ?ids=, after a "ready" event. Data and attribute changes need
// read_data; alarm and command changes need view. When the client falls
// behind, a "resync" event says to reload everything.
func (s *Server) liveStream(w http.ResponseWriter, r *http.Request, c *caller) {
	if s.opts.Live == nil {
		writeError(w, http.StatusNotImplemented, "live updates are off on this server")
		return
	}
	var ids []string
	for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > maxLiveIDs {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("ids is a comma-separated list of 1 to %d resource IDs", maxLiveIDs))
		return
	}
	ctx := r.Context()
	follow, readable, err := s.liveAccess(ctx, c, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sub := s.opts.Live.Subscribe(follow)
	defer sub.Close()

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(event string, v any) bool {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("ready", map[string]any{"following": follow}) {
		return
	}
	beat := time.NewTicker(LiveHeartbeat)
	defer beat.Stop()
	check := time.NewTicker(LiveRecheck)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.opts.Live.Done():
			return
		case <-check.C:
			// Access may have ended since: a sign-out, a share taken back.
			c, err := s.callerOf(ctx, c.token)
			if err != nil {
				return
			}
			var now []string
			if now, readable, err = s.liveAccess(ctx, c, ids); err != nil || !slices.Equal(now, follow) {
				return // the client comes back and follows what is left
			}
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case ch := <-sub.C:
			if sub.Lost() && !send("resync", map[string]any{}) {
				return
			}
			if (ch.Kind == store.ChangeData || ch.Kind == store.ChangeAttributes) && !readable[ch.ID] {
				continue
			}
			if !send("change", ch) {
				return
			}
		}
	}
}

// liveAccess returns which of the IDs the caller may follow, and of which
// they may read the data.
func (s *Server) liveAccess(ctx context.Context, c *caller, ids []string) (follow []string, readable map[string]bool, err error) {
	found, err := s.db.Resources(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	readable = map[string]bool{}
	gate := s.gate(c)
	for _, id := range ids {
		res, ok := found[id]
		if !ok {
			// It may be an incident. Unknown IDs are ignored, like ones the
			// caller cannot see.
			if i, err := s.db.GetIncident(ctx, id); err == nil {
				may := c.visibleWorkspace(i.WorkspaceID)
				if !may {
					f, err := s.follows(ctx, c, i)
					if err != nil {
						return nil, nil, err
					}
					may = f != nil
				}
				if may {
					follow = append(follow, id)
				}
			}
			continue
		}
		see, err := gate.decide(ctx, access.Request{Resource: res, Permission: access.PermView})
		if err != nil {
			return nil, nil, err
		}
		if !see.Allowed {
			continue
		}
		follow = append(follow, id)
		read, err := gate.decide(ctx, access.Request{Resource: res, Permission: access.PermReadData})
		if err != nil {
			return nil, nil, err
		}
		readable[id] = read.Allowed
	}
	return follow, readable, nil
}
