package api

import (
	"errors"
	"net/http"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// maxLinkDevices is the most devices a public link shows.
const maxLinkDevices = 200

// withLink admits a visitor holding a public link. The handler sees a caller
// with no user and no roles whose only access is the link's grant, so the
// usual checks apply.
func (s *Server) withLink(h func(http.ResponseWriter, *http.Request, *caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		g, err := s.db.GrantByLink(r.Context(), r.PathValue("token"))
		if errors.Is(err, store.ErrNotFound) || (err == nil && !g.Live(s.now())) {
			writeError(w, http.StatusNotFound, "this link does not work any more; ask for a new one")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		c := &caller{link: &g}
		if g.ResourceID != "" {
			d, err := s.db.GetDashboard(r.Context(), g.ResourceID)
			if err == nil {
				c.board, err = s.linkBoard(r.Context(), g, d)
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) { // not found: the link is for a device
				s.fail(w, r, err)
				return
			}
		}
		h(w, r, c)
	}
}

// sharedLink shows what a public link shares: device names and the latest
// values the grant covers. Labels and IDs of the owner stay private.
func (s *Server) sharedLink(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx, g := r.Context(), c.link
	ws, err := s.db.GetWorkspace(ctx, g.OwnerWorkspace)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if c.board != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"workspace": ws.Name, "expiresAt": g.ExpiresAt, "truncated": c.board.truncated,
			"dashboard": map[string]any{"name": c.board.name, "spec": c.board.spec}, "devices": c.board.devices,
			"map": map[string]string{"tiles": s.opts.MapTiles, "attribution": s.opts.MapAttribution},
		})
		return
	}
	var devices []model.Resource
	if g.ResourceID != "" {
		var d model.Resource
		if d, err = s.db.GetResource(ctx, g.ResourceID); err == nil && d.Kind == model.KindDevice {
			devices = append(devices, d)
		}
	} else if g.Selector != nil {
		devices, err = s.db.ListDevices(ctx, store.DeviceFilter{Workspaces: []string{g.OwnerWorkspace}, Labels: g.Selector.Labels, Max: maxListed})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		ID      string                 `json:"id"`
		Name    string                 `json:"name"`
		Streams map[string]store.Point `json:"streams"`
	}
	out, truncated := []item{}, false
	gate := &streamGate{s: s, c: c, grants: map[string][]access.Grant{}}
	for _, d := range devices {
		if !g.Covers(d) {
			continue
		}
		if len(out) == maxLinkDevices {
			truncated = true
			break
		}
		all, err := s.db.Latest(ctx, d.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		it := item{ID: d.ID, Name: d.Name, Streams: map[string]store.Point{}}
		for stream, p := range all {
			ok, err := gate.allowed(ctx, d, stream, p.TS)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if ok {
				it.Streams[stream] = p
			}
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": ws.Name, "expiresAt": g.ExpiresAt, "items": out, "truncated": truncated,
	})
}
