package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

var labelKeyRe = ingest.ValidStream // same character rules as stream names

func validLabels(l map[string]string) string { return ingest.CheckLabels(l) }

// parseLabelQuery reads ?label=key=value parameters.
func parseLabelQuery(r *http.Request) (map[string]string, bool) {
	out := map[string]string{}
	for _, l := range r.URL.Query()["label"] {
		k, v, ok := strings.Cut(l, "=")
		if !ok || k == "" {
			return nil, false
		}
		out[k] = v
	}
	return out, true
}

type deviceView struct {
	model.Resource
	Access     string            `json:"access"` // "owner" or "shared"
	GrantID    string            `json:"grantId,omitempty"`
	DeviceType *model.DeviceType `json:"deviceType,omitempty"`
	CanCommand *bool             `json:"canCommand,omitempty"` // for one device: whether the caller may send commands to it
	*store.Activity
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		WorkspaceID  string            `json:"workspaceId"`
		Name         string            `json:"name"`
		Labels       map[string]string `json:"labels"`
		DeviceTypeID *string           `json:"deviceTypeId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.DeviceTypeID != nil && *in.DeviceTypeID == "" {
		in.DeviceTypeID = nil
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return
	}
	if msg := validLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !c.can(in.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	if in.DeviceTypeID != nil {
		if msg, err := s.typeUsableBy(r, c, *in.DeviceTypeID, in.WorkspaceID); err != nil {
			s.fail(w, r, err)
			return
		} else if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	if !s.checkCapacity(w, r, in.WorkspaceID, string(model.KindDevice), 1) {
		return
	}
	d, token, err := s.db.CreateDevice(r.Context(), model.Resource{OwnerWorkspace: in.WorkspaceID, Name: in.Name, Labels: in.Labels, DeviceTypeID: in.DeviceTypeID})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a device with that name already exists in this workspace")
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusBadRequest, "workspace not found")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "device.create", "device:"+d.ID, nil, nil)
	writeJSON(w, http.StatusCreated, map[string]any{"device": d, "token": token})
}

// listDevices returns devices the caller owns (through workspace membership)
// plus devices shared with them through grants. ?activity=true adds when each
// owned device last sent data and its open alarms; shared devices leave these
// out, because a grant may cover only some streams.
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	labels, ok := parseLabelQuery(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "label filters look like label=key=value")
		return
	}
	onlyWS := r.URL.Query().Get("workspace")
	devices, sharedBy, err := s.visible(ctx, c, model.KindDevice, labels, onlyWS)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	activity := map[string]store.Activity{}
	if r.URL.Query().Get("activity") == "true" {
		ids := []string{}
		for _, d := range devices {
			if c.visibleWorkspace(d.OwnerWorkspace) {
				ids = append(ids, d.ID)
			}
		}
		if activity, err = s.db.ActivityOf(ctx, ids); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	out := []deviceView{}
	for _, d := range devices {
		v := deviceView{Resource: d, Access: "owner"}
		if !c.visibleWorkspace(d.OwnerWorkspace) {
			v.Access, v.GrantID = "shared", sharedBy[d.ID]
		} else if a, ok := activity[d.ID]; ok {
			v.Activity = &a
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// visibleWorkspaces lists the workspaces the caller sees (one, if onlyWS is set).
func (s *Server) visibleWorkspaces(ctx context.Context, c *caller, onlyWS string) ([]string, error) {
	all, err := s.db.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, ws := range all {
		if c.visibleWorkspace(ws.ID) && (onlyWS == "" || onlyWS == ws.ID) {
			out = append(out, ws.ID)
		}
	}
	return out, nil
}

// sharedWith maps resources of a kind shared with the caller to the grant
// that shares them. Selector grants are resolved against current labels.
func (s *Server) sharedWith(ctx context.Context, c *caller, onlyWS string, kind model.Kind) (map[string]string, error) {
	out := map[string]string{}
	if c.user.IsAdmin {
		return out, nil
	}
	grants, err := s.grantsFor(ctx, c, onlyWS)
	if err != nil {
		return nil, err
	}
	return out, s.granted(ctx, grants, kind, out)
}

// granted adds the resources of a kind that grants cover to out.
func (s *Server) granted(ctx context.Context, grants []access.Grant, kind model.Kind, out map[string]string) error {
	for _, g := range grants {
		if g.ResourceID != "" {
			out[g.ResourceID] = g.ID // other kinds are dropped by the kind filter of the caller's query
			continue
		}
		if g.Selector == nil || (g.Selector.Kind != "" && g.Selector.Kind != kind) {
			continue
		}
		var matches []model.Resource
		var err error
		switch kind {
		case model.KindDevice, model.KindAsset:
			matches, err = s.db.ListDevices(ctx, store.DeviceFilter{Kind: kind, Workspaces: []string{g.OwnerWorkspace}, Labels: g.Selector.Labels, Max: maxListed})
		case model.KindDashboard:
			var ds []model.Dashboard
			ds, err = s.db.ListDashboards(ctx, []string{g.OwnerWorkspace}, nil)
			for _, d := range ds {
				matches = append(matches, d.Resource)
			}
		case model.KindSystem:
			var ys []model.System
			ys, err = s.db.Systems(ctx, []string{g.OwnerWorkspace})
			for _, y := range ys {
				matches = append(matches, y.Resource)
			}
		case model.KindWorkZone:
			var zs []model.WorkZone
			zs, err = s.db.WorkZones(ctx, []string{g.OwnerWorkspace}, nil)
			for _, z := range zs {
				matches = append(matches, z.Resource)
			}
		}
		if err != nil {
			return err
		}
		for _, m := range matches {
			if g.Selector.Matches(m) {
				out[m.ID] = g.ID
			}
		}
	}
	return nil
}

// visible lists the devices or assets the caller owns through workspaces or
// that are shared with them, filtered by labels and, if there are any, IDs.
func (s *Server) visible(ctx context.Context, c *caller, kind model.Kind, labels map[string]string, onlyWS string, only ...string) ([]model.Resource, map[string]string, error) {
	wss, err := s.visibleWorkspaces(ctx, c, onlyWS)
	if err != nil {
		return nil, nil, err
	}
	sharedBy, err := s.sharedWith(ctx, c, onlyWS, kind)
	if err != nil {
		return nil, nil, err
	}
	f := store.DeviceFilter{Kind: kind, Labels: labels, Workspaces: wss, Only: only, Max: maxListed}
	for id := range sharedBy {
		f.IDs = append(f.IDs, id)
	}
	devices, err := s.db.ListDevices(ctx, f)
	return devices, sharedBy, err
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	v := deviceView{Resource: d, Access: "owner"}
	if dec.Reason == "grant" {
		v.Access, v.GrantID = "shared", dec.GrantID
	} else {
		activity, err := s.db.ActivityOf(r.Context(), []string{d.ID})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if a, ok := activity[d.ID]; ok {
			v.Activity = &a
		}
	}
	if d.DeviceTypeID != nil {
		t, err := s.db.GetDeviceType(r.Context(), *d.DeviceTypeID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		v.DeviceType = &t
	}
	may, err := s.decide(r.Context(), c, d, access.PermCommand, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v.CanCommand = &may.Allowed
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) updateDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	var in struct {
		Name         *string            `json:"name"`
		Labels       *map[string]string `json:"labels"`
		DeviceTypeID *string            `json:"deviceTypeId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.DeviceTypeID != nil {
		if *in.DeviceTypeID == "" {
			d.DeviceTypeID = nil
		} else if msg, err := s.typeUsableBy(r, c, *in.DeviceTypeID, d.OwnerWorkspace); err != nil {
			s.fail(w, r, err)
			return
		} else if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		} else {
			d.DeviceTypeID = in.DeviceTypeID
		}
	}
	if in.Name != nil {
		d.Name = strings.TrimSpace(*in.Name)
		if d.Name == "" || len(d.Name) > 200 {
			writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
			return
		}
	}
	if in.Labels != nil {
		if msg := validLabels(*in.Labels); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		d.Labels = *in.Labels
	}
	d, err := s.db.UpdateResource(r.Context(), d)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "that name is already in use in this workspace")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, string(d.Kind)+".update", string(d.Kind)+":"+d.ID, nil, nil)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	if err := s.db.DeleteResource(r.Context(), d.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, string(d.Kind)+".delete", string(d.Kind)+":"+d.ID, nil, map[string]any{"name": d.Name})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateDeviceToken(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermManage, "")
	if !ok {
		return
	}
	if s.readOnly(w, r, d) {
		return
	}
	token, err := s.db.RotateDeviceToken(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "device.token_rotate", "device:"+d.ID, nil, nil)
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

// latest returns the last value of each stream the caller may read.
func (s *Server) latest(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return
	}
	all, err := s.db.Latest(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]store.Point{}
	for stream, p := range all {
		dec, err := s.decide(r.Context(), c, d, access.PermReadData, stream)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if dec.Allowed && !p.TS.Before(dec.DataFrom) {
			out[stream] = p
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"streams": out})
}

// points returns one stream's history, clamped to what the caller's grant allows.
func (s *Server) points(w http.ResponseWriter, r *http.Request, c *caller) {
	stream := r.PathValue("stream")
	if !ingest.ValidStream(stream) {
		writeError(w, http.StatusBadRequest, "invalid stream name")
		return
	}
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, stream)
	if !ok {
		return
	}
	q := r.URL.Query()
	to, from := s.now(), s.now().Add(-24*time.Hour)
	var err error
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "from must be RFC 3339")
			return
		}
	}
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "to must be RFC 3339")
			return
		}
	}
	limit := 1000
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 10000 {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 10000")
			return
		}
	}
	clamped := false
	if from.Before(dec.DataFrom) {
		from, clamped = dec.DataFrom, true
	}
	if q.Has("states") {
		s.states(w, r, c, d, dec, stream, from, to, clamped)
		return
	}
	if v := q.Get("bucket"); v != "" {
		every, err := time.ParseDuration(v)
		fn := q.Get("fn")
		if fn == "" {
			fn = "avg"
		}
		if _, ok := store.BucketFns[fn]; err != nil || !ok || every < time.Second || to.Sub(from)/every > 10000 {
			writeError(w, http.StatusBadRequest, "bucket is a duration of at least 1s and at most 10000 buckets; fn is avg, min, max, sum, count or last")
			return
		}
		loc := time.UTC
		if tz := q.Get("tz"); tz != "" {
			if loc, err = model.LoadTimezone(tz); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		bs, lost, err := s.db.MarkedBuckets(r.Context(), d.ID, stream, from, to, every, fn, loc)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if dec.Reason == "grant" && c.link == nil { // anonymous visits would flood the log
			gid := dec.GrantID
			s.audit(r, c, d.OwnerWorkspace, "data.read", "device:"+d.ID, &gid, map[string]any{"stream": stream, "buckets": len(bs)})
		}
		if bs == nil {
			bs = []store.Bucket{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"stream": stream, "from": from, "to": to, "clamped": clamped, "bucket": v, "fn": fn, "buckets": bs, "lost": nonNil(lost)})
		return
	}
	pts, err := s.db.Points(r.Context(), d.ID, stream, from, to, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if dec.Reason == "grant" && c.link == nil {
		gid := dec.GrantID
		s.audit(r, c, d.OwnerWorkspace, "data.read", "device:"+d.ID, &gid, map[string]any{"stream": stream, "points": len(pts)})
	}
	if pts == nil {
		pts = []store.Point{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stream": stream, "from": from, "to": to, "clamped": clamped, "points": pts})
}

// states answers how long a stream was in each category. The categories are
// rules like [{"op": ">=", "value": 17.2}], or each value when there are none.
func (s *Server) states(w http.ResponseWriter, r *http.Request, c *caller, d model.Resource, dec access.Decision, stream string, from, to time.Time, clamped bool) {
	q := r.URL.Query()
	ask := store.StatesQuery{From: from, To: to, Since: dec.DataFrom, Loc: time.UTC}
	if now := s.now(); ask.To.After(now) {
		ask.To = now
	}
	if v := q.Get("states"); v != "" {
		err := json.Unmarshal([]byte(v), &ask.Rules)
		if err == nil {
			err = store.CheckStateRules(ask.Rules)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "states is a list of rules, such as [{\"op\": \">=\", \"value\": 10}]: "+err.Error())
			return
		}
	}
	var err error
	if v := q.Get("bucket"); v != "" {
		if ask.Every, err = time.ParseDuration(v); err != nil || ask.Every < time.Second || to.Sub(from)/ask.Every > 10000 {
			writeError(w, http.StatusBadRequest, "bucket is a duration of at least 1s and at most 10000 buckets")
			return
		}
	}
	if v := q.Get("hold"); v != "" {
		if ask.Hold, err = time.ParseDuration(v); err != nil || ask.Hold <= 0 {
			writeError(w, http.StatusBadRequest, "hold is a duration such as 15m")
			return
		}
	}
	if tz := q.Get("tz"); tz != "" {
		if ask.Loc, err = model.LoadTimezone(tz); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	list, err := s.db.States(r.Context(), d.ID, stream, ask)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if dec.Reason == "grant" && c.link == nil {
		gid := dec.GrantID
		s.audit(r, c, d.OwnerWorkspace, "data.read", "device:"+d.ID, &gid, map[string]any{"stream": stream, "states": len(list)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"stream": stream, "from": from, "to": ask.To, "clamped": clamped, "states": nonNil(list)})
}

// ingestHTTP accepts samples from a device authenticated by its token.
func (s *Server) ingestHTTP(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Device ")
	if !ok || token == "" {
		writeError(w, http.StatusUnauthorized, "missing device token (Authorization: Device <token>)")
		return
	}
	d, err := s.db.SignedInDevice(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid device token")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingest.MaxBatch))
	if err != nil {
		s.db.Refused(d.ID, "payload too large or unreadable")
		writeError(w, http.StatusRequestEntityTooLarge, "payload too large or unreadable")
		return
	}
	samples, err := ingest.ParseMany(body, s.now())
	if err != nil {
		s.db.Refused(d.ID, err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var invalid *store.InvalidError
	var quota *store.QuotaError
	if err := s.db.IngestMany(r.Context(), d, samples); errors.As(err, &invalid) {
		writeError(w, http.StatusBadRequest, invalid.Msg)
		return
	} else if errors.As(err, &quota) {
		writeError(w, http.StatusTooManyRequests, quota.Msg)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !strings.Contains(token, "~") { // not through an edge node of the app
		s.db.CameBy(r.Context(), d.ID, store.ViaHTTP)
	}
	n := 0
	for _, sm := range samples {
		n += len(sm.Values)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": n, "samples": len(samples)})
}

// listAssets returns the assets of the caller's workspaces and those shared
// with them.
func (s *Server) listAssets(w http.ResponseWriter, r *http.Request, c *caller) {
	labels, ok := parseLabelQuery(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "label filters look like label=key=value")
		return
	}
	assets, sharedBy, err := s.visible(r.Context(), c, model.KindAsset, labels, r.URL.Query().Get("workspace"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []deviceView{}
	for _, a := range assets {
		v := deviceView{Resource: a, Access: "owner"}
		if !c.visibleWorkspace(a.OwnerWorkspace) {
			v.Access, v.GrantID = "shared", sharedBy[a.ID]
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// createAsset adds a site, room or other non-device resource, often used as
// the target of group aggregations.
func (s *Server) createAsset(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		WorkspaceID string            `json:"workspaceId"`
		Name        string            `json:"name"`
		Labels      map[string]string `json:"labels"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return
	}
	if msg := validLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !c.can(in.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	a, err := s.db.CreateAsset(r.Context(), model.Resource{OwnerWorkspace: in.WorkspaceID, Name: in.Name, Labels: in.Labels})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "an asset with that name already exists in this workspace")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusBadRequest, "workspace not found")
	case err != nil:
		s.fail(w, r, err)
	default:
		s.audit(r, c, a.OwnerWorkspace, "asset.create", "asset:"+a.ID, nil, nil)
		writeJSON(w, http.StatusCreated, a)
	}
}
