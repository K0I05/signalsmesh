package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/convert"
	"github.com/K0I05/signalsmesh/internal/hooks"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
)

// ---- Secrets ----

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	xs, err := s.db.Secrets(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if xs == nil {
		xs = []store.Secret{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": xs, "enabled": s.opts.Sealer.Enabled()})
}

func (s *Server) putSecret(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, name := r.PathValue("id"), r.PathValue("name")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if !secrets.NameRe.MatchString(name) {
		writeError(w, http.StatusBadRequest, "secret names start with a letter and use letters, digits, _ . - (max 63)")
		return
	}
	var in struct {
		Value string `json:"value"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Value == "" || len(in.Value) > 8192 {
		writeError(w, http.StatusBadRequest, "value is required (max 8 KiB)")
		return
	}
	err := s.vault.Put(r.Context(), ws, name, in.Value)
	if errors.Is(err, auth.ErrNoKey) {
		writeError(w, http.StatusConflict, err.Error())
		return
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "secret.put", "secret:"+name, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, name := r.PathValue("id"), r.PathValue("name")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if err := s.db.DeleteSecret(r.Context(), ws, name); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "secret.delete", "secret:"+name, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---- Integrations ----

type integrationIn struct {
	Name    string          `json:"name"`
	Spec    json.RawMessage `json:"spec"`
	Enabled *bool           `json:"enabled"`
}

func (in *integrationIn) check() (convert.Spec, string) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return convert.Spec{}, "name is required (max 200 characters)"
	}
	var sp convert.Spec
	dec := json.NewDecoder(strings.NewReader(string(in.Spec)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sp); err != nil {
		return sp, "spec: " + err.Error()
	}
	if _, err := sp.Resolved(); err != nil {
		return sp, "spec: " + err.Error()
	}
	return sp, ""
}

func (s *Server) hookURL(r *http.Request, token string) string {
	return s.publicURL(r) + "/api/v1/hooks/" + token
}

func (s *Server) listIntegrations(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "viewer") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	xs, err := s.db.Integrations(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if xs == nil {
		xs = []store.Integration{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": xs})
}

func (s *Server) createIntegration(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in integrationIn
	if !decode(w, r, &in) {
		return
	}
	sp, msg := in.check()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if msg, err := s.integrationTypeOK(r, c, sp, ws); err != nil {
		s.fail(w, r, err)
		return
	} else if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	x, token, err := s.db.CreateIntegration(r.Context(), store.Integration{WorkspaceID: ws, Name: in.Name, Spec: in.Spec, Enabled: enabled})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "an integration with that name already exists")
		return
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "integration.create", "integration:"+x.ID, nil, nil)
	out := map[string]any{"integration": x}
	if sp.Fetch == nil {
		out["url"] = s.hookURL(r, token)
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) integrationTypeOK(r *http.Request, c *caller, sp convert.Spec, ws string) (string, error) {
	if sp.DeviceType == "" {
		return "", nil
	}
	return s.typeUsableBy(r, c, sp.DeviceType, ws)
}

func (s *Server) loadIntegration(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Integration, bool) {
	x, err := s.db.GetIntegration(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.can(x.WorkspaceID, "viewer")) {
		writeError(w, http.StatusNotFound, "not found")
		return x, false
	} else if err != nil {
		s.fail(w, r, err)
		return x, false
	}
	if !c.can(x.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return x, false
	}
	return x, true
}

func (s *Server) getIntegration(w http.ResponseWriter, r *http.Request, c *caller) {
	if x, ok := s.loadIntegration(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, x)
	}
}

func (s *Server) updateIntegration(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadIntegration(w, r, c, "admin")
	if !ok {
		return
	}
	var in integrationIn
	if !decode(w, r, &in) {
		return
	}
	sp, msg := in.check()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if msg, err := s.integrationTypeOK(r, c, sp, x.WorkspaceID); err != nil {
		s.fail(w, r, err)
		return
	} else if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	x.Name, x.Spec = in.Name, in.Spec
	if in.Enabled != nil {
		x.Enabled = *in.Enabled
	}
	out, err := s.db.UpdateIntegration(r.Context(), x)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "an integration with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "integration.update", "integration:"+x.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteIntegration(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadIntegration(w, r, c, "admin")
	if !ok {
		return
	}
	if err := s.db.DeleteIntegration(r.Context(), x.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "integration.delete", "integration:"+x.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateIntegrationToken(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadIntegration(w, r, c, "admin")
	if !ok {
		return
	}
	token, err := s.db.RotateIntegrationToken(r.Context(), x.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "integration.rotate", "integration:"+x.ID, nil, nil)
	writeJSON(w, http.StatusOK, map[string]string{"url": s.hookURL(r, token)})
}

// testIntegration converts a sample body without storing anything, so
// people can check a converter against a real payload. Without a body, an
// integration that fetches its data does so now.
func (s *Server) testIntegration(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadIntegration(w, r, c, "editor")
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingest.MaxBatch))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "payload too large")
		return
	}
	var sp convert.Spec
	_ = json.Unmarshal(x.Spec, &sp)
	sp, _ = sp.Resolved()
	if sp.Fetch != nil && len(body) == 0 && s.eng != nil {
		if body, err = s.eng.Fetch(r.Context(), x.WorkspaceID, sp.Fetch); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	msgs, skipped, err := convert.Convert(sp, body, s.now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msgs == nil {
		msgs = []convert.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "skipped": skipped})
}

// hook receives a post for an integration, found by the secret in its URL.
func (s *Server) hook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, err := s.db.IntegrationByToken(ctx, r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown integration")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !x.Enabled {
		writeError(w, http.StatusServiceUnavailable, "integration is turned off")
		return
	}
	var sp convert.Spec
	if err := json.Unmarshal(x.Spec, &sp); err != nil {
		s.fail(w, r, err)
		return
	}
	if sp, err = sp.Resolved(); err != nil {
		s.hookFail(w, r, x, http.StatusInternalServerError, "converter: "+err.Error())
		return
	}
	if sp.Fetch != nil {
		writeError(w, http.StatusConflict, "this integration fetches its data itself and takes no posts")
		return
	}
	if sp.Verify != nil {
		want, err := s.vault.Get(ctx, x.WorkspaceID, sp.Verify.Secret)
		if err != nil {
			s.hookFail(w, r, x, http.StatusInternalServerError, "verify: "+err.Error())
			return
		}
		got := r.Header.Get(sp.Verify.Header)
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			writeError(w, http.StatusUnauthorized, "verification header missing or wrong")
			return
		}
	}
	if ev := r.URL.Query().Get("event"); len(sp.Events) > 0 && ev != "" && !slices.Contains(sp.Events, ev) {
		w.WriteHeader(http.StatusNoContent) // an event type this integration does not store
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingest.MaxBatch))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "payload too large")
		return
	}
	msgs, skipped, err := convert.Convert(sp, body, s.now())
	if err != nil {
		s.hookFail(w, r, x, http.StatusBadRequest, err.Error())
		return
	}
	if len(msgs) > ingest.MaxBatchSamples {
		s.hookFail(w, r, x, http.StatusRequestEntityTooLarge, "too many messages in one post")
		return
	}
	done, err := hooks.Deliver(ctx, s.db, x, sp, msgs, false)
	var unknown *hooks.DeviceError
	var invalid *store.InvalidError
	var quota *store.QuotaError
	switch {
	case errors.As(err, &unknown):
		s.hookFail(w, r, x, http.StatusUnprocessableEntity, unknown.Msg)
		return
	case errors.As(err, &invalid):
		s.hookFail(w, r, x, http.StatusBadRequest, invalid.Msg)
		return
	case errors.As(err, &quota):
		s.hookFail(w, r, x, http.StatusTooManyRequests, quota.Msg)
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	_ = s.db.IntegrationSeen(ctx, x.ID, len(msgs), "")
	writeJSON(w, http.StatusAccepted, map[string]any{"messages": len(msgs), "skipped": skipped, "accepted": done.Values})
}

func (s *Server) hookFail(w http.ResponseWriter, r *http.Request, x store.Integration, code int, msg string) {
	_ = s.db.IntegrationSeen(r.Context(), x.ID, 0, msg)
	writeError(w, code, msg)
}
