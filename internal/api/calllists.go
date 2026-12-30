package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/phone"
	"github.com/K0I05/signalsmesh/internal/store"
)

const maxCallRuns = 100

func (s *Server) callRoutes(mux *http.ServeMux, auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/workspaces/{id}/call-lists", s.listCallLists)
	auth("POST /api/v1/workspaces/{id}/call-lists", s.createCallList)
	auth("PUT /api/v1/call-lists/{id}", s.updateCallList)
	auth("DELETE /api/v1/call-lists/{id}", s.deleteCallList)
	auth("POST /api/v1/call-lists/{id}/test", s.testCallList)
	auth("GET /api/v1/call-lists/{id}/runs", s.callListRuns)
	auth("GET /api/v1/workspaces/{id}/call-runs", s.alarmCallRuns)
	auth("PUT /api/v1/workspaces/{id}/phone-service", s.putPhoneService)
	auth("DELETE /api/v1/workspaces/{id}/phone-service", s.deletePhoneService)
	// The phone service tells which key was pressed.
	mux.HandleFunc("POST /api/v1/calls/{key}", s.keyPressed)
}

// hidden shows only the end of a phone number, for those who may see that
// somebody was called but not how to call them.
func hidden(number string) string {
	return "…" + number[max(0, len(number)-4):]
}

type callListView struct {
	ID            string              `json:"id"`
	WorkspaceID   string              `json:"workspaceId"`
	WorkspaceName string              `json:"workspaceName,omitempty"`
	Name          string              `json:"name"`
	Spec          engine.CallListSpec `json:"spec"`
	CanEdit       bool                `json:"canEdit"`
	Rules         []string            `json:"rules"` // that use it, those that the caller sees
	UpdatedAt     time.Time           `json:"updatedAt"`
}

func (s *Server) callListView(r *http.Request, c *caller, l store.CallList) (callListView, error) {
	out := callListView{ID: l.ID, WorkspaceID: l.WorkspaceID, Name: l.Name, CanEdit: c.can(l.WorkspaceID, "editor"), Rules: []string{}, UpdatedAt: l.UpdatedAt}
	if err := json.Unmarshal(l.Spec, &out.Spec); err != nil {
		return out, err
	}
	if !out.CanEdit {
		for i := range out.Spec.People {
			out.Spec.People[i].Phone = hidden(out.Spec.People[i].Phone)
		}
	}
	// Not everybody inside may know what is above.
	if c.visibleWorkspace(l.WorkspaceID) {
		if ws, err := s.db.GetWorkspace(r.Context(), l.WorkspaceID); err == nil {
			out.WorkspaceName = ws.Name
		}
	}
	rules, err := s.db.CallListRules(r.Context(), l)
	for ws, names := range rules {
		if c.visibleWorkspace(ws) {
			out.Rules = append(out.Rules, names...)
		}
	}
	slices.Sort(out.Rules)
	return out, err
}

// listCallLists returns the lists that rules of a workspace can use, and what
// it texts and calls with.
func (s *Server) listCallLists(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "viewer")
	if !ok {
		return
	}
	lists, err := s.db.CallLists(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := []callListView{}
	for _, l := range lists {
		v, err := s.callListView(r, c, l)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		items = append(items, v)
	}
	missing, err := s.db.MissingCallLists(r.Context(), ws)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"items": items, "missing": missing, "canEdit": c.can(ws, "editor"), "canSetUp": c.can(ws, "admin"), "secrets": s.opts.Sealer.Enabled(), "publicUrl": s.opts.PublicURL}
	svc, err := s.db.PhoneService(r.Context(), ws)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	} else if err == nil {
		v := map[string]any{"own": svc.WorkspaceID == ws, "from": svc.Service.From, "reachable": svc.Service.Reachable && s.opts.PublicURL != ""}
		if c.can(svc.WorkspaceID, "admin") {
			v["settings"] = svc.Service
		}
		if c.visibleWorkspace(svc.WorkspaceID) {
			if up, err := s.db.GetWorkspace(r.Context(), svc.WorkspaceID); err == nil {
				v["workspaceName"] = up.Name
			}
		}
		out["service"] = v
	}
	writeJSON(w, http.StatusOK, out)
}

// putPhoneService stores the account to text and call with. The token is only
// needed again when it would go somewhere else than before.
func (s *Server) putPhoneService(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "admin")
	if !ok {
		return
	}
	var in struct {
		phone.Service
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := in.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Reachable && !strings.HasPrefix(s.opts.PublicURL, "https://") && !strings.HasPrefix(in.URL, "http://") {
		writeError(w, http.StatusBadRequest, "to answer by pressing a key, this server needs an https address on the internet in SIGNALSMESH_PUBLIC_URL")
		return
	}
	was, err := s.db.PhoneService(r.Context(), ws)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	same := err == nil && was.WorkspaceID == ws && was.Service.Account == in.Account && was.Service.Key == in.Key && was.Service.URL == in.URL
	if in.Token == "" && !same {
		writeError(w, http.StatusBadRequest, "the token is needed")
		return
	}
	if len(in.Token) > 200 {
		writeError(w, http.StatusBadRequest, "that is not a token")
		return
	}
	if in.Token != "" {
		if err := s.vault.Put(r.Context(), ws, phone.SecretName, in.Token); errors.Is(err, auth.ErrNoKey) {
			writeError(w, http.StatusConflict, err.Error())
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.db.PutPhoneService(r.Context(), ws, in.Service); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "phone.update", "workspace:"+ws, nil, in.Service)
	s.listCallLists(w, r, c)
}

func (s *Server) deletePhoneService(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "admin")
	if !ok {
		return
	}
	err := s.db.DeletePhoneService(r.Context(), ws)
	if err == nil {
		if err = s.db.DeleteSecret(r.Context(), ws, phone.SecretName); errors.Is(err, store.ErrNotFound) {
			err = nil
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, ws, "phone.delete", "workspace:"+ws, nil, nil)
	s.listCallLists(w, r, c)
}

func (s *Server) callListInput(w http.ResponseWriter, r *http.Request) (string, json.RawMessage, bool) {
	var in struct {
		Name string              `json:"name"`
		Spec engine.CallListSpec `json:"spec"`
	}
	if !decode(w, r, &in) {
		return "", nil, false
	}
	in.Name = strings.TrimSpace(in.Name)
	err := in.Spec.Validate()
	if in.Name == "" || len([]rune(in.Name)) > engine.MaxCallListName {
		err = fmt.Errorf("the list needs a name of at most %d characters", engine.MaxCallListName)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", nil, false
	}
	raw, _ := json.Marshal(in.Spec)
	return in.Name, raw, true
}

func (s *Server) saveCallList(w http.ResponseWriter, r *http.Request, c *caller, l store.CallList, code int, action string) {
	l, err := s.db.SaveCallList(r.Context(), l)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a call list with that name already exists")
		return
	}
	var v callListView
	if err == nil {
		v, err = s.callListView(r, c, l)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, l.WorkspaceID, action, "call-list:"+l.ID, nil, map[string]any{"name": l.Name, "spec": l.Spec})
	writeJSON(w, code, v)
}

func (s *Server) createCallList(w http.ResponseWriter, r *http.Request, c *caller) {
	ws, ok := s.memberOf(w, r, c, "editor")
	if !ok {
		return
	}
	if name, spec, ok := s.callListInput(w, r); ok {
		s.saveCallList(w, r, c, store.CallList{WorkspaceID: ws, Name: name, Spec: spec}, http.StatusCreated, "call-list.create")
	}
}

// loadCallList returns the list in the path to an editor of its workspace.
func (s *Server) loadCallList(w http.ResponseWriter, r *http.Request, c *caller) (store.CallList, bool) {
	l, err := s.db.GetCallList(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || err == nil && !c.visibleWorkspace(l.WorkspaceID) {
		writeError(w, http.StatusNotFound, "call list not found")
		return l, false
	} else if err != nil {
		s.fail(w, r, err)
		return l, false
	}
	if !c.can(l.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return l, false
	}
	return l, true
}

func (s *Server) updateCallList(w http.ResponseWriter, r *http.Request, c *caller) {
	l, ok := s.loadCallList(w, r, c)
	if !ok {
		return
	}
	name, spec, ok := s.callListInput(w, r)
	if !ok {
		return
	}
	if name != l.Name {
		rules, err := s.db.CallListRules(r.Context(), l)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if len(rules) > 0 {
			writeError(w, http.StatusConflict, "alarm rules use this list by its name, so it cannot be renamed; make a new one and choose it in the rules")
			return
		}
	}
	l.Name, l.Spec = name, spec
	s.saveCallList(w, r, c, l, http.StatusOK, "call-list.update")
}

func (s *Server) deleteCallList(w http.ResponseWriter, r *http.Request, c *caller) {
	l, ok := s.loadCallList(w, r, c)
	if !ok {
		return
	}
	if err := s.db.DeleteCallList(r.Context(), l.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, l.WorkspaceID, "call-list.delete", "call-list:"+l.ID, nil, map[string]any{"name": l.Name})
	w.WriteHeader(http.StatusNoContent)
}

// testCallList texts and calls one person of a list, to try it.
func (s *Server) testCallList(w http.ResponseWriter, r *http.Request, c *caller) {
	l, ok := s.loadCallList(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Phone string `json:"phone"`
	}
	if !decode(w, r, &in) {
		return
	}
	spec, err := engine.DecodeCallList(l.Spec)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	i := slices.IndexFunc(spec.People, func(p engine.CallPerson) bool { return p.Phone == in.Phone })
	if i < 0 {
		writeError(w, http.StatusBadRequest, "nobody on this list has that number; save the list first")
		return
	}
	if _, err := s.db.PhoneService(r.Context(), l.WorkspaceID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "no phone service is set up")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	if n, err := s.db.CountCallMessages(r.Context(), l.ID, now.Add(-time.Hour)); err != nil {
		s.fail(w, r, err)
		return
	} else if n >= spec.PerHour {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("the limit of %d texts and calls in an hour is reached", spec.PerHour))
		return
	}
	run, err := s.db.StartCallTest(r.Context(), l.ID, in.Phone, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, l.WorkspaceID, "call-list.test", "call-list:"+l.ID, nil, map[string]any{"name": spec.People[i].Name})
	writeJSON(w, http.StatusAccepted, map[string]any{"id": run.ID})
}

type callMessageView struct {
	Person   string     `json:"person"`
	Phone    string     `json:"phone"`
	Way      string     `json:"way"`
	Kind     string     `json:"kind"`
	Body     string     `json:"body"`
	Status   string     `json:"status"`
	Failed   bool       `json:"failed,omitempty"`
	Error    string     `json:"error,omitempty"`
	SentAt   *time.Time `json:"sentAt,omitempty"`
	Answered *time.Time `json:"answered,omitempty"`
}

type callRunView struct {
	ID        string            `json:"id"`
	ListID    string            `json:"listId"`
	ListName  string            `json:"listName"`
	Test      bool              `json:"test,omitempty"`
	StartedAt time.Time         `json:"startedAt"`
	State     string            `json:"state"`
	NextAt    *time.Time        `json:"nextAt,omitempty"` // when somebody else has their turn
	Next      string            `json:"next,omitempty"`   // who
	TakenBy   string            `json:"takenBy,omitempty"`
	TakenAt   *time.Time        `json:"takenAt,omitempty"`
	Note      string            `json:"note,omitempty"`
	Alarms    []string          `json:"alarms"`
	Messages  []callMessageView `json:"messages"`
}

func (s *Server) writeCallRuns(w http.ResponseWriter, r *http.Request, c *caller, runs []store.CallRun) {
	ctx := r.Context()
	ids := make([]string, len(runs))
	for i, x := range runs {
		ids[i] = x.ID
	}
	ms, err := s.db.CallMessages(ctx, ids...)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	alarms, err := s.db.CallRunAlarmIDs(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lists := map[string]store.CallList{}
	out := []callRunView{}
	for _, x := range runs {
		l, ok := lists[x.ListID]
		if !ok {
			if l, err = s.db.GetCallList(ctx, x.ListID); errors.Is(err, store.ErrNotFound) {
				continue // deleted just now
			} else if err != nil {
				s.fail(w, r, err)
				return
			}
			lists[x.ListID] = l
		}
		all := c.can(l.WorkspaceID, "editor")
		v := callRunView{ID: x.ID, ListID: x.ListID, ListName: l.Name, Test: x.Test != "", StartedAt: x.StartedAt, State: x.State, TakenBy: x.TakenBy, TakenAt: x.TakenAt,
			Note: x.Note, Alarms: []string{}, Messages: []callMessageView{}}
		if x.State == store.RunCalling && x.Test == "" {
			var spec engine.CallListSpec
			if json.Unmarshal(l.Spec, &spec) == nil && len(spec.People) > 0 && x.Turn < len(spec.People)*spec.Rounds {
				v.NextAt, v.Next = &x.NextAt, spec.People[x.Turn%len(spec.People)].Name
			}
		}
		// A text can name alarms of workspaces that the caller does not see.
		foreign := false
		for _, a := range alarms[x.ID] {
			if c.visibleWorkspace(a[1]) {
				v.Alarms = append(v.Alarms, a[0])
			} else {
				foreign = true
			}
		}
		for _, m := range ms {
			if m.RunID != x.ID {
				continue
			}
			mv := callMessageView{Person: m.Person, Phone: m.Phone, Way: m.Way, Kind: m.Kind, Body: m.Body, Status: m.Status, Failed: phone.Failed(m.Status), Error: m.Error, Answered: m.Answered}
			if m.SID != "" {
				mv.SentAt = &m.SentAt
			}
			if !all {
				mv.Phone = hidden(m.Phone)
			}
			if foreign {
				mv.Body = ""
			}
			v.Messages = append(v.Messages, mv)
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// callListRuns returns what a list did, newest first.
func (s *Server) callListRuns(w http.ResponseWriter, r *http.Request, c *caller) {
	l, ok := s.loadCallList(w, r, c)
	if !ok {
		return
	}
	runs, err := s.db.CallRuns(r.Context(), store.CallRunsFilter{List: l.ID, Limit: 20})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeCallRuns(w, r, c, runs)
}

// alarmCallRuns returns whom was told about the alarms of a workspace.
func (s *Server) alarmCallRuns(w http.ResponseWriter, r *http.Request, c *caller) {
	list, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	runs, err := s.db.CallRuns(r.Context(), store.CallRunsFilter{Workspaces: slices.DeleteFunc(list, func(id string) bool { return !c.visibleWorkspace(id) }), Limit: maxCallRuns})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeCallRuns(w, r, c, runs)
}

// keyPressed answers a call: the phone service sends which key somebody
// pressed, to an address that nobody else knows.
func (s *Server) keyPressed(w http.ResponseWriter, r *http.Request) {
	say := func(text string) {
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = io.WriteString(w, phone.Say(text))
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	form, ferr := url.ParseQuery(string(body))
	if err != nil || ferr != nil || s.eng == nil {
		writeError(w, http.StatusBadRequest, "not understood")
		return
	}
	m, err := s.db.CallMessageOf(r.Context(), r.PathValue("key"))
	if errors.Is(err, store.ErrNotFound) || err == nil && (m.Way != "call" || s.now().Sub(m.SentAt) > time.Hour) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if form.Get("Digits") != "1" {
		say("That was not 1. Nobody was told that you take care of it. Goodbye.")
		return
	}
	run, err := s.eng.AnswerCall(r.Context(), m, "phone call")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	switch {
	case err != nil || run.State == store.RunOver || run.State == store.RunCalling || run.State == store.RunNobody:
		say("It is over already. Goodbye.")
	case run.TakenBy != m.Person:
		say(cmp.Or(run.TakenBy, "Somebody") + " takes care of it already. Goodbye.")
	case run.Test != "":
		say("Thank you. The test worked. Goodbye.")
	default:
		say("Thank you. The others know that you take care of it. Goodbye.")
	}
}
