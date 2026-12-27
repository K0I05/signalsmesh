package api

import (
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	maxNote  = 500                 // characters of a reason or a note on a tag
	maxShelf = 7 * 24 * time.Hour  // a longer one is a rule to change instead
	maxLog   = 31 * 24 * time.Hour // of the operator log in one request
)

func (s *Server) operationRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("POST /api/v1/alarms/{id}/ack", s.ackAlarm)
	auth("POST /api/v1/alarms/{id}/shelve", s.shelveAlarm)
	auth("GET /api/v1/workspaces/{id}/shelves", s.listShelves)
	auth("DELETE /api/v1/shelves/{id}", s.unshelve)
	auth("GET /api/v1/devices/{id}/control", s.deviceControl)
	auth("POST /api/v1/devices/{id}/tags", s.addTag)
	auth("GET /api/v1/workspaces/{id}/tags", s.listTags)
	auth("POST /api/v1/tags/{id}/remove", s.removeTag)
	auth("GET /api/v1/workspaces/{id}/log", s.operatorLog)
	auth("GET /api/v1/workspaces/{id}/log.csv", s.operatorLogCSV)
	auth("POST /api/v1/workspaces/{id}/log", s.writeOperatorLog)
}

// note checks a reason or note of a person.
func note(what, text string, required bool) (string, error) {
	text = strings.TrimSpace(text)
	if required && text == "" {
		return "", invalid("%s is needed", what)
	}
	if len([]rune(text)) > maxNote {
		return "", invalid("%s is at most %d characters", what, maxNote)
	}
	return text, nil
}

// tree returns the workspace in the path, with ?below=true also those inside
// it. It answers the request itself when the caller may not see it.
func (s *Server) tree(w http.ResponseWriter, r *http.Request, c *caller) ([]string, bool) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return nil, false
	}
	if r.URL.Query().Get("below") != "true" {
		return []string{id}, true
	}
	list, err := s.db.Descendants(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return list, true
}

// loadAlarm returns the alarm in the path to an editor of its workspace.
func (s *Server) loadAlarm(w http.ResponseWriter, r *http.Request, c *caller) (store.Alarm, bool) {
	a, err := s.db.GetAlarm(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(a.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "alarm not found")
		return a, false
	} else if err != nil {
		s.fail(w, r, err)
		return a, false
	}
	if !c.can(a.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return a, false
	}
	return a, true
}

// ackAlarm needs the editor role; viewers can see alarms but not ack them. A
// note is optional, and so is the body.
func (s *Server) ackAlarm(w http.ResponseWriter, r *http.Request, c *caller) {
	a, ok := s.loadAlarm(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if !decodeOptional(w, r, &in) {
		return
	}
	text, err := note("the note", in.Note, false)
	if !s.valid(w, r, err) {
		return
	}
	out, err := s.db.AckAlarm(r.Context(), a.ID, c.user.ID, text, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.lookout.forget()
	s.audit(r, c, a.WorkspaceID, "alarm.ack", "alarm:"+a.ID, nil, nil)
	writeJSON(w, http.StatusOK, out)
}

// shelveAlarm sets an open alarm aside for a while, with whatever its rule
// raises on that device until then.
func (s *Server) shelveAlarm(w http.ResponseWriter, r *http.Request, c *caller) {
	a, ok := s.loadAlarm(w, r, c)
	if !ok {
		return
	}
	var in struct {
		For    string `json:"for"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	reason, err := note("a reason", in.Reason, true)
	if !s.valid(w, r, err) {
		return
	}
	d, err := time.ParseDuration(in.For)
	if err != nil || d < time.Minute || d > maxShelf {
		writeError(w, http.StatusBadRequest, "for is a duration from 1m to 168h")
		return
	}
	if a.ClearedAt != nil {
		writeError(w, http.StatusConflict, "this alarm is over already")
		return
	}
	now := s.now().UTC()
	out, err := s.db.ShelveAlarm(r.Context(), a, now.Add(d), reason, c.user.Email, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, a.WorkspaceID, "alarm.shelve", "alarm:"+a.ID, nil, map[string]any{"rule": a.RuleName, "device": a.ResourceName, "for": in.For, "reason": reason})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listShelves(w http.ResponseWriter, r *http.Request, c *caller) {
	tree, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.Shelves(r.Context(), tree, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) unshelve(w http.ResponseWriter, r *http.Request, c *caller) {
	x, err := s.db.GetShelf(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !c.visibleWorkspace(x.WorkspaceID)) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.can(x.WorkspaceID, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	if err := s.db.Unshelve(r.Context(), x, c.user.Email, s.now().UTC()); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, x.WorkspaceID, "alarm.unshelve", "device:"+x.ResourceID, nil, map[string]any{"rule": x.RuleName})
	w.WriteHeader(http.StatusNoContent)
}

// tagView is a tag as the caller sees it.
type tagView struct {
	store.Tag
	CanRemove bool `json:"canRemove"`
}

// mayRemove: whoever hung a tag takes it off, or else an admin of the
// workspace that owns the device.
func (c *caller) mayRemove(t store.Tag, owner string) bool {
	return t.SetByID != nil && *t.SetByID == c.user.ID || c.can(owner, "admin")
}

// deviceControl says what stands in the way of commands to a device: its tags
// and, for those who may send any, its interlocks.
func (s *Server) deviceControl(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermView, "")
	if !ok {
		return
	}
	tags, err := s.db.TagsOn(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	may, err := s.decide(r.Context(), c, d, access.PermCommand, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	seen := []tagView{}
	for _, t := range tags {
		seen = append(seen, tagView{t, may.Allowed && c.mayRemove(t, d.OwnerWorkspace)})
	}
	locks := []store.InterlockState{}
	if may.Allowed {
		if locks, err = s.db.Interlocks(r.Context(), d); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"canCommand": may.Allowed, "tags": seen, "interlocks": locks})
}

// addTag hangs a tag on a device. Whoever may send it commands may do so.
func (s *Server) addTag(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermCommand, "")
	if !ok {
		return
	}
	var in struct {
		Kind string `json:"kind"`
		Note string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	if d.Kind != model.KindDevice {
		writeError(w, http.StatusBadRequest, "only devices take tags")
		return
	}
	if in.Kind != store.TagStop && in.Kind != store.TagCaution {
		writeError(w, http.StatusBadRequest, "kind is stop or caution")
		return
	}
	text, err := note("a note", in.Note, true)
	if !s.valid(w, r, err) {
		return
	}
	have, err := s.db.TagsOn(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(have) >= 20 {
		writeError(w, http.StatusBadRequest, "a device has at most 20 tags")
		return
	}
	t, stopped, err := s.db.AddTag(r.Context(), store.Tag{DeviceID: d.ID, Kind: in.Kind, Note: text, SetByID: &c.user.ID, SetBy: c.user.Email, SetAt: s.now().UTC()})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "device.tag", "device:"+d.ID, nil, map[string]any{"kind": t.Kind, "note": t.Note, "cancelled": stopped})
	writeJSON(w, http.StatusCreated, map[string]any{"tag": tagView{t, true}, "cancelled": stopped})
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request, c *caller) {
	tree, ok := s.tree(w, r, c)
	if !ok {
		return
	}
	list, err := s.db.TagsIn(r.Context(), tree)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}

func (s *Server) removeTag(w http.ResponseWriter, r *http.Request, c *caller) {
	t, err := s.db.GetTag(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	r.SetPathValue("id", t.DeviceID)
	d, _, ok := s.loadResource(w, r, c, access.PermCommand, "")
	if !ok {
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if !decodeOptional(w, r, &in) {
		return
	}
	text, err := note("the note", in.Note, false)
	if !s.valid(w, r, err) {
		return
	}
	if !c.mayRemove(t, d.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only "+t.SetBy+" or an admin of its workspace takes this tag off")
		return
	}
	if err := s.db.RemoveTag(r.Context(), t, text, c.user.Email, s.now().UTC()); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "device.untag", "device:"+d.ID, nil, map[string]any{"kind": t.Kind, "note": t.Note, "setBy": t.SetBy})
	w.WriteHeader(http.StatusNoContent)
}

// logQuery reads what part of the operator log is asked for.
func (s *Server) logQuery(w http.ResponseWriter, r *http.Request, c *caller) (store.LogQuery, bool) {
	q := r.URL.Query()
	tree, ok := s.tree(w, r, c)
	if !ok {
		return store.LogQuery{}, false
	}
	now := s.now().UTC()
	out := store.LogQuery{Workspaces: tree, From: now.Add(-24 * time.Hour), To: now.Add(time.Minute), DeviceID: q.Get("device"), Text: q.Get("q"), After: q.Get("after"), Limit: 200}
	fail := func(msg string) (store.LogQuery, bool) {
		writeError(w, http.StatusBadRequest, msg)
		return out, false
	}
	if t := q.Get("to"); t != "" {
		at, err := time.Parse(time.RFC3339, t)
		if err != nil {
			return fail("to is a time like 2026-05-01T06:00:00Z")
		}
		out.To, out.From = at, at.Add(-24*time.Hour)
	}
	if t := q.Get("from"); t != "" {
		at, err := time.Parse(time.RFC3339, t)
		if err != nil {
			return fail("from is a time like 2026-05-01T06:00:00Z")
		}
		out.From = at
	}
	if !out.From.Before(out.To) || out.To.Sub(out.From) > maxLog+time.Hour {
		return fail("the log is read for up to 31 days at a time")
	}
	if k := q.Get("kind"); k != "" {
		out.Kinds = strings.Split(k, ",")
		for _, k := range out.Kinds {
			if !slices.Contains(store.OperatorLogKinds, k) {
				return fail("kind is one or more of " + strings.Join(store.OperatorLogKinds, ", "))
			}
		}
	}
	if len(out.Text) > 200 {
		return fail("q is at most 200 characters")
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 1000 {
		out.Limit = n
	}
	return out, true
}

// operatorLog returns what happened in a workspace and what people did about
// it, the newest first: alarms, commands, tags, shelves and notes.
func (s *Server) operatorLog(w http.ResponseWriter, r *http.Request, c *caller) {
	q, ok := s.logQuery(w, r, c)
	if !ok {
		return
	}
	list, next, err := s.db.OperatorLog(r.Context(), q)
	if !s.valid(w, r, err) {
		return
	}
	last, err := s.db.LastHandover(r.Context(), q.Workspaces, s.now().UTC())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list), "next": next, "handover": last})
}

// operatorLogCSV is the same as a file, up to 20,000 entries.
func (s *Server) operatorLogCSV(w http.ResponseWriter, r *http.Request, c *caller) {
	q, ok := s.logQuery(w, r, c)
	if !ok {
		return
	}
	q.Limit = 20000
	list, _, err := s.db.OperatorLog(r.Context(), q)
	if !s.valid(w, r, err) {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="operator-log.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write([]string{"time", "workspace", "kind", "device", "by", "status", "severity", "text"})
	for _, l := range list {
		_ = out.Write([]string{l.At.UTC().Format(time.RFC3339), plainCell(l.WorkspaceName), l.Kind, plainCell(l.DeviceName), plainCell(l.By), l.Status, l.Severity, plainCell(l.Text)})
	}
	out.Flush()
}

// plainCell keeps a spreadsheet from taking what somebody wrote for a formula.
func plainCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// writeOperatorLog adds a note, or a note for the next shift.
func (s *Server) writeOperatorLog(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if !c.can(id, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		Text     string `json:"text"`
		Handover bool   `json:"handover"`
		DeviceID string `json:"deviceId"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || len([]rune(in.Text)) > 4000 {
		writeError(w, http.StatusBadRequest, "a note has 1 to 4000 characters")
		return
	}
	name := ""
	if in.DeviceID != "" {
		d, err := s.db.GetResource(r.Context(), in.DeviceID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		if err != nil || d.OwnerWorkspace != id {
			writeError(w, http.StatusBadRequest, "the device is not in this workspace")
			return
		}
		name = d.Name
	}
	kind := store.LogNoteText
	if in.Handover {
		kind = store.LogHandover
	}
	if err := s.db.WriteLog(r.Context(), id, in.DeviceID, name, kind, in.Text, c.user.Email, s.now().UTC()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeOptional reads a JSON body that may be empty.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return true
	}
	r.Body = io.NopCloser(strings.NewReader(string(b)))
	return decode(w, r, v)
}
