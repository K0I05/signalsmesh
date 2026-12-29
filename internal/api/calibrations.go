package api

import (
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (s *Server) calibrationRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/devices/{id}/calibrations", s.deviceCalibrations)
	auth("POST /api/v1/devices/{id}/calibrations", s.addCalibration)
	auth("DELETE /api/v1/devices/{id}/calibrations/{calibration}", s.deleteCalibration)
	auth("GET /api/v1/workspaces/{id}/calibrations", s.listCalibrations)
	auth("GET /api/v1/workspaces/{id}/calibrations.csv", s.calibrationsCSV)
}

// ownDevice returns the device in the path to people of its workspace, with
// the role if one is given. Calibration records are not part of a share.
func (s *Server) ownDevice(w http.ResponseWriter, r *http.Request, c *caller, role string) (model.Resource, bool) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return d, false
	}
	if !c.visibleWorkspace(d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only the workspace that owns this device sees this")
		return d, false
	}
	if role != "" && !c.can(d.OwnerWorkspace, role) {
		writeError(w, http.StatusForbidden, "you need the "+role+" role on this workspace")
		return d, false
	}
	return d, true
}

func (s *Server) deviceCalibrations(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "")
	if !ok {
		return
	}
	list, err := s.db.DeviceCalibrations(r.Context(), d.ID, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list), "canEdit": c.can(d.OwnerWorkspace, "editor")})
}

func (s *Server) addCalibration(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "editor")
	if !ok {
		return
	}
	var in struct {
		Stream      string   `json:"stream"`
		DoneOn      string   `json:"doneOn"`
		DueOn       string   `json:"dueOn"`
		Result      string   `json:"result"`
		FoundError  *float64 `json:"foundError"`
		LeftError   *float64 `json:"leftError"`
		DoneBy      string   `json:"doneBy"`
		Certificate string   `json:"certificate"`
		Note        string   `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	if d.Kind != model.KindDevice {
		writeError(w, http.StatusBadRequest, "only devices have calibrations")
		return
	}
	if !ingest.ValidStream(in.Stream) || quality.Own(in.Stream) {
		writeError(w, http.StatusBadRequest, "invalid stream name")
		return
	}
	now := s.now().UTC()
	x := store.Calibration{DeviceID: d.ID, DeviceName: d.Name, WorkspaceID: d.OwnerWorkspace, Stream: in.Stream, DoneOn: in.DoneOn, DueOn: in.DueOn, Result: in.Result,
		FoundError: in.FoundError, LeftError: in.LeftError, DoneBy: strings.TrimSpace(in.DoneBy), Certificate: strings.TrimSpace(in.Certificate), Note: strings.TrimSpace(in.Note),
		RecordedBy: c.user.Email, RecordedAt: now}
	if !s.valid(w, r, x.Validate(now)) || !s.valid(w, r, s.db.AddCalibration(r.Context(), &x)) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "calibration.add", "device:"+d.ID, nil, map[string]any{"stream": x.Stream, "doneOn": x.DoneOn, "result": x.Result})
	writeJSON(w, http.StatusCreated, x)
}

func (s *Server) deleteCalibration(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "editor")
	if !ok {
		return
	}
	id := r.PathValue("calibration")
	err := s.db.DeleteCalibration(r.Context(), d.ID, id, c.user.Email, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "calibration not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "calibration.delete", "device:"+d.ID, nil, map[string]any{"calibration": id})
	w.WriteHeader(http.StatusNoContent)
}

// listCalibrations returns the newest calibration of each instrument.
func (s *Server) listCalibrations(w http.ResponseWriter, r *http.Request, c *caller) {
	scope, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.Calibrations(r.Context(), scope, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) calibrationsCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	scope, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.Calibrations(r.Context(), scope, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	num := func(f *float64) string {
		if f == nil {
			return ""
		}
		return strconv.FormatFloat(*f, 'g', -1, 64)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="calibrations.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write([]string{"device", "stream", "state", "last", "next", "result", "found_error", "left_error", "done_by", "certificate", "note", "recorded_by"})
	for _, x := range list {
		_ = out.Write([]string{plainCell(x.DeviceName), x.Stream, x.State, x.DoneOn, x.DueOn, x.Result, num(x.FoundError), num(x.LeftError),
			plainCell(x.DoneBy), plainCell(x.Certificate), plainCell(x.Note), plainCell(x.RecordedBy)})
	}
	out.Flush()
}
