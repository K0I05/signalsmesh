package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/images"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	// maxFloorPicture is the largest drawing of a floor.
	maxFloorPicture = 4 << 20
	// roomFresh is how old the temperature of a room may be.
	roomFresh = time.Hour
	// askLasts is how long a request waits for an answer.
	askLasts = 24 * time.Hour
	// maxAskFor is how long a changed setpoint can last before it goes back.
	maxAskFor = 31 * 24 * time.Hour
)

func (s *Server) floorRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/buildings/{id}/floors", s.listFloors)
	auth("POST /api/v1/buildings/{id}/floors", s.putFloor)
	auth("PUT /api/v1/buildings/{id}/floors/{floor}", s.putFloor)
	auth("DELETE /api/v1/buildings/{id}/floors/{floor}", s.deleteFloor)
	auth("GET /api/v1/buildings/{id}/floors/{floor}/picture", s.floorPicture)
	auth("PUT /api/v1/buildings/{id}/floors/{floor}/picture", s.putFloorPicture)
	auth("DELETE /api/v1/buildings/{id}/floors/{floor}/picture", s.putFloorPicture)
	auth("POST /api/v1/buildings/{id}/setpoints", s.askSetpoint)
}

// roomView is a room with what is known about it now.
type roomView struct {
	building.Room
	Temperature *float64   `json:"temperature,omitempty"`
	At          *time.Time `json:"at,omitempty"`
	Old         bool       `json:"old,omitempty"` // it says nothing about now
	Set         *float64   `json:"set,omitempty"` // the setpoint now
	CO2         *float64   `json:"co2,omitempty"` // ppm, if it is not old
	Alarm       string     `json:"alarm,omitempty"`
	// Asked is a change of the setpoint that waits, and Changed one that is
	// in effect until it goes back.
	Asked   *approvalView `json:"asked,omitempty"`
	Changed *approvalView `json:"changed,omitempty"`
}

type floorView struct {
	store.Floor
	Rooms []roomView `json:"rooms"`
}

// listFloors returns the floors of a building with their rooms as they are now,
// or as they were ?at= a time.
func (s *Server) listFloors(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	floors, err := s.db.Floors(ctx, d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	devices, err := s.roomDevices(r, d, floors)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ids, streams []string
	for id := range devices {
		ids = append(ids, id)
	}
	for _, f := range floors {
		for _, q := range f.Rooms {
			if q.Inside != nil {
				streams = append(streams, q.Inside.Stream)
			}
			if q.Setpoint != nil {
				streams = append(streams, q.Setpoint.Stream)
			}
			if p := q.AirFrom(); p != nil {
				streams = append(streams, p.Stream)
			}
		}
	}
	at, ok := s.moment(w, r)
	if !ok {
		return
	}
	past := !at.IsZero()
	var latest map[string]map[string]store.Point
	if past {
		latest, err = s.db.LatestThen(ctx, nonNil(ids), nonNil(streams), at)
	} else {
		latest, err = s.db.LatestMany(ctx, nonNil(ids), nonNil(streams))
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	alarms, err := s.alarmsOn(ctx, ids, at)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var asked []store.Approval
	if !past {
		if asked, err = s.db.AskedAbout(ctx, nonNil(ids), s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	worst := map[string]string{}
	for _, a := range alarms {
		if c.visibleWorkspace(a.WorkspaceID) && a.Shelved == nil && severityRank(a.Severity) > severityRank(worst[a.ResourceID]) {
			worst[a.ResourceID] = a.Severity
		}
	}
	seen := map[string]bool{}
	now := s.orNow(at)
	out := make([]floorView, len(floors))
	for i, f := range floors {
		out[i] = floorView{Floor: f, Rooms: []roomView{}}
		for _, q := range f.Rooms {
			v := roomView{Room: q}
			if p := q.Inside; p != nil {
				if _, ok := devices[p.Device]; ok {
					v.Alarm = worst[p.Device]
				}
				if t := latest[p.Device][p.Stream]; numOf(t) != nil && (t.Mark == nil || *t.Mark != quality.Bad) {
					v.Temperature, v.At, v.Old = numOf(t), &t.TS, now.Sub(t.TS) > roomFresh
				}
			}
			if p := q.AirFrom(); p != nil {
				if severityRank(worst[p.Device]) > severityRank(v.Alarm) {
					v.Alarm = worst[p.Device]
				}
				if t := latest[p.Device][p.Stream]; numOf(t) != nil && (t.Mark == nil || *t.Mark != quality.Bad) && now.Sub(t.TS) <= roomFresh {
					v.CO2 = numOf(t)
				}
			}
			if p := q.Setpoint; p != nil {
				if severityRank(worst[p.Device]) > severityRank(v.Alarm) {
					v.Alarm = worst[p.Device]
				}
				if t := latest[p.Device][p.Stream]; numOf(t) != nil {
					v.Set = numOf(t)
				}
				for _, a := range asked {
					if a.WorkspaceID != d.OwnerWorkspace || !about(a, p.Point) {
						continue
					}
					av := approvalView{Approval: a}
					if av.CanDecide, err = s.mayDecide(ctx, c, a, seen); err != nil {
						s.fail(w, r, err)
						return
					}
					if a.Status == store.ApprovalPending {
						av.own(c)
						v.Asked = &av
					} else {
						v.Changed = &av
					}
				}
			}
			out[i].Rooms = append(out[i].Rooms, v)
		}
	}
	inUse := false
	if setup, err := building.ParseSetup(x.Setup); err == nil {
		_, inUse, _, _ = setup.Now(now)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "inUse": inUse, "canEdit": !past && c.can(d.OwnerWorkspace, "editor")})
}

// numOf is the number in a reading, nil if it is none.
func numOf(p store.Point) *float64 {
	if v, ok := p.Value.(float64); ok {
		return &v
	}
	return nil
}

// about reports whether an approval changes a stream of a device.
func about(a store.Approval, p building.Point) bool {
	var to struct{ Stream string }
	params := a.Params
	if len(a.SentParams) > 0 {
		params = a.SentParams
	}
	return json.Unmarshal(params, &to) == nil && to.Stream == p.Stream && slices.ContainsFunc(a.Targets, func(t store.ApprovalTarget) bool { return t.ID == p.Device })
}

// roomDevices returns the devices of some floors that belong to the
// workspace of the building or one inside it.
func (s *Server) roomDevices(r *http.Request, d model.Resource, floors []store.Floor) (map[string]model.Resource, error) {
	below, err := s.db.Descendants(r.Context(), d.OwnerWorkspace)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, f := range floors {
		for _, q := range f.Rooms {
			if q.Inside != nil {
				ids = append(ids, q.Inside.Device)
			}
			if q.Setpoint != nil {
				ids = append(ids, q.Setpoint.Device)
			}
			if q.Air != nil {
				ids = append(ids, q.Air.Device)
			}
		}
	}
	all, err := s.db.Resources(r.Context(), ids)
	for id, x := range all {
		if x.Kind != model.KindDevice || !slices.Contains(below, x.OwnerWorkspace) {
			delete(all, id)
		}
	}
	return all, err
}

// editedBuilding returns the building in the path to its editors.
func (s *Server) editedBuilding(w http.ResponseWriter, r *http.Request, c *caller) (model.Resource, bool) {
	d, _, ok := s.ownBuilding(w, r, c)
	if ok && !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "only editors change the floors of a building")
		return d, false
	}
	return d, ok
}

// putFloor adds a floor, or changes the one in the path.
func (s *Server) putFloor(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.editedBuilding(w, r, c)
	if !ok {
		return
	}
	var f building.Floor
	if !decode(w, r, &f) {
		return
	}
	if err := f.Check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mine, err := s.roomDevices(r, d, []store.Floor{{Floor: f}})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, q := range f.Rooms {
		_, a := mine[pointDevice(q.Inside)]
		b := true
		if q.Setpoint != nil {
			_, b = mine[q.Setpoint.Device]
		}
		_, air := mine[pointDevice(q.Air)]
		if q.Inside != nil && !a || q.Air != nil && !air || !b {
			writeError(w, http.StatusBadRequest, q.Name+": its device is not in the workspace of this building")
			return
		}
	}
	id, code := r.PathValue("floor"), http.StatusOK
	if id == "" {
		code = http.StatusCreated
		id, err = s.db.AddFloor(r.Context(), d.ID, f)
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, fmt.Sprintf("a building has at most %d floors", building.MaxFloors))
			return
		}
	} else {
		err = s.db.SetFloor(r.Context(), d.ID, id, f)
	}
	if !s.floorDone(w, r, err) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "building.floor", "asset:"+d.ID, nil, map[string]any{"floor": f.Name, "rooms": len(f.Rooms)})
	writeJSON(w, code, map[string]any{"id": id})
}

func pointDevice(p *building.Point) string {
	if p == nil {
		return ""
	}
	return p.Device
}

func (s *Server) floorDone(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "floor not found")
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

func (s *Server) deleteFloor(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.editedBuilding(w, r, c)
	if !ok || !s.floorDone(w, r, s.db.DeleteFloor(r.Context(), d.ID, r.PathValue("floor"))) {
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "building.floor.delete", "asset:"+d.ID, nil, map[string]any{"floor": r.PathValue("floor")})
	w.WriteHeader(http.StatusNoContent)
}

// putFloorPicture replaces the drawing of a floor, or removes it.
func (s *Server) putFloorPicture(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.editedBuilding(w, r, c)
	if !ok {
		return
	}
	var pic *images.Picture
	if r.Method == http.MethodPut {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFloorPicture+1))
		if err != nil || len(data) > maxFloorPicture {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a drawing is at most %d MiB", maxFloorPicture>>20))
			return
		}
		p, err := images.Parse(data)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		pic = &p
	}
	if s.floorDone(w, r, s.db.SetFloorPicture(r.Context(), d.ID, r.PathValue("floor"), pic, s.now())) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) floorPicture(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	data, kind, err := s.db.FloorPicture(r.Context(), d.ID, r.PathValue("floor"))
	if !s.floorDone(w, r, err) {
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}

// askSetpoint proposes another setpoint for a room. Every member of the
// workspace can: nothing is sent until somebody who may send commands to the
// device approves it.
func (s *Server) askSetpoint(w http.ResponseWriter, r *http.Request, c *caller) {
	d, x, ok := s.ownBuilding(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Floor  string     `json:"floor"`
		Room   string     `json:"room"`
		Value  *float64   `json:"value"`
		Until  *time.Time `json:"until"`
		Reason string     `json:"reason"`
	}
	if !decode(w, r, &in) || !checkReason(w, &in.Reason) {
		return
	}
	ctx, now := r.Context(), s.now().UTC().Truncate(time.Microsecond)
	setup, err := building.ParseSetup(x.Setup)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	floors, err := s.db.Floors(ctx, d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var room *building.Room
	for i, f := range floors {
		if j := slices.IndexFunc(f.Rooms, func(q building.Room) bool { return f.ID == in.Floor && q.Name == in.Room }); j >= 0 {
			room = &floors[i].Rooms[j]
		}
	}
	if room == nil || room.Setpoint == nil {
		writeError(w, http.StatusNotFound, "there is no such room with a setpoint")
		return
	}
	p := *room.Setpoint
	switch {
	case in.Value == nil || !(*in.Value >= p.Min && *in.Value <= p.Max):
		writeError(w, http.StatusBadRequest, fmt.Sprintf("%s can be set from %g to %g °C", room.Name, p.Min, p.Max))
		return
	case in.Until != nil && (in.Until.Before(now.Add(10*time.Minute)) || in.Until.After(now.Add(maxAskFor))):
		writeError(w, http.StatusBadRequest, "until is at least 10 minutes from now, and at most 31 days")
		return
	}
	devices, err := s.roomDevices(r, d, floors)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	device, ok := devices[p.Device]
	if !ok {
		writeError(w, http.StatusConflict, "the device of this setpoint is gone")
		return
	}
	write := func(v float64) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"stream": p.Stream, "value": v})
		return b
	}
	params := write(*in.Value)
	if _, err := s.checkCommand(ctx, device, "write", params, ""); !s.valid(w, r, err) {
		return
	}
	latest, err := s.db.LatestOf(ctx, []string{p.Device}, []string{p.Stream})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	values := map[string]any{}
	back := p.Usual
	if t, ok := latest[p.Device][p.Stream]; ok && t.Num != nil {
		values["set to"] = *t.Num
		if back == nil {
			back = t.Num
		}
	}
	a := store.Approval{WorkspaceID: d.OwnerWorkspace, AutomationName: "Setpoint of " + room.Name, ResourceID: &d.ID, ResourceName: d.Name, Note: in.Reason, Command: "write", Params: params,
		TTL: 15 * time.Minute, Targets: []store.ApprovalTarget{{ID: device.ID, Name: device.Name}}, CreatedAt: now, ExpiresAt: now.Add(askLasts), AskedBy: &c.user.ID, AskedByName: c.user.Email, Second: !setup.Alone}
	if in.Until != nil {
		until := in.Until.UTC()
		if p.Usual == nil {
			// What an earlier change goes back to, and not that change.
			earlier, err := s.db.AskedAbout(ctx, []string{p.Device}, now)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			for _, e := range earlier {
				var was struct{ Value *float64 }
				if e.Status != store.ApprovalPending && about(e, p.Point) && json.Unmarshal(e.Undo, &was) == nil && was.Value != nil {
					back = was.Value
				}
			}
		}
		if back == nil {
			writeError(w, http.StatusConflict, "nothing says what this setpoint is now, so it can't go back later: give the room a usual setpoint, or leave out until")
			return
		}
		a.Undo, a.BackAt = write(*back), &until
		if until.Before(a.ExpiresAt) {
			a.ExpiresAt = until
		}
	}
	a.Values, _ = json.Marshal(values)
	out, err := s.db.Ask(ctx, a, p.Stream)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a change of this setpoint already waits for an answer")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "approval.ask", "approval:"+out.ID, nil, map[string]any{"room": room.Name, "device": device.ID, "params": params, "until": in.Until, "reason": strings.TrimSpace(in.Reason)})
	v := approvalView{Approval: out}
	if v.CanDecide, err = s.mayDecide(ctx, c, out, map[string]bool{}); err != nil {
		s.fail(w, r, err)
		return
	}
	v.own(c)
	writeJSON(w, http.StatusCreated, v)
}
