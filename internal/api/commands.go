package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/lns"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	maxCommandTTL   = 7 * 24 * time.Hour
	redeliverAfter  = 2 * time.Minute
	maxFirmwareSize = 32 << 20
)

// sendCommand queues a command for a device. Grantees with the command
// permission can send to devices shared with them.
func (s *Server) sendCommand(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermCommand, "")
	if !ok {
		return
	}
	var in struct {
		Name   string          `json:"name"`
		Params json.RawMessage `json:"params"`
		TTL    string          `json:"ttl"`
		Reason string          `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	ttl, err := s.checkCommand(r.Context(), d, in.Name, in.Params, in.TTL)
	if !s.valid(w, r, err) {
		return
	}
	reason, err := note("the reason", in.Reason, false)
	if !s.valid(w, r, err) {
		return
	}
	uid := c.user.ID
	cmd, err := s.db.CreateCommand(r.Context(), store.Command{ResourceID: d.ID, Name: in.Name, Params: in.Params, CreatedBy: &uid, Reason: reason}, ttl)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.opts.Live != nil {
		// A device that listens here gets it now rather than with the next
		// round of notices: a camera should stop when its button is let go.
		s.opts.Live.Publish(store.Change{Kind: store.ChangeCommand, ID: d.ID})
	}
	s.audit(r, c, d.OwnerWorkspace, "command.send", "device:"+d.ID, nil, map[string]any{"command": in.Name, "id": cmd.ID})
	writeJSON(w, http.StatusCreated, cmd)
}

// checkCommand validates a command for a device and returns how long it may
// wait. A problem the caller can fix comes back as a store.InvalidError.
func (s *Server) checkCommand(ctx context.Context, d model.Resource, name string, params json.RawMessage, ttlText string) (time.Duration, error) {
	if !model.ValidCommandName(name) {
		return 0, invalid("command names use letters, digits, _ . - (max 64)")
	}
	if name == engine.OTACommand {
		return 0, invalid("firmware updates are sent with a rollout")
	}
	if len(params) > 0 {
		var obj map[string]any
		if json.Unmarshal(params, &obj) != nil {
			return 0, invalid("params must be a JSON object")
		}
		if len(params) > 64<<10 {
			return 0, invalid("params are at most 64 KiB")
		}
	}
	if name == lns.DownlinkCommand {
		if _, _, err := lns.ParseDownlink(params); err != nil {
			return 0, invalid("%v", err)
		}
	}
	if _, err := s.db.Feed(ctx, d.ID); err == nil {
		return 0, invalid("this is a public station of others: it can only be read")
	} else if !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	ttl := engine.DefaultTTL(name)
	if ttlText != "" {
		t, err := time.ParseDuration(ttlText)
		if err != nil || t < 10*time.Second || t > maxCommandTTL {
			return 0, invalid("ttl is a duration from 10s to 168h")
		}
		ttl = t
	}
	if d.DeviceTypeID != nil {
		t, err := s.db.GetDeviceType(ctx, *d.DeviceTypeID)
		if err != nil {
			return 0, err
		}
		if len(t.Spec.Commands) > 0 && !slices.ContainsFunc(t.Spec.Commands, func(cs model.CommandSpec) bool { return cs.Name == name }) {
			return 0, invalid("device type %s does not declare the command %s", t.Name, name)
		}
	}
	return ttl, nil
}

// listCommands lists what was sent to a device. The members of its workspace
// see it, and of those it is shared with who may send commands too.
func (s *Server) listCommands(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	if dec.Reason == "grant" {
		if may, err := s.gate(c).decide(r.Context(), access.Request{Resource: d, Permission: access.PermCommand}); err != nil {
			s.fail(w, r, err)
			return
		} else if !may.Allowed {
			writeError(w, http.StatusForbidden, "this share does not include commands")
			return
		}
	}
	limit := 50
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 500 {
		limit = n
	}
	cmds, err := s.db.Commands(r.Context(), d.ID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(cmds)})
}

func (s *Server) cancelCommand(w http.ResponseWriter, r *http.Request, c *caller) {
	cmd, err := s.db.GetCommand(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.db.GetResource(r.Context(), cmd.ResourceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if d, err := s.decide(r.Context(), c, res, access.PermCommand, ""); err != nil {
		s.fail(w, r, err)
		return
	} else if !d.Allowed {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	out, err := s.db.CancelCommand(r.Context(), cmd.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "the command is already finished")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, res.OwnerWorkspace, "command.cancel", "device:"+res.ID, nil, map[string]any{"id": cmd.ID})
	writeJSON(w, http.StatusOK, out)
}

// ---- Device side (Authorization: Device <token>) ----

func (s *Server) withDevice(h func(http.ResponseWriter, *http.Request, model.Resource)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
		h(w, r, d)
	}
}

func (s *Server) deviceWhoami(w http.ResponseWriter, r *http.Request, d model.Resource) {
	writeJSON(w, http.StatusOK, map[string]any{"id": d.ID, "name": d.Name, "labels": d.Labels,
		"commandsTopic": "sm/v1/commands/" + d.ID, "attributesTopic": "sm/v1/attributes/" + d.ID})
}

// deviceCommands hands a device its pending commands (HTTP polling).
func (s *Server) deviceCommands(w http.ResponseWriter, r *http.Request, d model.Resource) {
	cmds, err := s.db.TakeCommands(r.Context(), d.ID, redeliverAfter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(cmds)})
}

// CommandResult is what a device reports back.
type CommandResult struct {
	ID     string          `json:"id,omitempty"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func (s *Server) deviceCommandResult(w http.ResponseWriter, r *http.Request, d model.Resource) {
	var in CommandResult
	if !decode(w, r, &in) {
		return
	}
	if len(in.Error) > 2000 {
		in.Error = in.Error[:2000]
	}
	cmd, err := s.db.FinishCommand(r.Context(), d.ID, r.PathValue("id"), in.OK, in.Result, in.Error)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "no open command with that ID for this device")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cmd)
}

// deviceFirmware serves an image to a device that a rollout sent it to.
func (s *Server) deviceFirmware(w http.ResponseWriter, r *http.Request, d model.Resource) {
	id := r.PathValue("id")
	ok, err := s.db.DeviceMayFetch(r.Context(), d.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	fw, err := s.db.GetFirmware(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := s.db.FirmwareData(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Firmware-SHA256", fw.SHA256)
	w.Header().Set("ETag", `"`+fw.SHA256+`"`)
	http.ServeContent(w, r, fw.Name+"-"+fw.Version+".bin", fw.CreatedAt, strings.NewReader(string(data)))
}

// ---- Firmware and rollouts ----

func (s *Server) uploadFirmware(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	q := r.URL.Query()
	name, version := strings.TrimSpace(q.Get("name")), strings.TrimSpace(q.Get("version"))
	if name == "" || version == "" || len(name) > 200 || len(version) > 64 {
		writeError(w, http.StatusBadRequest, "name and version are required (?name=&version=)")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFirmwareSize))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "firmware is at most 32 MiB")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "the request body is the firmware image")
		return
	}
	fw, err := s.db.CreateFirmware(r.Context(), store.Firmware{WorkspaceID: ws, Name: name, Version: version, Notes: q.Get("notes")}, data)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "that name and version already exist")
		return
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "firmware.upload", "firmware:"+fw.ID, nil, map[string]any{"name": name, "version": version, "sha256": fw.SHA256})
	writeJSON(w, http.StatusCreated, fw)
}

func (s *Server) listFirmware(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	fws, err := s.db.FirmwareList(r.Context(), c.chain(ws))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(fws)})
}

func (s *Server) deleteFirmware(w http.ResponseWriter, r *http.Request, c *caller) {
	fw, err := s.db.GetFirmware(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(fw.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(fw.WorkspaceID, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	if used, err := s.db.FirmwareInUse(r.Context(), fw.ID); err != nil {
		s.fail(w, r, err)
		return
	} else if used {
		writeError(w, http.StatusConflict, "a rollout uses this firmware")
		return
	}
	if err := s.db.DeleteFirmware(r.Context(), fw.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, fw.WorkspaceID, "firmware.delete", "firmware:"+fw.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) createRollout(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "you need the admin role on this workspace")
		return
	}
	var in struct {
		Name          string            `json:"name"`
		FirmwareID    string            `json:"firmwareId"`
		Labels        map[string]string `json:"labels"`
		WaveSize      int               `json:"waveSize"`
		WaveEvery     string            `json:"waveEvery"`
		MaxFailurePct *int              `json:"maxFailurePct"`
		DryRun        bool              `json:"dryRun"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
		return
	}
	if msg := validLabels(in.Labels); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	fw, err := s.db.GetFirmware(ctx, in.FirmwareID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !slices.Contains(c.chain(ws), fw.WorkspaceID)) {
		writeError(w, http.StatusBadRequest, "firmware not found in this workspace or its parents")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.WaveSize <= 0 {
		in.WaveSize = 10
	}
	if in.WaveSize > 10000 {
		writeError(w, http.StatusBadRequest, "waveSize is at most 10000")
		return
	}
	every := time.Hour
	if in.WaveEvery != "" {
		if every, err = time.ParseDuration(in.WaveEvery); err != nil || every < 0 || every > 30*24*time.Hour {
			writeError(w, http.StatusBadRequest, "waveEvery is a duration up to 720h, like 30m")
			return
		}
	}
	maxFail := 10
	if in.MaxFailurePct != nil {
		maxFail = *in.MaxFailurePct
	}
	if maxFail < 0 || maxFail > 100 {
		writeError(w, http.StatusBadRequest, "maxFailurePct is 0 to 100")
		return
	}
	tree, err := s.db.Descendants(ctx, ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	devs, err := s.db.ListDevices(ctx, store.DeviceFilter{Workspaces: tree, Labels: in.Labels})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	waves := (len(ids) + in.WaveSize - 1) / in.WaveSize
	if in.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"dryRun": true, "devices": len(ids), "waves": waves})
		return
	}
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "no devices match those labels")
		return
	}
	x, err := s.db.CreateRollout(ctx, store.Rollout{
		WorkspaceID: ws, FirmwareID: fw.ID, Name: in.Name, Labels: in.Labels, WaveSize: in.WaveSize, MaxFailurePct: maxFail,
	}, every, ids, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "rollout.create", "rollout:"+x.ID, nil, map[string]any{"firmware": fw.ID, "devices": len(ids)})
	writeJSON(w, http.StatusCreated, x)
}

func (s *Server) listRollouts(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	xs, err := s.db.Rollouts(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(xs)})
}

func (s *Server) loadRollout(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Rollout, bool) {
	x, err := s.db.GetRollout(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(x.WorkspaceID)) {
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

func (s *Server) getRollout(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadRollout(w, r, c, "viewer")
	if !ok {
		return
	}
	targets, err := s.db.RolloutTargets(r.Context(), x.ID, -1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rollout": x, "targets": nonNil(targets)})
}

func (s *Server) rolloutAction(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadRollout(w, r, c, "admin")
	if !ok {
		return
	}
	action := r.PathValue("action")
	next := map[string]string{"pause": "paused", "resume": "running", "cancel": "cancelled"}[action]
	if next == "" {
		writeError(w, http.StatusNotFound, "unknown action (pause, resume, cancel)")
		return
	}
	if x.Status == "done" || x.Status == "cancelled" {
		writeError(w, http.StatusConflict, "the rollout is "+x.Status)
		return
	}
	reason := ""
	if next == "paused" {
		reason = "paused by " + c.user.Email
	}
	if next == "running" && x.WaveStartedAt != nil {
		// Resuming after a failed wave goes on to the next wave; the failed
		// devices are left as they are.
		if err := s.db.ResumeRollout(r.Context(), x.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.db.SetRolloutStatus(r.Context(), x.ID, next, reason); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "rollout."+action, "rollout:"+x.ID, nil, nil)
	out, err := s.db.GetRollout(r.Context(), x.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
