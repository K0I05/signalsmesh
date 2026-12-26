package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// approvalView is an approval as one caller sees it.
type approvalView struct {
	store.Approval
	// CanDecide is whether the caller may answer it: whoever may send
	// commands to every device it goes to.
	CanDecide bool `json:"canDecide"`
}

// mayDecide reports whether the caller may send commands to all targets.
// seen remembers the answers for devices within one request.
func (s *Server) mayDecide(ctx context.Context, c *caller, a store.Approval, seen map[string]bool) (bool, error) {
	if len(a.Targets) == 0 {
		return false, nil
	}
	for _, t := range a.Targets {
		ok, known := seen[t.ID]
		if !known {
			res, err := s.db.GetResource(ctx, t.ID)
			if err == nil && res.Kind == model.KindDevice {
				var d access.Decision
				if d, err = s.decide(ctx, c, res, access.PermCommand, ""); err == nil {
					ok = d.Allowed
				}
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return false, err
			}
			seen[t.ID] = ok
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// listApprovals lists what automations of a workspace propose, and with
// ?below=true those of the workspaces in it. ?pending=true lists only what
// waits for an answer.
func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	ctx, tree := r.Context(), []string{id}
	if q.Get("below") == "true" {
		var err error
		if tree, err = s.db.Descendants(ctx, id); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	list, err := s.db.Approvals(ctx, tree, q.Get("pending") == "true", s.now(), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, seen := make([]approvalView, len(list)), map[string]bool{}
	for i, a := range list {
		out[i].Approval = a
		if a.Status != store.ApprovalPending {
			continue
		}
		if out[i].CanDecide, err = s.mayDecide(ctx, c, a, seen); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) loadApproval(w http.ResponseWriter, r *http.Request, c *caller) (approvalView, bool) {
	a, err := s.db.GetApproval(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(a.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "approval not found")
		return approvalView{}, false
	} else if err != nil {
		s.fail(w, r, err)
		return approvalView{}, false
	}
	ok, err := s.mayDecide(r.Context(), c, a, map[string]bool{})
	if err != nil {
		s.fail(w, r, err)
		return approvalView{}, false
	}
	return approvalView{a, ok}, true
}

func (s *Server) getApproval(w http.ResponseWriter, r *http.Request, c *caller) {
	if a, ok := s.loadApproval(w, r, c); ok {
		a.CanDecide = a.CanDecide && a.Status == store.ApprovalPending
		writeJSON(w, http.StatusOK, a)
	}
}

// decideApproval approves a proposed command, which sends it, or rejects
// it. Whoever approves may change its params first.
func (s *Server) decideApproval(approve bool) func(http.ResponseWriter, *http.Request, *caller) {
	return func(w http.ResponseWriter, r *http.Request, c *caller) {
		a, ok := s.loadApproval(w, r, c)
		if !ok {
			return
		}
		if !a.CanDecide {
			writeError(w, http.StatusForbidden, "you may not send commands to every device this goes to")
			return
		}
		var in struct {
			Params json.RawMessage `json:"params"`
			Reason string          `json:"reason"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Reason = strings.TrimSpace(in.Reason); len(in.Reason) > 500 {
			writeError(w, http.StatusBadRequest, "the reason is at most 500 characters")
			return
		}
		d := store.Decision{Approve: approve, Params: a.Params, UserID: c.user.ID, UserName: c.user.Email, Reason: in.Reason}
		changed := len(in.Params) > 0
		if changed {
			var obj map[string]any
			if !approve || json.Unmarshal(in.Params, &obj) != nil || obj == nil {
				writeError(w, http.StatusBadRequest, "params must be a JSON object, and are for approving")
				return
			}
			if len(in.Params) > 64<<10 {
				writeError(w, http.StatusBadRequest, "params are at most 64 KiB")
				return
			}
			d.Params = in.Params
		}
		out, err := s.db.Decide(r.Context(), a.ID, d, s.now())
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, "this is no longer open: "+s.closedHow(r.Context(), a.ID))
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		action := "approval.reject"
		if approve {
			action = "approval.approve"
		}
		detail := map[string]any{"automation": a.AutomationName, "command": a.Command, "params": d.Params, "changed": changed}
		s.audit(r, c, a.WorkspaceID, action, "approval:"+a.ID, nil, detail)
		if approve {
			for _, cmd := range out.Commands {
				res, err := s.db.GetResource(r.Context(), cmd.DeviceID)
				if err == nil {
					s.audit(r, c, res.OwnerWorkspace, "command.send", "device:"+cmd.DeviceID, nil,
						map[string]any{"command": a.Command, "id": cmd.ID, "approval": a.ID})
				}
			}
		}
		writeJSON(w, http.StatusOK, approvalView{out, false})
	}
}

// closedHow says what became of an approval that can't be answered any more.
func (s *Server) closedHow(ctx context.Context, id string) string {
	a, err := s.db.GetApproval(ctx, id)
	if err != nil {
		return "it is gone"
	}
	switch a.Status {
	case store.ApprovalApproved:
		return a.DecidedByName + " approved it"
	case store.ApprovalRejected:
		return a.DecidedByName + " turned it down"
	case store.ApprovalWithdrawn:
		return a.Reason
	}
	return "its time was up"
}
