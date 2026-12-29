package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
)

type reportIn struct {
	Name    string          `json:"name"`
	Spec    json.RawMessage `json:"spec"`
	Enabled *bool           `json:"enabled"`
}

func (in *reportIn) check() (engine.ReportSpec, string) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return engine.ReportSpec{}, "name is required (max 200 characters)"
	}
	sp, err := engine.DecodeReportSpec(in.Spec)
	if err != nil {
		return sp, err.Error()
	}
	return sp, ""
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "viewer") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	xs, err := s.db.Reports(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if xs == nil {
		xs = []store.Report{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": xs})
}

func (s *Server) createReport(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in reportIn
	if !decode(w, r, &in) {
		return
	}
	sp, msg := in.check()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	x, err := s.db.CreateReport(r.Context(), store.Report{
		WorkspaceID: ws, Name: in.Name, Spec: in.Spec, Enabled: in.Enabled == nil || *in.Enabled, NextRunAt: sp.NextRun(s.now()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a report with that name already exists")
		return
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "report.create", "report:"+x.ID, nil, nil)
	writeJSON(w, http.StatusCreated, x)
}

func (s *Server) loadReport(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Report, bool) {
	x, err := s.db.GetReport(r.Context(), r.PathValue("id"))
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

func (s *Server) getReport(w http.ResponseWriter, r *http.Request, c *caller) {
	if x, ok := s.loadReport(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, x)
	}
}

func (s *Server) updateReport(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "editor")
	if !ok {
		return
	}
	var in reportIn
	if !decode(w, r, &in) {
		return
	}
	sp, msg := in.check()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	x.Name, x.Spec, x.NextRunAt = in.Name, in.Spec, sp.NextRun(s.now())
	if in.Enabled != nil {
		x.Enabled = *in.Enabled
	}
	out, err := s.db.UpdateReport(r.Context(), x)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a report with that name already exists")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "report.update", "report:"+x.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteReport(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "editor")
	if !ok {
		return
	}
	if err := s.db.DeleteReport(r.Context(), x.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "report.delete", "report:"+x.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// reportSpan is the last full period, or with ?current=true the present one
// so far.
func (s *Server) reportSpan(r *http.Request, sp engine.ReportSpec) (time.Time, time.Time) {
	if r.URL.Query().Get("current") == "true" {
		return sp.Current(s.now())
	}
	return sp.Span(s.now())
}

// previewReport builds the report for a period without sending it.
func (s *Server) previewReport(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "viewer")
	if !ok {
		return
	}
	sp, err := engine.DecodeReportSpec(x.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	from, to := s.reportSpan(r, sp)
	if sp.Kind == "delivery" {
		text, csv, failures, err := s.eng.PreviewDelivery(r.Context(), x, sp, from, to)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "text": text, "csv": string(csv), "failures": string(failures)})
		return
	}
	text, csv, err := s.eng.BuildReport(r.Context(), x, sp, from, to)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "text": text, "csv": string(csv)})
}

// reportPDF renders the report for a period as a PDF.
func (s *Server) reportPDF(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "viewer")
	if !ok {
		return
	}
	sp, err := engine.DecodeReportSpec(x.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	from, to := s.reportSpan(r, sp)
	doc, err := s.eng.BuildReportPDF(r.Context(), x, sp, from, to)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="report.pdf"`)
	_, _ = w.Write(doc)
}

// started tells whether anything of an answer has been written.
type started struct {
	http.ResponseWriter
	yes bool
}

func (w *started) Write(b []byte) (int, error) {
	w.yes = true
	return w.ResponseWriter.Write(b)
}

// reportLog is the log behind a delivery report, a line for each message
// that was due. ?failures=true leaves out what came as it should.
func (s *Server) reportLog(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "viewer")
	if !ok {
		return
	}
	sp, err := engine.DecodeReportSpec(x.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if sp.Kind != "delivery" {
		writeError(w, http.StatusBadRequest, "only reports on data delivery have a log")
		return
	}
	from, to := s.reportSpan(r, sp)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="log.csv"`)
	out := &started{ResponseWriter: w}
	if err := s.eng.WriteDeliveryLog(r.Context(), out, x, sp, from, to, r.URL.Query().Get("failures") == "true"); err != nil {
		if out.yes {
			panic(http.ErrAbortHandler) // so that a part is not taken for the whole
		}
		w.Header().Del("Content-Disposition")
		s.fail(w, r, err)
	}
}

// sendReport emails the report for the last full period now.
func (s *Server) sendReport(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.loadReport(w, r, c, "editor")
	if !ok {
		return
	}
	sp, err := engine.DecodeReportSpec(x.Spec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.eng.SendReport(r.Context(), x, sp, s.now()); err != nil {
		writeError(w, http.StatusBadGateway, "report not sent: "+err.Error())
		return
	}
	s.audit(r, c, x.WorkspaceID, "report.send", "report:"+x.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}
