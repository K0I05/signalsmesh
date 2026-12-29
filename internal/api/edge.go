package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Edge nodes whose devices are set up in the app. All of it is for admins of
// the workspace: these settings decide what a computer inside the network of
// some plant or road connects to, and what may be written there.

const (
	secretMask  = "********" // stands for a password that is set
	maxEdgeSpec = 512 << 10
	maxEdgeSays = 4 << 20 // from an edge node
)

func (s *Server) edgeRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/workspaces/{id}/edge-nodes", s.listEdgeNodes)
	auth("POST /api/v1/workspaces/{id}/edge-nodes", s.createEdgeNode)
	auth("GET /api/v1/edge-nodes/{id}", s.getEdgeNode)
	auth("POST /api/v1/edge-nodes/{id}/devices", s.addEdgeDevice)
	auth("PUT /api/v1/edge-nodes/{id}/devices/{device}", s.updateEdgeDevice)
	auth("DELETE /api/v1/edge-nodes/{id}/devices/{device}", s.deleteEdgeDevice)
	auth("POST /api/v1/edge-nodes/{id}/jobs", s.createEdgeJob)
	auth("GET /api/v1/edge-nodes/{id}/jobs/{job}", s.getEdgeJob)
	auth("GET /api/v1/devices/{id}/edge", s.deviceEdge)
}

func (s *Server) listEdgeNodes(w http.ResponseWriter, r *http.Request, c *caller) {
	scope, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	if !c.can(r.PathValue("id"), "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	list, err := s.db.EdgeNodes(r.Context(), scope)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

// createEdgeNode makes an edge node, or takes a device that an edge node has
// used for itself so far.
func (s *Server) createEdgeNode(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ctx := r.PathValue("id"), r.Context()
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in struct {
		Name     string `json:"name"`
		DeviceID string `json:"deviceId"`
	}
	if !decode(w, r, &in) {
		return
	}
	out := map[string]any{"server": s.publicURL(r)}
	id := in.DeviceID
	if id != "" {
		if _, ok := s.deviceForEdge(w, r, c, []string{ws}, id); !ok {
			return
		}
		if _, err := s.db.GetEdgeDevice(ctx, id); err == nil {
			writeError(w, http.StatusConflict, "an edge node reads that device, so it can't be one itself")
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	} else if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return
	} else if !s.checkCapacity(w, r, ws, string(model.KindDevice), 1) {
		return
	}
	err := s.db.InTx(ctx, func(tx *store.Store) error {
		if id == "" {
			d, token, err := tx.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws, Name: in.Name, Labels: map[string]string{"kind": "edge-node"}})
			if err != nil {
				return err
			}
			id, out["token"] = d.ID, token
		}
		return tx.AddEdgeNode(ctx, id)
	})
	if errors.Is(err, store.ErrConflict) {
		msg := "a device with that name already exists in this workspace"
		if in.DeviceID != "" {
			msg = "that is an edge node already"
		}
		writeError(w, http.StatusConflict, msg)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "edge.create", "device:"+id, nil, nil)
	n, err := s.db.GetEdgeNode(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out["node"] = n
	writeJSON(w, http.StatusCreated, out)
}

// loadEdgeNode returns the edge node in the path to an admin.
func (s *Server) loadEdgeNode(w http.ResponseWriter, r *http.Request, c *caller) (store.EdgeNode, bool) {
	n, err := s.db.GetEdgeNode(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || err == nil && !c.visibleWorkspace(n.WorkspaceID) {
		writeError(w, http.StatusNotFound, "edge node not found")
		return n, false
	} else if err != nil {
		s.fail(w, r, err)
		return n, false
	}
	if !c.can(n.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return n, false
	}
	return n, true
}

func (s *Server) getEdgeNode(w http.ResponseWriter, r *http.Request, c *caller) {
	n, ok := s.loadEdgeNode(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.EdgeDevices(r.Context(), n.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	file, err := s.db.EdgeFile(r.Context(), n.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	taken := map[string]bool{}
	for _, x := range list {
		taken[x.FileKey] = true
	}
	shown := []fileDevice{}
	for _, f := range file {
		if !taken[f.Key] {
			shown = append(shown, s.fileDevice(c, n, f))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": n, "items": nonNil(list), "file": shown, "secrets": s.opts.Sealer.Enabled(), "server": s.publicURL(r)})
}

// fileDevice is a device of the configuration file of an edge node, for its
// admins.
type fileDevice struct {
	store.EdgeFileDevice
	Key         string `json:"key,omitempty"` // left out
	DeviceID    string `json:"deviceId,omitempty"`
	DeviceName  string `json:"deviceName,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	CanTake     bool   `json:"canTake"`
}

func (s *Server) fileDevice(c *caller, n store.EdgeNode, f store.EdgeFileDevice) fileDevice {
	out := fileDevice{EdgeFileDevice: f}
	if d := f.Device; d != nil && c.visibleWorkspace(d.OwnerWorkspace) {
		out.DeviceID, out.DeviceName, out.WorkspaceID = d.ID, d.Name, d.OwnerWorkspace
	}
	switch {
	case out.Reason != "" || len(f.Rules) > 0:
	case out.DeviceID == "":
		out.Reason = "its token is not that of a device you can see"
	case out.DeviceID == n.ID:
		out.Reason = "its token is that of the edge node itself"
	case !c.can(out.WorkspaceID, "admin"):
		out.Reason = "you need the admin role on the workspace of the device"
	default:
		out.CanTake = true
	}
	return out
}

// takeable finds the device of the file that a person wants to take over.
func (s *Server) takeable(w http.ResponseWriter, r *http.Request, c *caller, n store.EdgeNode, id string) (store.EdgeFileDevice, bool) {
	file, err := s.db.EdgeFile(r.Context(), n.ID)
	if err != nil {
		s.fail(w, r, err)
		return store.EdgeFileDevice{}, false
	}
	for _, f := range file {
		if f.Device == nil || f.Device.ID != id {
			continue
		}
		if x := s.fileDevice(c, n, f); x.CanTake {
			return f, true
		} else if x.DeviceID != "" {
			why := x.Reason
			if why == "" {
				why = "the rule " + f.Rules[0] + " in the file uses it"
			}
			writeError(w, http.StatusConflict, "this device can only be changed in the configuration file: "+why)
			return f, false
		}
	}
	writeError(w, http.StatusBadRequest, "the configuration file of this edge node does not have that device")
	return store.EdgeFileDevice{}, false
}

// inFile finds what the file has for a device that was taken over from it.
// It is nil if there is nothing any more.
func (s *Server) inFile(r *http.Request, node, key string) (*edge.FileDevice, error) {
	if key == "" {
		return nil, nil
	}
	file, err := s.db.EdgeFile(r.Context(), node)
	for _, f := range file {
		if f.Key == key {
			return &edge.FileDevice{Section: f.Section, Name: f.Name, Spec: f.Spec}, err
		}
	}
	return nil, err
}

// deviceForEdge returns a device that an edge node may be given: one that the
// caller is an admin of, in one of the workspaces if any are given, and not a
// public station.
func (s *Server) deviceForEdge(w http.ResponseWriter, r *http.Request, c *caller, within []string, id string) (model.Resource, bool) {
	d, err := s.db.GetResource(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || err == nil && (d.Kind != model.KindDevice || !c.visibleWorkspace(d.OwnerWorkspace)) {
		writeError(w, http.StatusBadRequest, "device not found")
		return d, false
	} else if err != nil {
		s.fail(w, r, err)
		return d, false
	}
	if !c.can(d.OwnerWorkspace, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on the workspace of the device")
		return d, false
	}
	if within != nil && !slices.Contains(within, d.OwnerWorkspace) {
		writeError(w, http.StatusBadRequest, "the device must be in the workspace of the edge node or in one inside it")
		return d, false
	}
	return d, !s.readOnly(w, r, d)
}

type edgeDeviceIn struct {
	Section string          `json:"section"`
	Spec    json.RawMessage `json:"spec"`
	Enabled *bool           `json:"enabled"`

	// For a new one: a device that is there already, or what to make.
	DeviceID     string            `json:"deviceId"`
	WorkspaceID  string            `json:"workspaceId"`
	Name         string            `json:"name"`
	Labels       map[string]string `json:"labels"`
	DeviceTypeID string            `json:"deviceTypeId"`
	// FromFile takes over a device that the edge node reads as its file says.
	FromFile bool `json:"fromFile"`
}

func (s *Server) addEdgeDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	n, ok := s.loadEdgeNode(w, r, c)
	if !ok {
		return
	}
	var in edgeDeviceIn
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	within, err := s.db.Descendants(ctx, n.WorkspaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = n.WorkspaceID
	}
	if in.FromFile {
		// The edge node has the token of the device already, so it may be in
		// any workspace that the caller is an admin of.
		within = nil
	}
	x := store.EdgeDevice{ID: in.DeviceID, NodeID: n.ID, Section: in.Section, Name: strings.TrimSpace(in.Name), Enabled: in.Enabled == nil || *in.Enabled, UpdatedBy: c.user.Email}
	if x.ID != "" {
		d, ok := s.deviceForEdge(w, r, c, within, x.ID)
		if !ok {
			return
		}
		if _, err := s.db.GetEdgeNode(ctx, d.ID); err == nil {
			writeError(w, http.StatusConflict, "that is an edge node itself")
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		x.Name = d.Name
		if in.FromFile {
			f, ok := s.takeable(w, r, c, n, d.ID)
			if !ok {
				return
			}
			x.FileKey = f.Key
		}
	} else {
		if in.FromFile {
			writeError(w, http.StatusBadRequest, "say which device to take over")
			return
		}
		if x.Name == "" || len(x.Name) > 200 {
			writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
			return
		}
		if msg := validLabels(in.Labels); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		if !slices.Contains(within, in.WorkspaceID) || !c.can(in.WorkspaceID, "admin") {
			writeError(w, http.StatusBadRequest, "choose the workspace of the edge node or one inside it")
			return
		}
		if in.DeviceTypeID != "" {
			if msg, err := s.typeUsableBy(r, c, in.DeviceTypeID, in.WorkspaceID); err != nil {
				s.fail(w, r, err)
				return
			} else if msg != "" {
				writeError(w, http.StatusBadRequest, msg)
				return
			}
		}
	}
	full, ok := s.edgeSpec(w, r, in.Section, in.Spec, x, false)
	if !ok {
		return
	}
	if x.ID == "" && !s.checkCapacity(w, r, in.WorkspaceID, string(model.KindDevice), 1) {
		return
	}
	made := x.ID == ""
	err = s.db.InTx(ctx, func(tx *store.Store) error {
		if made {
			d := model.Resource{OwnerWorkspace: in.WorkspaceID, Name: x.Name, Labels: in.Labels}
			if in.DeviceTypeID != "" {
				d.DeviceTypeID = &in.DeviceTypeID
			}
			d, _, err := tx.CreateDevice(ctx, d) // it needs no token of its own
			if err != nil {
				return err
			}
			x.ID = d.ID
		} else if _, err := tx.GetEdgeDevice(ctx, x.ID); err == nil {
			return errEdgeTaken
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		names, err := tx.EdgeDevices(ctx, n.ID)
		if err != nil {
			return err
		}
		x.Name = freeName(x.Name, names)
		if x.Spec, x.Sealed, err = s.sealEdge(full, "edge:"+x.ID); err != nil {
			return err
		}
		return tx.AddEdgeDevice(ctx, x)
	})
	switch {
	case errors.Is(err, errEdgeTaken):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, auth.ErrNoKey):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a device with that name already exists in this workspace")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	if made {
		s.audit(r, c, in.WorkspaceID, "device.create", "device:"+x.ID, nil, nil)
	}
	s.edgeSaved(w, r, c, n, x.ID, "edge.device_add", http.StatusCreated, full)
}

var errEdgeTaken = errors.New("an edge node reads that device already")

// freeName keeps names on an edge node apart: devices of two workspaces can
// have the same.
func freeName(name string, there []store.EdgeDevice) string {
	taken := map[string]bool{}
	for _, d := range there {
		taken[d.Name] = true
	}
	out := name
	for i := 2; taken[out]; i++ {
		out = fmt.Sprintf("%s %d", name, i)
	}
	return out
}

// edgeSaved writes down who changed what, and answers with it.
func (s *Server) edgeSaved(w http.ResponseWriter, r *http.Request, c *caller, n store.EdgeNode, id, action string, code int, full json.RawMessage) {
	x, err := s.db.GetEdgeDevice(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, action, "device:"+id, nil, map[string]any{"edgeNode": n.ID, "protocol": x.Section, "enabled": x.Enabled,
		"address": edge.Destinations(full), "writable": edge.Writable(x.Section, x.Name, full)})
	writeJSON(w, code, x)
}

func (s *Server) loadEdgeDevice(w http.ResponseWriter, r *http.Request, c *caller) (store.EdgeNode, store.EdgeDevice, bool) {
	n, ok := s.loadEdgeNode(w, r, c)
	if !ok {
		return n, store.EdgeDevice{}, false
	}
	x, err := s.db.GetEdgeDevice(r.Context(), r.PathValue("device"))
	if errors.Is(err, store.ErrNotFound) || err == nil && x.NodeID != n.ID {
		writeError(w, http.StatusNotFound, "this edge node does not read that device")
		return n, x, false
	} else if err != nil {
		s.fail(w, r, err)
		return n, x, false
	}
	return n, x, true
}

func (s *Server) updateEdgeDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	n, x, ok := s.loadEdgeDevice(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Section string          `json:"section"`
		Spec    json.RawMessage `json:"spec"`
		Enabled *bool           `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	full := x.Spec
	if in.Spec != nil { // without it, this only pauses or resumes
		if full, ok = s.edgeSpec(w, r, in.Section, in.Spec, x, true); !ok {
			return
		}
		var err error
		if x.Spec, x.Sealed, err = s.sealEdge(full, "edge:"+x.ID); errors.Is(err, auth.ErrNoKey) {
			writeError(w, http.StatusConflict, err.Error())
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		x.Section = in.Section
	}
	x.UpdatedBy = c.user.Email
	if in.Enabled != nil {
		x.Enabled = *in.Enabled
	}
	if err := s.db.UpdateEdgeDevice(r.Context(), x); err != nil {
		s.fail(w, r, err)
		return
	}
	s.edgeSaved(w, r, c, n, x.ID, "edge.device_update", http.StatusOK, full)
}

func (s *Server) deleteEdgeDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	n, x, ok := s.loadEdgeDevice(w, r, c)
	if !ok {
		return
	}
	if err := s.db.DeleteEdgeDevice(r.Context(), x.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "edge.device_remove", "device:"+x.ID, nil, map[string]any{"edgeNode": n.ID, "protocol": x.Section})
	w.WriteHeader(http.StatusNoContent)
}

// edgeSpec checks settings from a person and returns them with the passwords
// that were set before in place of the mask.
// x is the device they are for, and stored whether it has settings already.
func (s *Server) edgeSpec(w http.ResponseWriter, r *http.Request, section string, spec json.RawMessage, x store.EdgeDevice, stored bool) (json.RawMessage, bool) {
	bad := func(msg string) (json.RawMessage, bool) {
		writeError(w, http.StatusBadRequest, msg)
		return nil, false
	}
	if len(spec) > maxEdgeSpec {
		return bad("these settings are too long")
	}
	var had map[string]string
	if stored && x.Section == section {
		var err error
		if had, err = s.openEdge(x.Sealed, "edge:"+x.ID); err != nil {
			had = nil // they have to be typed again
		}
		// Passwords go to nobody but the one they were typed for.
		for _, d := range edge.Destinations(spec) {
			if !slices.Contains(edge.Destinations(x.Spec), d) {
				had = nil
			}
		}
	}
	missing := ""
	full, err := edge.EachSecret(spec, func(path, v string) string {
		if v != secretMask {
			return v
		}
		if _, ok := had[path]; !ok {
			missing = path
		}
		return had[path]
	})
	if err != nil {
		return bad(err.Error())
	}
	if missing != "" {
		return bad("type " + missing + " again: a stored password is only used for the address it was given for")
	}
	if err := edge.CheckDevice(section, x.Name, full); err != nil {
		return bad(err.Error())
	}
	file, err := s.inFile(r, x.NodeID, x.FileKey)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if err := edge.CheckInFile(section, full, file); err != nil {
		return bad(err.Error())
	}
	return full, true
}

// sealEdge takes the passwords out of settings and encrypts them.
func (s *Server) sealEdge(full json.RawMessage, aad string) (json.RawMessage, string, error) {
	found := map[string]string{}
	spec, err := edge.EachSecret(full, func(path, v string) string {
		if edge.IsReference(v) {
			return v // the name of a variable on the edge node, which is no secret
		}
		found[path] = v
		return secretMask
	})
	if err != nil || len(found) == 0 {
		return spec, "", err
	}
	b, err := json.Marshal(found)
	if err != nil {
		return nil, "", err
	}
	sealed, err := s.opts.Sealer.Seal(string(b), aad)
	return spec, sealed, err
}

func (s *Server) openEdge(sealed, aad string) (map[string]string, error) {
	if sealed == "" {
		return nil, nil
	}
	b, err := s.opts.Sealer.Open(sealed, aad)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	return out, json.Unmarshal([]byte(b), &out)
}

// wholeEdge puts the passwords back for the edge node.
func (s *Server) wholeEdge(spec json.RawMessage, sealed, aad string) (json.RawMessage, string) {
	had, err := s.openEdge(sealed, aad)
	if err != nil {
		return json.RawMessage("{}"), "The server can't read the stored passwords any more. Type them again."
	}
	full, err := edge.EachSecret(spec, func(path, v string) string {
		if v == secretMask {
			return had[path]
		}
		return v
	})
	if err != nil {
		return json.RawMessage("{}"), err.Error()
	}
	return full, ""
}

// ---- Tests and searches ----

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// createEdgeJob asks the edge node to try settings, which need not be saved
// yet, or to look for devices on its network.
func (s *Server) createEdgeJob(w http.ResponseWriter, r *http.Request, c *caller) {
	n, ok := s.loadEdgeNode(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Kind     string          `json:"kind"`
		Section  string          `json:"section"`
		Spec     json.RawMessage `json:"spec"`
		DeviceID string          `json:"deviceId"` // whose stored passwords the mask stands for
		FromFile bool            `json:"fromFile"` // that is still read as the file says
	}
	if !decode(w, r, &in) {
		return
	}
	j := store.EdgeJob{ID: newID(), NodeID: n.ID, Kind: in.Kind, Spec: json.RawMessage("{}")}
	switch in.Kind {
	case edge.JobFindBACnet, edge.JobFindONVIF:
	case edge.JobTest:
		x := store.EdgeDevice{NodeID: n.ID, Name: "test"}
		if in.FromFile {
			f, ok := s.takeable(w, r, c, n, in.DeviceID)
			if !ok {
				return
			}
			x.FileKey = f.Key
		} else if in.DeviceID != "" {
			var err error
			x, err = s.db.GetEdgeDevice(r.Context(), in.DeviceID)
			if errors.Is(err, store.ErrNotFound) || err == nil && x.NodeID != n.ID {
				writeError(w, http.StatusBadRequest, "this edge node does not read that device")
				return
			} else if err != nil {
				s.fail(w, r, err)
				return
			}
		}
		full, ok := s.edgeSpec(w, r, in.Section, in.Spec, x, x.ID != "")
		if !ok {
			return
		}
		var err error
		if j.Spec, j.Sealed, err = s.sealEdge(full, "edge-job:"+j.ID); errors.Is(err, auth.ErrNoKey) {
			writeError(w, http.StatusConflict, err.Error())
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		j.Section, j.FileKey = in.Section, x.FileKey
		s.audit(r, c, n.WorkspaceID, "edge.test", "device:"+n.ID, nil, map[string]any{"protocol": in.Section, "address": edge.Destinations(full)})
	default:
		writeError(w, http.StatusBadRequest, "kind must be test, find-bacnet or find-onvif")
		return
	}
	if waiting, err := s.db.EdgeJobs(r.Context(), n.ID); err != nil {
		s.fail(w, r, err)
		return
	} else if len(waiting) >= 10 {
		writeError(w, http.StatusTooManyRequests, "the edge node still has other tests to do; try again in a minute")
		return
	}
	if err := s.db.AddEdgeJob(r.Context(), &j); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, j)
}

func (s *Server) getEdgeJob(w http.ResponseWriter, r *http.Request, c *caller) {
	n, ok := s.loadEdgeNode(w, r, c)
	if !ok {
		return
	}
	j, err := s.db.GetEdgeJob(r.Context(), n.ID, r.PathValue("job"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "test not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j, "late": len(j.Result) == 0 && s.now().Sub(j.CreatedAt) > store.EdgeJobFor})
}

// deviceEdge says which edge node reads a device, and to admins how.
func (s *Server) deviceEdge(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "")
	if !ok {
		return
	}
	x, err := s.db.GetEdgeDevice(r.Context(), d.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	node, found := x.NodeID, err == nil
	var f store.EdgeFileDevice
	if !found {
		if _, err := s.db.GetEdgeNode(r.Context(), d.ID); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"device": nil, "isNode": true})
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		node, f, err = s.db.EdgeFileOf(r.Context(), d.ID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"device": nil, "isNode": false})
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	n, err := s.db.GetEdgeNode(r.Context(), node)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	admin := c.can(n.WorkspaceID, "admin")
	out := map[string]any{"device": nil, "nodeId": n.ID, "canEdit": admin, "isNode": false}
	// The edge node can be in a workspace that has nothing to do with this one.
	if c.visibleWorkspace(n.WorkspaceID) {
		out["nodeName"] = n.Name
	}
	if found {
		if !admin {
			x.Spec = nil
		}
		out["device"] = x
	} else {
		f.Device = &d
		file := s.fileDevice(c, n, f)
		if !admin {
			file.Spec, file.Reason, file.Rules, file.CanTake = nil, "", nil, false
		}
		out["file"] = file
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- The edge node's side ----

// edgeSync takes what an edge node says about itself, and gives it its setup
// if that differs from the one it has, and jobs.
func (s *Server) edgeSync(w http.ResponseWriter, r *http.Request, d model.Resource) {
	ctx := r.Context()
	// Fields that a newer edge node adds are no reason to refuse it.
	var in struct {
		Revision     string            `json:"revision"`
		Report       *edge.Report      `json:"report"`
		FileRevision string            `json:"fileRevision"`
		File         []edge.FileDevice `json:"file"` // null when it only says which it has
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEdgeSays))
	if err != nil || json.Unmarshal(body, &in) != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	n, err := s.db.GetEdgeNode(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this device is not an edge node: add it under Edge nodes in the app")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	var report json.RawMessage
	if in.Report != nil {
		if report, err = json.Marshal(in.Report); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.db.EdgeNodeSeen(ctx, n.ID, s.now(), withoutNUL(report)); err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{}
	switch {
	case in.File != nil:
		if msg, err := s.keepEdgeFile(ctx, n.ID, in.FileRevision, in.File); err != nil {
			s.fail(w, r, err)
			return
		} else if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	case in.FileRevision != "" && in.FileRevision != n.FileRev:
		out["wantFile"] = true
	}
	if in.Revision != n.Revision {
		list, err := s.db.EdgeDevices(ctx, n.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		setup := edge.Setup{Revision: n.Revision, Devices: []edge.SetupDevice{}, Taken: map[string]string{}}
		for _, x := range list {
			if x.FileKey != "" {
				setup.Taken[x.FileKey] = x.Name
			}
			if x.Enabled {
				spec, problem := s.wholeEdge(x.Spec, x.Sealed, "edge:"+x.ID)
				setup.Devices = append(setup.Devices, edge.SetupDevice{ID: x.ID, Section: x.Section, Name: x.Name, Spec: spec, Error: problem, File: x.FileKey})
			}
		}
		out["setup"] = setup
	}
	waiting, err := s.db.EdgeJobs(ctx, n.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jobs := []edge.Job{}
	for _, j := range waiting {
		spec, problem := s.wholeEdge(j.Spec, j.Sealed, "edge-job:"+j.ID)
		jobs = append(jobs, edge.Job{ID: j.ID, Kind: j.Kind, Section: j.Section, Spec: spec, Error: problem, File: j.FileKey})
	}
	out["jobs"] = jobs
	writeJSON(w, http.StatusOK, out)
}

// keepEdgeFile takes what an edge node says about its configuration file.
func (s *Server) keepEdgeFile(ctx context.Context, id, revision string, file []edge.FileDevice) (string, error) {
	if len(file) > 10000 || len(revision) > 100 {
		return "too many devices in the file", nil
	}
	keep := []store.EdgeFileDevice{}
	for _, f := range file {
		if !slices.Contains(edge.Sections, f.Section) {
			continue // of a newer edge node
		}
		// It leaves the passwords out itself; make sure of it.
		spec, err := edge.EachSecret(f.Spec, func(string, string) string { return edge.InFile })
		if err != nil {
			return f.Name + ": " + err.Error(), nil
		}
		keep = append(keep, store.EdgeFileDevice{Section: f.Section, Name: f.Name, Key: f.Key, Spec: spec, Reason: f.Reason, Rules: f.Rules})
	}
	b, err := json.Marshal(keep)
	if err != nil {
		return "", err
	}
	return "", s.db.SetEdgeFile(ctx, id, revision, withoutNUL(b))
}

// withoutNUL leaves out a character that Postgres does not take in JSON.
// Equipment can send it in a text.
func withoutNUL(b json.RawMessage) json.RawMessage {
	// Of \\u0000 the first two belong together.
	return json.RawMessage(strings.NewReplacer(`\\`, `\\`, `\u0000`, "").Replace(string(b)))
}

func (s *Server) edgeJobResult(w http.ResponseWriter, r *http.Request, d model.Resource) {
	var in edge.JobResult
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEdgeSays))
	if err != nil || json.Unmarshal(body, &in) != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	b, err := json.Marshal(in)
	if err == nil {
		err = s.db.EndEdgeJob(r.Context(), d.ID, r.PathValue("id"), withoutNUL(b))
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
