package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

type deviceTypeInput struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Spec        model.DeviceTypeSpec `json:"spec"`
}

func (in *deviceTypeInput) check() string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 || len(in.Description) > 2000 {
		return "name is required (max 200 characters), description max 2000"
	}
	if err := in.Spec.Validate(); err != nil {
		return err.Error()
	}
	if err := checkProfile(in.Spec.Connection); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) listDeviceTypes(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	// Types from parent workspaces can be used here too, so list them.
	ts, err := s.db.DeviceTypes(r.Context(), c.chain(id)...)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(ts)})
}

func (s *Server) createDeviceType(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in deviceTypeInput
	if !decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	t, err := s.db.CreateDeviceType(r.Context(), model.DeviceType{WorkspaceID: id, Name: in.Name, Description: in.Description, Spec: in.Spec})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a device type with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "device_type.create", "device_type:"+t.ID, nil, nil)
	writeJSON(w, http.StatusCreated, t)
}

// loadDeviceType fetches a type the caller can see (or edit, with minRole).
func (s *Server) loadDeviceType(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (model.DeviceType, bool) {
	t, err := s.db.GetDeviceType(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(t.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "device type not found")
		return t, false
	} else if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if !c.can(t.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return t, false
	}
	return t, true
}

func (s *Server) getDeviceType(w http.ResponseWriter, r *http.Request, c *caller) {
	if t, ok := s.loadDeviceType(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, t)
	}
}

func (s *Server) updateDeviceType(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadDeviceType(w, r, c, "editor")
	if !ok {
		return
	}
	var in deviceTypeInput
	if !decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	old := t.Spec.Connection
	if !sameJSON(edgeOf(old), edgeOf(in.Spec.Connection)) && !c.can(t.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace to change how an edge node reads devices of this type")
		return
	}
	t.Name, t.Description, t.Spec = in.Name, in.Description, in.Spec
	t, err := s.db.UpdateDeviceType(r.Context(), t)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a device type with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, t.WorkspaceID, "device_type.update", "device_type:"+t.ID, nil, nil)
	out := struct {
		model.DeviceType
		Applied *profileResult `json:"applied,omitempty"`
	}{DeviceType: t}
	if !sameJSON(old, t.Spec.Connection) {
		res, err := s.applyProfile(r, c, t, old, nil)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Applied = &res
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteDeviceType(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadDeviceType(w, r, c, "editor")
	if !ok {
		return
	}
	err := s.db.DeleteDeviceType(r.Context(), t.ID)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "devices still use this type")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, t.WorkspaceID, "device_type.delete", "device_type:"+t.ID, nil, map[string]any{"name": t.Name})
	w.WriteHeader(http.StatusNoContent)
}

// typeUsableBy checks that a device type belongs to the device's workspace
// or one of its ancestors, so an installer's types serve its client sites.
func (s *Server) typeUsableBy(r *http.Request, c *caller, typeID, ownerWS string) (string, error) {
	t, err := s.db.GetDeviceType(r.Context(), typeID)
	if errors.Is(err, store.ErrNotFound) {
		return "device type not found", nil
	} else if err != nil {
		return "", err
	}
	if !slices.Contains(c.chain(ownerWS), t.WorkspaceID) {
		return "the device type must belong to the device's workspace or a parent of it", nil
	}
	return "", nil
}
