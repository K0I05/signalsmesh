package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/flood"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/parking"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/waste"
	"github.com/K0I05/signalsmesh/internal/winter"
)

// attrPerm is the permission needed to change a scope; client attributes
// belong to the device and cannot be written by users.
func attrPerm(scope string) (access.Permission, string) {
	switch scope {
	case store.ScopeServer:
		return access.PermManage, ""
	case store.ScopeShared:
		return access.PermWriteAttributes, ""
	case store.ScopeClient:
		return "", "client attributes are reported by the device"
	}
	return "", "scope is server, shared or client"
}

func attributeTarget(w http.ResponseWriter, res model.Resource) bool {
	if res.Kind != model.KindDevice && res.Kind != model.KindAsset {
		writeError(w, http.StatusBadRequest, "only devices and assets have attributes")
		return false
	}
	return true
}

func (s *Server) listAttributes(w http.ResponseWriter, r *http.Request, c *caller) {
	res, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok || !attributeTarget(w, res) {
		return
	}
	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != store.ScopeServer && scope != store.ScopeShared && scope != store.ScopeClient {
		writeError(w, http.StatusBadRequest, "scope is server, shared or client")
		return
	}
	scopes, err := s.gate(c).attributeScopes(r.Context(), res)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(scopes) == 0 {
		writeError(w, http.StatusForbidden, "this share is only for some streams, not for attributes")
		return
	}
	attrs, err := s.db.Attributes(r.Context(), res.ID, scope)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attrs = slices.DeleteFunc(attrs, func(a store.Attribute) bool { return !slices.Contains(scopes, a.Scope) })
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(attrs)})
}

// readableAttributes returns the attributes of a device that the caller may read.
func (s *Server) readableAttributes(ctx context.Context, c *caller, d model.Resource) ([]store.Attribute, error) {
	scopes, err := s.gate(c).attributeScopes(ctx, d)
	if err != nil || len(scopes) == 0 {
		return nil, err
	}
	attrs, err := s.db.Attributes(ctx, d.ID, "")
	return slices.DeleteFunc(attrs, func(a store.Attribute) bool { return !slices.Contains(scopes, a.Scope) }), err
}

func (s *Server) putAttributes(w http.ResponseWriter, r *http.Request, c *caller) {
	scope := r.PathValue("scope")
	perm, bad := attrPerm(scope)
	if bad != "" {
		writeError(w, http.StatusBadRequest, bad)
		return
	}
	res, dec, ok := s.loadResource(w, r, c, perm, "")
	if !ok || !attributeTarget(w, res) {
		return
	}
	if scope == store.ScopeShared && res.Kind != model.KindDevice {
		writeError(w, http.StatusBadRequest, "shared attributes are for devices")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, model.MaxAttributeBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "attributes are at most 256 KiB per write")
		return
	}
	values, err := model.ParseAttributes(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.saveAttributes(w, r, res.ID, scope, values) {
		return
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	s.audit(r, c, res.OwnerWorkspace, "attributes.set", string(res.Kind)+":"+res.ID, grantRef(dec), map[string]any{"scope": scope, "keys": keys})
	s.listAttributesAfterWrite(w, r, c, res, scope, keys)
}

func (s *Server) saveAttributes(w http.ResponseWriter, r *http.Request, id, scope string, values map[string]json.RawMessage) bool {
	if raw, ok := values[vehicle.SetupKey]; ok && scope == store.ScopeServer {
		if _, err := vehicle.ParseSetup(raw); err != nil {
			writeError(w, http.StatusBadRequest, "vehicle: "+err.Error())
			return false
		}
	}
	if raw, ok := values[winter.SetupKey]; ok && scope == store.ScopeServer {
		if _, err := winter.ParseSetup(raw); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return false
		}
	}
	if scope == store.ScopeServer {
		if raw, ok := values[building.SetupKey]; ok {
			if _, err := building.ParseSetup(raw); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return false
			}
		}
		if raw, ok := values[waste.SetupKey]; ok {
			if _, err := waste.ParseSetup(raw); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return false
			}
		}
		if raw, ok := values[parking.SetupKey]; ok {
			if _, err := parking.ParseSetup(raw); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return false
			}
		}
		if raw, ok := values[flood.SetupKey]; ok {
			if _, err := flood.ParseSetup(raw); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return false
			}
		}
		if raw, ok := values[farm.SetupKey]; ok {
			if _, err := farm.ParseSetup(raw); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return false
			}
		}
	}
	err := s.db.SetAttributes(r.Context(), id, scope, values)
	var inv *store.InvalidError
	if errors.As(err, &inv) {
		writeError(w, http.StatusBadRequest, inv.Msg)
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

// listAttributesAfterWrite answers with what was written and with whatever
// else the caller may read.
func (s *Server) listAttributesAfterWrite(w http.ResponseWriter, r *http.Request, c *caller, res model.Resource, scope string, keys []string) {
	scopes, err := s.gate(c).attributeScopes(r.Context(), res)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attrs, err := s.db.Attributes(r.Context(), res.ID, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attrs = slices.DeleteFunc(attrs, func(a store.Attribute) bool {
		return !slices.Contains(scopes, a.Scope) && !(a.Scope == scope && slices.Contains(keys, a.Key))
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(attrs)})
}

func (s *Server) deleteAttribute(w http.ResponseWriter, r *http.Request, c *caller) {
	scope := r.PathValue("scope")
	perm, bad := attrPerm(scope)
	if scope == store.ScopeClient {
		perm, bad = access.PermManage, "" // stale client values can be cleared by managers
	}
	if bad != "" {
		writeError(w, http.StatusBadRequest, bad)
		return
	}
	res, dec, ok := s.loadResource(w, r, c, perm, "")
	if !ok || !attributeTarget(w, res) {
		return
	}
	key := r.PathValue("key")
	if err := s.db.DeleteAttribute(r.Context(), res.ID, scope, key); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "attribute not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, res.OwnerWorkspace, "attributes.delete", string(res.Kind)+":"+res.ID, grantRef(dec), map[string]any{"scope": scope, "key": key})
	w.WriteHeader(http.StatusNoContent)
}

// deviceAttributes gives a device its shared and client attributes.
func (s *Server) deviceAttributes(w http.ResponseWriter, r *http.Request, d model.Resource) {
	shared, err := s.db.AttributeMap(r.Context(), d.ID, store.ScopeShared)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	client, err := s.db.AttributeMap(r.Context(), d.ID, store.ScopeClient)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shared": shared, "client": client})
}

// deviceReportAttributes stores client attributes reported by a device.
func (s *Server) deviceReportAttributes(w http.ResponseWriter, r *http.Request, d model.Resource) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, model.MaxAttributeBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "attributes are at most 256 KiB per write")
		return
	}
	values, err := model.ParseAttributes(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.saveAttributes(w, r, d.ID, store.ScopeClient, values) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// grantRef is the grant behind a decision, for the audit log.
func grantRef(d access.Decision) *string {
	if d.GrantID == "" {
		return nil
	}
	return &d.GrantID
}
