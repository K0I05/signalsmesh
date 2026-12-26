package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxLiveIDs = 500

// LiveHeartbeat is how often an idle live stream sends a comment line, so
// proxies keep it open and clients notice a dead connection.
var LiveHeartbeat = 25 * time.Second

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
	readable := map[string]bool{}
	var follow []string
	for _, id := range ids {
		res, err := s.db.GetResource(ctx, id)
		if err != nil {
			// It may be an incident. Unknown IDs are ignored, like ones the
			// caller cannot see.
			if i, err := s.db.GetIncident(ctx, id); err == nil && c.visibleWorkspace(i.WorkspaceID) {
				follow = append(follow, id)
			}
			continue
		}
		if d, err := s.decide(ctx, c, res, access.PermView, ""); err != nil || !d.Allowed {
			continue
		}
		follow = append(follow, id)
		if d, err := s.decide(ctx, c, res, access.PermReadData, ""); err == nil && d.Allowed {
			readable[id] = true
		}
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.opts.Live.Done():
			return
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
