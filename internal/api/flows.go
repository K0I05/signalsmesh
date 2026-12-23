package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
)

type ruleInput struct {
	Name    string          `json:"name"`
	Spec    json.RawMessage `json:"spec"`
	Enabled *bool           `json:"enabled"`
}

func (in *ruleInput) enabled() bool { return in.Enabled == nil || *in.Enabled }

// checkFlow validates a flow body and returns the normalized spec JSON.
func (s *Server) checkFlow(w http.ResponseWriter, r *http.Request, ws string, in *ruleInput) (json.RawMessage, bool) {
	if !checkName(w, in) {
		return nil, false
	}
	spec, err := engine.DecodeFlowSpec(in.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	err = s.eng.CheckFlowScope(r.Context(), ws, spec)
	var inv *store.InvalidError
	if errors.As(err, &inv) {
		writeError(w, http.StatusBadRequest, inv.Msg)
		return nil, false
	} else if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	raw, _ := json.Marshal(spec)
	return raw, true
}

func checkName(w http.ResponseWriter, in *ruleInput) bool {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return false
	}
	return true
}

// checkScope answers 400 when a referenced resource is outside the
// workspace tree, and 500 on other failures.
func (s *Server) checkScope(w http.ResponseWriter, r *http.Request, ws string, ids ...string) bool {
	err := s.eng.CheckScope(r.Context(), ws, ids...)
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

func (s *Server) listFlows(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	fs, err := s.db.Flows(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(fs)})
}

func (s *Server) createFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := s.checkFlow(w, r, ws, &in)
	if !ok {
		return
	}
	if !s.checkCapacity(w, r, ws, string(model.KindFlow), 1) {
		return
	}
	f, err := s.db.CreateFlow(r.Context(), store.Flow{WorkspaceID: ws, Name: in.Name, Spec: spec, Enabled: in.enabled()})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a flow with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "flow.create", "flow:"+f.ID, nil, nil)
	writeJSON(w, http.StatusCreated, f)
}

// previewFlow works out what a flow would write for recent samples. Nothing
// is saved. It needs the same role as creating the flow, because the result
// shows the same data.
func (s *Server) previewFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Spec json.RawMessage `json:"spec"`
	}
	if !decode(w, r, &in) {
		return
	}
	out, err := s.eng.PreviewFlow(r.Context(), ws, in.Spec)
	if s.valid(w, r, err) {
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) loadFlow(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Flow, bool) {
	f, err := s.db.GetFlow(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(f.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "flow not found")
		return f, false
	} else if err != nil {
		s.fail(w, r, err)
		return f, false
	}
	if !c.can(f.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return f, false
	}
	return f, true
}

func (s *Server) getFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	if f, ok := s.loadFlow(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, f)
	}
}

func (s *Server) updateFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadFlow(w, r, c, "editor")
	if !ok {
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := s.checkFlow(w, r, f.WorkspaceID, &in)
	if !ok {
		return
	}
	f.Name, f.Spec, f.Enabled = in.Name, spec, in.enabled()
	out, err := s.db.UpdateFlow(r.Context(), f)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a flow with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, f.WorkspaceID, "flow.update", "flow:"+f.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadFlow(w, r, c, "editor")
	if !ok {
		return
	}
	if err := s.db.DeleteFlow(r.Context(), f.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, f.WorkspaceID, "flow.delete", "flow:"+f.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// backfillFlow moves the watermark back so past windows are recomputed on
// the next runs.
func (s *Server) backfillFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadFlow(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		From time.Time `json:"from"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.now()
	if in.From.IsZero() || in.From.After(now) || now.Sub(in.From) > 400*24*time.Hour {
		writeError(w, http.StatusBadRequest, "from must be a time in the last 400 days")
		return
	}
	if err := s.db.SetFlowWatermark(r.Context(), f.ID, in.From.UTC()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, f.WorkspaceID, "flow.backfill", "flow:"+f.ID, nil, map[string]any{"from": in.From})
	f, _ = s.db.GetFlow(r.Context(), f.ID)
	writeJSON(w, http.StatusOK, f)
}

// runFlow computes due windows now instead of waiting for the next tick.
func (s *Server) runFlow(w http.ResponseWriter, r *http.Request, c *caller) {
	f, ok := s.loadFlow(w, r, c, "editor")
	if !ok {
		return
	}
	_ = s.eng.RunFlow(r.Context(), f) // the error is stored on the flow
	f, err := s.db.GetFlow(r.Context(), f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// Alarm rules.

func (s *Server) checkRule(w http.ResponseWriter, r *http.Request, c *caller, ws string, in *ruleInput) (json.RawMessage, bool) {
	if !checkName(w, in) {
		return nil, false
	}
	spec, err := engine.DecodeAlarmSpec(in.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	if usesSecrets(spec) && !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "only workspace admins can save rules that use ${secret:...}")
		return nil, false
	}
	if !s.checkScope(w, r, ws, spec.Source.DeviceID) {
		return nil, false
	}
	raw, _ := json.Marshal(spec)
	return raw, true
}

func (s *Server) listAlarmRules(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	rs, err := s.db.AlarmRules(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(rs)})
}

func (s *Server) createAlarmRule(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := s.checkRule(w, r, c, ws, &in)
	if !ok {
		return
	}
	a, err := s.db.CreateAlarmRule(r.Context(), store.AlarmRule{WorkspaceID: ws, Name: in.Name, Spec: spec, Enabled: in.enabled()})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "an alarm rule with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "alarm_rule.create", "alarm_rule:"+a.ID, nil, nil)
	writeJSON(w, http.StatusCreated, a)
}

// previewAlarmRule works out when an unsaved rule would have raised alarms
// over the last hours. Nothing is saved or sent.
func (s *Server) previewAlarmRule(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Spec  json.RawMessage `json:"spec"`
		Hours int             `json:"hours"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Hours < 1 || in.Hours > 720 {
		writeError(w, http.StatusBadRequest, "hours must be between 1 and 720")
		return
	}
	out, err := s.eng.PreviewAlarm(r.Context(), ws, in.Spec, time.Duration(in.Hours)*time.Hour)
	if s.valid(w, r, err) {
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) loadAlarmRule(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.AlarmRule, bool) {
	a, err := s.db.GetAlarmRule(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(a.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "alarm rule not found")
		return a, false
	} else if err != nil {
		s.fail(w, r, err)
		return a, false
	}
	if !c.can(a.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return a, false
	}
	return a, true
}

func (s *Server) getAlarmRule(w http.ResponseWriter, r *http.Request, c *caller) {
	if a, ok := s.loadAlarmRule(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, a)
	}
}

func (s *Server) updateAlarmRule(w http.ResponseWriter, r *http.Request, c *caller) {
	a, ok := s.loadAlarmRule(w, r, c, "editor")
	if !ok {
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := s.checkRule(w, r, c, a.WorkspaceID, &in)
	if !ok {
		return
	}
	a.Name, a.Spec, a.Enabled = in.Name, spec, in.enabled()
	out, err := s.db.UpdateAlarmRule(r.Context(), a)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "an alarm rule with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, a.WorkspaceID, "alarm_rule.update", "alarm_rule:"+a.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteAlarmRule(w http.ResponseWriter, r *http.Request, c *caller) {
	a, ok := s.loadAlarmRule(w, r, c, "editor")
	if !ok {
		return
	}
	if err := s.db.DeleteAlarmRule(r.Context(), a.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, a.WorkspaceID, "alarm_rule.delete", "alarm_rule:"+a.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// listAlarms returns a workspace's alarms; ?open=true for uncleared only,
// ?below=true to include the workspaces inside it (a role reaches down the
// tree, so whoever sees a workspace sees those too).
func (s *Server) listAlarms(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	as, err := s.db.Alarms(r.Context(), store.AlarmFilter{
		Workspace: id, Below: r.URL.Query().Get("below") == "true", OpenOnly: r.URL.Query().Get("open") == "true", Limit: limit,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(as)})
}

// ackAlarm needs the editor role; viewers can see alarms but not ack them.
func (s *Server) ackAlarm(w http.ResponseWriter, r *http.Request, c *caller) {
	a, err := s.db.GetAlarm(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(a.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "alarm not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(a.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	out, err := s.db.AckAlarm(r.Context(), a.ID, c.user.ID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, a.WorkspaceID, "alarm.ack", "alarm:"+a.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

// usesSecrets reports whether a rule's notification names a secret. Only
// admins may save such rules: otherwise an editor could point the webhook
// somewhere else and receive the secret.
func usesSecrets(spec engine.AlarmSpec) bool {
	if secrets.HasRefs(spec.Notify.Webhook) {
		return true
	}
	for _, v := range spec.Notify.Headers {
		if secrets.HasRefs(v) {
			return true
		}
	}
	return false
}
