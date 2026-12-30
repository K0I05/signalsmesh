package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	defaultHold = time.Hour
	maxHold     = 24 * time.Hour
	// personPriority is that of the sign messages people write (see
	// ntcip.Message). One that replaces an automatic message has at least it.
	personPriority = 128
)

func checkReason(w http.ResponseWriter, reason *string) bool {
	if *reason = strings.TrimSpace(*reason); len(*reason) > 500 {
		writeError(w, http.StatusBadRequest, "the reason is at most 500 characters")
		return false
	}
	return true
}

// holdFor reads how long to keep automatic commands off a device.
func holdFor(w http.ResponseWriter, s string) (time.Duration, bool) {
	if s == "" {
		return defaultHold, true
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute || d > maxHold {
		writeError(w, http.StatusBadRequest, "for is a duration from 1m to 24h")
		return 0, false
	}
	return d, true
}

func (s *Server) auditCommands(r *http.Request, c *caller, a store.Approval, cmds []store.ApprovalCommand) {
	for _, cmd := range cmds {
		if res, err := s.db.GetResource(r.Context(), cmd.DeviceID); err == nil {
			s.audit(r, c, res.OwnerWorkspace, "command.send", "device:"+cmd.DeviceID, nil,
				map[string]any{"command": a.Command, "id": cmd.ID, "approval": a.ID})
		}
	}
}

// ---- What is in effect ----

// beaconReason returns why a command has a beacon flash.
func beaconReason(command string, params json.RawMessage) (string, bool) {
	var p struct {
		Stream string `json:"stream"`
		Value  struct {
			On     bool   `json:"on"`
			Reason string `json:"reason"`
		} `json:"value"`
	}
	if command != "write" || json.Unmarshal(params, &p) != nil || p.Stream != "beacon" || !p.Value.On {
		return "", false
	}
	if p.Value.Reason = strings.TrimSpace(p.Value.Reason); p.Value.Reason == "" {
		p.Value.Reason = "command" // as smedge calls it
	}
	return p.Value.Reason, true
}

// flashing works out for which beacons a command still stands, and which of
// them flash. A beacon that should flash and does not still counts: it may yet,
// and someone may want to take that back.
func flashing(a store.Approval, reason string, latest map[string]map[string]store.RawPoint) (stands, shows map[string]bool) {
	stands, shows = map[string]bool{}, map[string]bool{}
	for _, c := range a.Commands {
		if c.DoneAt == nil {
			continue
		}
		if c.Status != "succeeded" {
			stands[c.DeviceID], shows[c.DeviceID] = false, false
		}
		now := latest[c.DeviceID]
		if p, ok := now["reasons"]; ok && !p.TS.Before(*c.DoneAt) {
			list, _ := p.Value().(string)
			stands[c.DeviceID] = slices.Contains(strings.Split(list, ", "), reason)
		}
		if p, ok := now["flashing"]; ok && !p.TS.Before(*c.DoneAt) {
			on, _ := p.Value().(float64)
			shows[c.DeviceID] = on != 0 && stands[c.DeviceID]
		}
	}
	return stands, shows
}

// signMessage returns the message in the params of a write command to a sign.
func signMessage(command string, params json.RawMessage) (map[string]any, bool) {
	var p struct {
		Stream string `json:"stream"`
		Value  any    `json:"value"`
	}
	if command != "write" || json.Unmarshal(params, &p) != nil || p.Stream != "message" {
		return nil, false
	}
	switch v := p.Value.(type) {
	case string:
		return map[string]any{"text": v}, true
	case map[string]any:
		return v, true
	}
	return map[string]any{}, true
}

// showing works out on which devices what a command did is still there. Those
// that have not reported since are left out.
func showing(a store.Approval, latest map[string]map[string]store.RawPoint) map[string]bool {
	out := map[string]bool{}
	m, sign := signMessage(a.Command, a.SentParams)
	words := func(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), " ")) }
	var want string
	if text, _ := m["text"].(string); text != "" {
		want = words(text)
	} else if multi, _ := m["multi"].(string); multi != "" {
		want = words(ntcip.PlainText(multi))
	}
	for _, c := range a.Commands {
		switch c.Status {
		case "queued", "sent":
			continue
		case "succeeded":
		default:
			out[c.DeviceID] = false
			continue
		}
		p, known := latest[c.DeviceID]["message"]
		if !sign || !known || c.DoneAt == nil || p.TS.Before(*c.DoneAt) {
			continue
		}
		now, _ := p.Value().(string)
		out[c.DeviceID] = words(now) == want
	}
	return out
}

// listLive lists what automations did that is still in effect. Messages that
// no sign shows any more are left out, and so is what no beacon flashes for.
func (s *Server) listLive(w http.ResponseWriter, r *http.Request, c *caller, tree []string, limit int) {
	ctx := r.Context()
	list, err := s.db.Live(ctx, tree, s.now(), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ids []string
	for _, a := range list {
		for _, t := range a.Targets {
			ids = append(ids, t.ID)
		}
	}
	latest, err := s.db.LatestOf(ctx, ids, []string{"message", "reasons", "flashing"})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, seen := []approvalView{}, map[string]bool{}
	for _, a := range list {
		v := approvalView{Approval: a, Showing: showing(a, latest)}
		still := v.Showing
		if reason, ok := beaconReason(a.Command, a.SentParams); ok {
			still, v.Showing = flashing(a, reason, latest)
		}
		gone := len(a.Commands) > 0
		for _, cmd := range a.Commands {
			if on, known := still[cmd.DeviceID]; on || !known {
				gone = false
			}
		}
		if gone {
			continue
		}
		if v.CanDecide, err = s.mayDecide(ctx, c, a, seen); err != nil {
			s.fail(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// overrideApproval takes back what an automation did, or replaces it with
// params, and keeps automatic commands off the devices for a while.
func (s *Server) overrideApproval(w http.ResponseWriter, r *http.Request, c *caller) {
	a, ok := s.loadApproval(w, r, c)
	if !ok {
		return
	}
	if !a.CanDecide {
		writeError(w, http.StatusForbidden, "you may not send commands to every device this went to")
		return
	}
	var in struct {
		Params json.RawMessage `json:"params"`
		For    string          `json:"for"`
		Reason string          `json:"reason"`
	}
	if !decode(w, r, &in) || !checkReason(w, &in.Reason) {
		return
	}
	d, ok := holdFor(w, in.For)
	if !ok {
		return
	}
	now, uid := s.now(), c.user.ID
	o := store.Override{UserID: &uid, User: c.user.Email, Reason: in.Reason, Until: now.Add(d)}
	if a.AskedByName != "" {
		o.Until = time.Time{} // it went out by a person: automations have nothing to do with it
	}
	action := "approval.takedown"
	if len(in.Params) > 0 && string(in.Params) != "null" {
		action = "approval.replace"
		var obj map[string]any
		if json.Unmarshal(in.Params, &obj) != nil || obj == nil || len(in.Params) > 64<<10 {
			writeError(w, http.StatusBadRequest, "params must be a JSON object of at most 64 KiB")
			return
		}
		if m, sign := signMessage(a.Command, in.Params); sign {
			if n, ok := m["priority"].(float64); !ok || n < personPriority {
				m["priority"] = personPriority
			}
			obj["value"] = m
		}
		var err error
		if o.Params, err = json.Marshal(obj); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	out, err := s.db.End(r.Context(), a.ID, o, now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "this is no longer in effect")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, a.WorkspaceID, action, "approval:"+a.ID, nil,
		map[string]any{"automation": a.AutomationName, "command": a.Command, "params": o.Params, "until": o.Until, "reason": in.Reason})
	s.auditCommands(r, c, a.Approval, out.EndCommands)
	writeJSON(w, http.StatusOK, approvalView{Approval: out})
}

// ---- Holds ----

// seen takes the ID away from an incident that the caller may not open: that
// another agency uses the device is all they learn.
func (c *caller) seen(i *store.HoldIncident) *store.HoldIncident {
	if i != nil && !c.visibleWorkspace(i.WorkspaceID) {
		return &store.HoldIncident{Number: i.Number}
	}
	return i
}

func (s *Server) listHolds(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	tree := []string{id}
	if r.URL.Query().Get("below") == "true" {
		var err error
		if tree, err = s.db.Descendants(r.Context(), id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	list, err := s.db.HoldsIn(r.Context(), tree, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range list {
		list[i].Incident = c.seen(list[i].Incident)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

// getHold returns the hold on a device, null when there is none.
func (s *Server) getHold(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	holds, err := s.db.Holds(r.Context(), []string{d.ID}, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var hold *store.Hold
	if h, on := holds[d.ID]; on {
		h.Incident = c.seen(h.Incident)
		hold = &h
	}
	writeJSON(w, http.StatusOK, map[string]any{"hold": hold})
}

func (s *Server) putHold(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermCommand, "")
	if !ok {
		return
	}
	if d.Kind != model.KindDevice {
		writeError(w, http.StatusBadRequest, "only devices take commands")
		return
	}
	var in struct {
		For    string `json:"for"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) || !checkReason(w, &in.Reason) {
		return
	}
	dur, ok := holdFor(w, in.For)
	if !ok {
		return
	}
	now := s.now()
	h, err := s.db.HoldDevice(r.Context(), store.Hold{DeviceID: d.ID, Until: now.Add(dur), Reason: in.Reason, SetBy: c.user.Email, SetAt: now})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "device.hold", "device:"+d.ID, nil, map[string]any{"until": h.Until, "reason": in.Reason})
	writeJSON(w, http.StatusOK, map[string]any{"hold": h})
}

func (s *Server) deleteHold(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermCommand, "")
	if !ok {
		return
	}
	was, err := s.db.ReleaseHold(r.Context(), d.ID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if holds, err := s.db.Holds(r.Context(), []string{d.ID}, s.now()); err == nil && !was && holds[d.ID].Incident != nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("incident %d uses this device: take that back on the incident", holds[d.ID].Incident.Number))
		return
	}
	if was {
		s.audit(r, c, d.OwnerWorkspace, "device.release", "device:"+d.ID, nil, map[string]any{})
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Asking first or not ----

// automaticView is an automation with approval, for one source.
type automaticView struct {
	AutomationID   string             `json:"automationId"`
	AutomationName string             `json:"automationName"`
	WorkspaceID    string             `json:"workspaceId"`
	Enabled        bool               `json:"enabled"`
	ResourceID     string             `json:"resourceId"`
	ResourceName   string             `json:"resourceName"`
	Labels         map[string]string  `json:"labels"`
	Commands       []automaticCommand `json:"commands"` // before their {{ }} are filled in
	Targets        int                `json:"targets"`
	Automatic      bool               `json:"automatic"`
	SetBy          string             `json:"setBy,omitempty"`
	SetAt          *time.Time         `json:"setAt,omitempty"`
	CanSet         bool               `json:"canSet"`
}

type automaticCommand struct {
	Command string         `json:"command"`
	Params  map[string]any `json:"params"`
}

// mayAutomate reports whether the caller may let an automation send to the
// targets without asking: an editor who may send them commands.
func (s *Server) mayAutomate(ctx context.Context, c *caller, ws string, targets []model.Resource, seen map[string]bool) (bool, error) {
	if !c.can(ws, "editor") || len(targets) == 0 {
		return false, nil
	}
	var a store.Approval
	for _, t := range targets {
		a.Targets = append(a.Targets, store.ApprovalTarget{ID: t.ID})
	}
	return s.mayDecide(ctx, c, a, seen)
}

func (s *Server) listAutomatic(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	ctx, tree := r.Context(), []string{id}
	if r.URL.Query().Get("below") == "true" {
		var err error
		if tree, err = s.db.Descendants(ctx, id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	out, seen := []automaticView{}, map[string]bool{}
	for _, ws := range tree {
		if !c.visibleWorkspace(ws) {
			continue
		}
		list, err := s.db.AllAutomations(ctx, ws)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, p := range list {
			on, spec, err := s.eng.Askers(ctx, p)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if len(on) == 0 {
				continue
			}
			set, err := s.db.AutomaticOf(ctx, p.ID)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			var cmds []automaticCommand
			for _, st := range spec.Asks() {
				cmds = append(cmds, automaticCommand{st.Command, st.Params})
			}
			for _, x := range on {
				v := automaticView{AutomationID: p.ID, AutomationName: p.Name, WorkspaceID: ws, Enabled: p.Enabled, ResourceID: x.Source.ID,
					ResourceName: x.Source.Name, Labels: x.Source.Labels, Commands: cmds, Targets: len(x.Targets)}
				if a, ok := set[x.Source.ID]; ok {
					v.Automatic, v.SetBy, v.SetAt = true, a.SetBy, &a.SetAt
				}
				may, err := s.mayAutomate(ctx, c, ws, x.Targets, seen)
				if err != nil {
					s.fail(w, r, err)
					return
				}
				// Whoever may edit the automation may also have it ask.
				v.CanSet = may || v.Automatic && c.can(ws, "editor")
				out = append(out, v)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// setAutomatic has an automation send without asking for some of the devices
// or assets it runs on, or ask again.
func (s *Server) setAutomatic(w http.ResponseWriter, r *http.Request, c *caller) {
	p, ok := s.automations().load(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		ResourceIDs []string `json:"resourceIds"`
		Automatic   bool     `json:"automatic"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.ResourceIDs) == 0 || len(in.ResourceIDs) > 1000 || slices.ContainsFunc(in.ResourceIDs, func(id string) bool { return !uuidRe.MatchString(id) }) {
		writeError(w, http.StatusBadRequest, "resourceIds needs 1 to 1000 IDs of what the automation runs on")
		return
	}
	if in.Automatic {
		on, _, err := s.eng.Askers(r.Context(), p)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		seen := map[string]bool{}
		for _, id := range in.ResourceIDs {
			i := slices.IndexFunc(on, func(a engine.Asker) bool { return a.Source.ID == id })
			if i < 0 {
				writeError(w, http.StatusBadRequest, "the automation asks nothing about "+id)
				return
			}
			may, err := s.mayAutomate(r.Context(), c, p.WorkspaceID, on[i].Targets, seen)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if !may {
				writeError(w, http.StatusForbidden, "you may not send commands to every device this goes to, or it goes to none")
				return
			}
		}
	}
	if err := s.db.SetAutomatic(r.Context(), p.ID, in.ResourceIDs, in.Automatic, c.user.Email, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.automations().audit(r, c, p, "automatic", map[string]any{"automatic": in.Automatic, "resources": in.ResourceIDs})
	w.WriteHeader(http.StatusNoContent)
}
