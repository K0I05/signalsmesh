package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// processing serves calculations or automations, which differ only in what
// their spec holds.
type processing struct {
	s     *Server
	kind  store.ProcessorKind
	noun  string // "calculation"
	title string // "a calculation"
}

func (s *Server) calculations() processing {
	return processing{s, store.Calculations, "calculation", "a calculation"}
}

func (s *Server) automations() processing {
	return processing{s, store.Automations, "automation", "an automation"}
}

// routes registers the endpoints both kinds have.
func (p processing) routes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	k := string(p.kind)
	auth("GET /api/v1/workspaces/{id}/"+k, p.list)
	auth("POST /api/v1/workspaces/{id}/"+k, p.create)
	auth("POST /api/v1/workspaces/{id}/"+k+"/test", p.test)
	auth("GET /api/v1/"+k+"/{id}", p.get)
	auth("PUT /api/v1/"+k+"/{id}", p.update)
	auth("DELETE /api/v1/"+k+"/{id}", p.delete)
}

// checkSpec compiles a spec and returns it normalized. A problem the caller
// can fix comes back as a store.InvalidError.
func (p processing) checkSpec(ctx context.Context, ws string, raw json.RawMessage) (spec json.RawMessage, usesSecrets bool, err error) {
	if len(raw) == 0 {
		return nil, false, invalid("spec is required")
	}
	if len(raw) > 256<<10 {
		return nil, false, invalid("spec is too large (256 KiB max)")
	}
	if p.kind == store.Calculations {
		c, err := engine.CompileCalc(raw)
		if err != nil {
			return nil, false, invalid("%v", err)
		}
		if err := p.s.eng.CheckRefs(ctx, ws, c); err != nil {
			return nil, false, err
		}
		spec, err = json.Marshal(c.Spec())
		return spec, false, err
	}
	a, err := engine.CompileAutomation(raw)
	if err != nil {
		return nil, false, invalid("%v", err)
	}
	if err := p.s.eng.CheckRefs(ctx, ws, a); err != nil {
		return nil, false, err
	}
	spec, err = json.Marshal(a.Spec())
	return spec, a.Spec().UsesSecrets(), err
}

// check validates a request body. Only admins may save a spec that names a
// secret: otherwise an editor could send it to an address of their own.
func (p processing) check(w http.ResponseWriter, r *http.Request, c *caller, ws string, in *ruleInput) (json.RawMessage, bool) {
	if !checkName(w, in) {
		return nil, false
	}
	spec, sec, err := p.checkSpec(r.Context(), ws, in.Spec)
	if !p.s.valid(w, r, err) {
		return nil, false
	}
	if sec && !c.can(ws, "admin") {
		writeError(w, http.StatusForbidden, "only workspace admins can save automations that use ${secret:...}")
		return nil, false
	}
	return spec, true
}

// valid answers 400 to an InvalidError and 500 to any other.
func (s *Server) valid(w http.ResponseWriter, r *http.Request, err error) bool {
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

func (p processing) saved(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, p.title+" with that name already exists")
		return false
	} else if err != nil {
		p.s.fail(w, r, err)
		return false
	}
	return true
}

func (p processing) audit(r *http.Request, c *caller, x store.Processor, action string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	p.s.audit(r, c, x.WorkspaceID, p.noun+"."+action, p.noun+":"+x.ID, nil, detail)
}

func (p processing) list(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	items, err := p.s.db.Processors(r.Context(), p.kind, ws)
	if err != nil {
		p.s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(items)})
}

func (p processing) create(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := p.check(w, r, c, ws, &in)
	if !ok || !p.s.checkCapacity(w, r, ws, string(model.KindFlow), 1) {
		return
	}
	x, err := p.s.db.CreateProcessor(r.Context(), p.kind, store.Processor{WorkspaceID: ws, Name: in.Name, Spec: spec, Enabled: in.enabled()})
	if !p.saved(w, r, err) {
		return
	}
	p.audit(r, c, x, "create", nil)
	writeJSON(w, http.StatusCreated, x)
}

func (p processing) load(w http.ResponseWriter, r *http.Request, c *caller, minRole string) (store.Processor, bool) {
	x, err := p.s.db.GetProcessor(r.Context(), p.kind, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(x.WorkspaceID)) {
		writeError(w, http.StatusNotFound, p.noun+" not found")
		return x, false
	} else if err != nil {
		p.s.fail(w, r, err)
		return x, false
	}
	if !c.can(x.WorkspaceID, minRole) {
		writeError(w, http.StatusForbidden, "you need the "+minRole+" role on this workspace")
		return x, false
	}
	return x, true
}

func (p processing) get(w http.ResponseWriter, r *http.Request, c *caller) {
	if x, ok := p.load(w, r, c, "viewer"); ok {
		writeJSON(w, http.StatusOK, x)
	}
}

// ofWarning refuses to change an automation that the engine keeps for the
// warning of a system.
func ofWarning(w http.ResponseWriter, x store.Processor) bool {
	if x.SystemID == nil {
		return false
	}
	writeError(w, http.StatusConflict, "this belongs to the warning of a system; change it there")
	return true
}

func (p processing) update(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := p.load(w, r, c, "editor")
	if !ok || ofWarning(w, x) {
		return
	}
	var in ruleInput
	if !decode(w, r, &in) {
		return
	}
	spec, ok := p.check(w, r, c, x.WorkspaceID, &in)
	if !ok {
		return
	}
	x.Name, x.Spec, x.Enabled = in.Name, spec, in.enabled()
	out, err := p.s.db.UpdateProcessor(r.Context(), p.kind, x)
	if !p.saved(w, r, err) {
		return
	}
	p.audit(r, c, x, "update", nil)
	writeJSON(w, http.StatusOK, out)
}

func (p processing) delete(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := p.load(w, r, c, "editor")
	if !ok || ofWarning(w, x) {
		return
	}
	if err := p.s.db.DeleteProcessor(r.Context(), p.kind, x.ID); err != nil {
		p.s.fail(w, r, err)
		return
	}
	p.audit(r, c, x, "delete", nil)
	w.WriteHeader(http.StatusNoContent)
}

// test works a spec out for one device with the values it has now. Nothing
// is saved, written or sent.
func (p processing) test(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Spec       json.RawMessage `json:"spec"`
		ResourceID string          `json:"resourceId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !uuidRe.MatchString(in.ResourceID) {
		writeError(w, http.StatusBadRequest, "resourceId is required: the device or asset to try this with")
		return
	}
	spec, _, err := p.checkSpec(r.Context(), ws, in.Spec)
	if !p.s.valid(w, r, err) {
		return
	}
	var t engine.Trial
	if p.kind == store.Calculations {
		calc, cerr := engine.CompileCalc(spec)
		if cerr != nil {
			p.s.fail(w, r, cerr)
			return
		}
		t, err = p.s.eng.TryCalc(r.Context(), ws, calc, in.ResourceID)
	} else {
		auto, cerr := engine.CompileAutomation(spec)
		if cerr != nil {
			p.s.fail(w, r, cerr)
			return
		}
		t, err = p.s.eng.TryAutomation(r.Context(), ws, auto, in.ResourceID)
	}
	if p.s.valid(w, r, err) {
		writeJSON(w, http.StatusOK, t)
	}
}

// backfillCalculation works a calculation out for stored history.
func (s *Server) backfillCalculation(w http.ResponseWriter, r *http.Request, c *caller) {
	p := s.calculations()
	x, ok := p.load(w, r, c, "editor")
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
	if !x.Enabled {
		writeError(w, http.StatusConflict, "turn the calculation on first")
		return
	}
	n, err := s.eng.BackfillCalc(r.Context(), x.WorkspaceID, x.ID, in.From.UTC())
	if !s.valid(w, r, err) {
		return
	}
	p.audit(r, c, x, "backfill", map[string]any{"from": in.From})
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": n})
}

// listRuns returns an automation's latest runs.
func (s *Server) listRuns(w http.ResponseWriter, r *http.Request, c *caller) {
	x, ok := s.automations().load(w, r, c, "viewer")
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	runs, err := s.db.RunLog(r.Context(), x.ID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(runs)})
}

// processingStatus says how far behind calculations and automations are.
func (s *Server) processingStatus(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	tree, err := s.eng.Tree(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	live, backfill, oldest, err := s.db.QueueDepth(r.Context(), tree)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"waiting": live, "backfillWaiting": backfill, "oldest": oldest})
}
