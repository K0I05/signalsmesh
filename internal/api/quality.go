package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) qualityRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/devices/{id}/quality", s.deviceQuality)
	auth("PUT /api/v1/devices/{id}/quality/limits", s.setQualityLimits)
	auth("PUT /api/v1/devices/{id}/quality/holds/{stream}", s.holdQuality)
	auth("DELETE /api/v1/devices/{id}/quality/holds/{stream}", s.endQualityHold)
}

// deviceQuality says how the readings of a device are doing. Whoever only
// has a share sees the streams it includes, and not what people wrote.
func (s *Server) deviceQuality(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return
	}
	ctx := r.Context()
	q, err := s.db.Quality(ctx, d.ID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		q.Calculation, q.Name, q.Spec, q.Changes, q.Problem = "", "", nil, nil, ""
		q.Reports, q.Expected, q.Every = 0, 0, 0
		allowed := []store.QualityStream{}
		for _, x := range q.Streams {
			dec, err := s.decide(ctx, c, d, access.PermReadData, x.Stream)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if dec.Allowed && !x.TS.Before(dec.DataFrom) {
				x.Limits = nil
				// These may count readings from before the share.
				x.Day, x.Week = nil, nil
				allowed = append(allowed, x)
			}
		}
		q.Streams = allowed
		q.Holds = slices.DeleteFunc(q.Holds, func(h store.QualityHold) bool {
			return !slices.ContainsFunc(allowed, func(x store.QualityStream) bool { return x.Stream == h.Stream })
		})
		for i := range q.Holds {
			q.Holds[i].Note, q.Holds[i].SetBy = "", ""
		}
	}
	q.Holds = nonNil(q.Holds)
	writeJSON(w, http.StatusOK, map[string]any{"quality": q, "canEdit": c.can(d.OwnerWorkspace, "editor")})
}

// setQualityLimits replaces the limits that a device has of its own.
func (s *Server) setQualityLimits(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Limits json.RawMessage `json:"limits"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.valid(w, r, s.db.SetQualityLimits(r.Context(), d.ID, in.Limits)) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "quality.limits", "device:"+d.ID, nil, map[string]any{"limits": in.Limits})
	w.WriteHeader(http.StatusNoContent)
}

// holdQuality trusts a stream or takes it out of use, whatever the checks
// say, until a time or until someone ends it.
func (s *Server) holdQuality(w http.ResponseWriter, r *http.Request, c *caller) {
	stream := r.PathValue("stream")
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, stream)
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	if !ingest.ValidStream(stream) || quality.Own(stream) {
		writeError(w, http.StatusBadRequest, "invalid stream name")
		return
	}
	var in struct {
		Mark  quality.Mark `json:"mark"`
		Note  string       `json:"note"`
		Since *time.Time   `json:"since"`
		Until *time.Time   `json:"until"`
	}
	in.Mark = -1
	if !decode(w, r, &in) {
		return
	}
	text, err := note("a note", in.Note, true)
	if !s.valid(w, r, err) {
		return
	}
	now := s.now().UTC()
	h := store.QualityHold{Stream: stream, Mark: in.Mark, Note: text, Since: now, Until: in.Until, SetBy: c.user.Email, SetAt: now}
	if in.Since != nil {
		h.Since = in.Since.UTC()
	}
	if err := h.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	q, err := s.db.Quality(r.Context(), d.ID, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if q.Calculation == "" {
		writeError(w, http.StatusConflict, "no quality checks apply to this device; add them under Calculations first")
		return
	}
	if err := s.db.HoldQuality(r.Context(), d.ID, h); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "quality.hold", "device:"+d.ID, nil, map[string]any{"stream": stream, "mark": h.Mark, "note": h.Note})
	writeJSON(w, http.StatusOK, h)
}

// endQualityHold lets the checks decide again, with ?undo=true also about the
// readings since it began.
func (s *Server) endQualityHold(w http.ResponseWriter, r *http.Request, c *caller) {
	stream := r.PathValue("stream")
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, stream)
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	err := s.db.EndQualityHold(r.Context(), d.ID, stream, r.URL.Query().Get("undo") == "true", c.user.Email, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "nobody decided about this stream")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "quality.release", "device:"+d.ID, nil, map[string]any{"stream": stream})
	w.WriteHeader(http.StatusNoContent)
}
