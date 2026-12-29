package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/tracker"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

const (
	maxTripPeriod = 49 * time.Hour      // two days, one of which may have 25 hours
	maxPassPeriod = 32 * 24 * time.Hour // a month
	maxPasses     = 5000
	trackSteps    = 3000
	// freshFor is how old a position may be for the vehicle to count as
	// moving.
	freshFor = 15 * time.Minute
)

// TrackerInfo says where trackers connect, for the page that explains it.
type TrackerInfo struct {
	Addr    string `json:"addr,omitempty"`
	TLSAddr string `json:"tlsAddr,omitempty"`
}

func (s *Server) vehicleRoutes(auth func(string, func(http.ResponseWriter, *http.Request, *caller))) {
	auth("GET /api/v1/vehicles", s.listVehicles)
	auth("GET /api/v1/devices/{id}/trips", s.listTrips)
	auth("PUT /api/v1/devices/{id}/tracker", s.putTracker)
	auth("DELETE /api/v1/devices/{id}/tracker", s.deleteTracker)
	auth("GET /api/v1/road-service", s.roadService)
	auth("GET /api/v1/road-service/{id}", s.roadPasses)
}

// What a vehicle is doing.
const (
	vehicleMoving  = "moving"
	vehicleStopped = "stopped" // with the engine on
	vehicleParked  = "parked"
	vehicleQuiet   = "quiet" // it sent nothing for longer than usual
	vehicleUnknown = "none"  // it never said where it is
)

type vehicleView struct {
	Device   deviceView      `json:"device"`
	Setup    json.RawMessage `json:"setup,omitempty"`   // for members only
	Problem  string          `json:"problem,omitempty"` // with the setup
	Tracker  *store.Tracker  `json:"tracker,omitempty"` // for members only
	State    string          `json:"state"`
	At       *time.Time      `json:"at,omitempty"`
	Lat      *float64        `json:"lat,omitempty"`
	Lon      *float64        `json:"lon,omitempty"`
	Speed    *float64        `json:"speed,omitempty"`
	Heading  *float64        `json:"heading,omitempty"`
	Ignition *bool           `json:"ignition,omitempty"`
	Plow     *bool           `json:"plow,omitempty"`
	Spread   *bool           `json:"spread,omitempty"`
	Rate     *float64        `json:"rate,omitempty"`
	Liquid   *float64        `json:"liquid,omitempty"`
	Material string          `json:"material,omitempty"`
}

// within returns the workspaces the caller is in, or of these only ?workspace=
// and those inside it. It writes the error if the caller is not in that one.
func (s *Server) within(w http.ResponseWriter, r *http.Request, c *caller) ([]string, bool) {
	all, err := s.visibleWorkspaces(r.Context(), c, "")
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	ws := r.URL.Query().Get("workspace")
	if ws == "" {
		return all, true
	}
	if !c.visibleWorkspace(ws) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return nil, false
	}
	return slices.DeleteFunc(all, func(id string) bool { return !slices.Contains(c.chain(id), ws) }), true
}

// listVehicles returns the vehicles of ?workspace= and those inside it, or
// all, with those shared with the caller.
func (s *Server) listVehicles(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	shared, err := s.sharedWith(ctx, c, "", model.KindDevice)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ids []string
	for id := range shared {
		ids = append(ids, id)
	}
	list, err := s.db.Vehicles(ctx, wss, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids = ids[:0]
	for _, v := range list {
		ids = append(ids, v.Device.ID)
	}
	latest, err := s.db.LatestOf(ctx, ids, vehicle.Streams)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	trackers, err := s.db.Trackers(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	gate, now := s.gate(c), s.now()
	out := []vehicleView{}
	for _, v := range list {
		member := c.visibleWorkspace(v.Device.OwnerWorkspace)
		if member && !slices.Contains(wss, v.Device.OwnerWorkspace) {
			continue // shared with a workspace it is not in, but not asked for
		}
		x := vehicleView{Device: deviceView{Resource: v.Device, Access: "owner"}}
		if member {
			x.Setup = v.Setup
			if _, err := vehicle.ParseSetup(v.Setup); err != nil {
				x.Problem = err.Error()
			}
			if t, ok := trackers[v.Device.ID]; ok {
				x.Tracker = &t
			}
		} else {
			x.Device.Access, x.Device.GrantID = "shared", shared[v.Device.ID]
		}
		streams := latest[v.Device.ID]
		for name, p := range streams {
			may := member
			if !may {
				if may, err = gate.allowed(ctx, v.Device, name, p.TS); err != nil {
					s.fail(w, r, err)
					return
				}
			}
			if !may || p.Bad() {
				delete(streams, name)
			}
		}
		x.tell(streams, now)
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "trackers": s.opts.Trackers})
}

// tell fills in what the latest values say.
func (x *vehicleView) tell(latest map[string]store.RawPoint, now time.Time) {
	x.State = vehicleUnknown
	lat, lon := latest[vehicle.Latitude], latest[vehicle.Longitude]
	if lat.Num == nil || lon.Num == nil || !model.OnEarth(*lat.Num, *lon.Num) {
		return
	}
	x.At, x.Lat, x.Lon = &lat.TS, lat.Num, lon.Num
	// Something else counts only if it is about as new as the position.
	var points []vehicle.Point
	for name, p := range latest {
		points = append(points, vehicle.Point{Time: p.TS, Stream: name, Num: p.Num, Text: p.Txt})
		if name != vehicle.Latitude && name != vehicle.Longitude && p.TS.After(lat.TS) {
			points[len(points)-1].Time = lat.TS
		}
		if name == vehicle.Longitude {
			points[len(points)-1].Time = lat.TS
		}
	}
	slices.SortFunc(points, func(a, b vehicle.Point) int { return a.Time.Compare(b.Time) })
	fixes := vehicle.Fixes(points, lat.TS)
	if len(fixes) == 0 {
		return
	}
	f := fixes[len(fixes)-1]
	x.Speed, x.Heading, x.Ignition = f.Speed, f.Heading, f.Ignition
	if latest[vehicle.PlowDown].TS != (time.Time{}) {
		x.Plow = &f.Plow
	}
	if latest[vehicle.SpreaderOn].TS != (time.Time{}) || latest[vehicle.Rate].TS != (time.Time{}) || latest[vehicle.LiquidRate].TS != (time.Time{}) {
		x.Spread = &f.Spread
	}
	x.Rate, x.Liquid, x.Material = f.Rate, f.Liquid, f.Material
	age := now.Sub(lat.TS)
	switch {
	case age > overview.QuietAfter(x.Device.Labels):
		x.State = vehicleQuiet
	case age <= freshFor && x.Speed != nil && *x.Speed >= vehicle.Driving:
		x.State = vehicleMoving
	case age <= freshFor && x.Ignition != nil && *x.Ignition:
		x.State = vehicleStopped
	default:
		x.State = vehicleParked
	}
}

// period reads ?from= and ?to=, the last day unless given.
func (s *Server) period(w http.ResponseWriter, r *http.Request, longest time.Duration, says string) (from, to time.Time, ok bool) {
	to = s.now().UTC()
	from = to.Add(-24 * time.Hour)
	for name, t := range map[string]*time.Time{"from": &from, "to": &to} {
		if v := r.URL.Query().Get(name); v != "" {
			var err error
			if *t, err = time.Parse(time.RFC3339, v); err != nil {
				writeError(w, http.StatusBadRequest, name+" must be RFC 3339")
				return from, to, false
			}
		}
	}
	if !to.After(from) || to.Sub(from) > longest {
		writeError(w, http.StatusBadRequest, "the period must end after it starts, and be at most "+says)
		return from, to, false
	}
	return from, to, true
}

// listTrips returns the trips of a vehicle in a period, and its track.
func (s *Server) listTrips(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, vehicle.Latitude)
	if !ok {
		return
	}
	from, to, ok := s.period(w, r, maxTripPeriod, "two days")
	if !ok {
		return
	}
	ctx := r.Context()
	since := dec.DataFrom
	var streams []string
	for _, name := range vehicle.Streams {
		dec, err := s.decide(ctx, c, d, access.PermReadData, name)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if dec.Allowed {
			streams = append(streams, name)
			if dec.DataFrom.After(since) {
				since = dec.DataFrom
			}
		}
	}
	if !slices.Contains(streams, vehicle.Longitude) {
		writeError(w, http.StatusForbidden, "where it was is not shared with you")
		return
	}
	if from.Before(since) {
		from = since
	}
	points := []vehicle.Point{}
	if to.After(from) {
		var err error
		if points, err = s.db.VehiclePoints(ctx, d.ID, streams, from, to); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if len(points) >= store.MaxRawPoints {
		writeError(w, http.StatusBadRequest, "there is too much in this period; choose a shorter one")
		return
	}
	// A share may not reach back to what was known before.
	points = slices.DeleteFunc(points, func(p vehicle.Point) bool { return p.Time.Before(since) })
	fixes := vehicle.Fixes(points, from)
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "trips": vehicle.Trips(fixes), "track": vehicle.Track(fixes, trackSteps)})
}

func (s *Server) putTracker(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	var in struct {
		IMEI string `json:"imei"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.IMEI = strings.Join(strings.Fields(in.IMEI), "")
	if !tracker.ValidIMEI(in.IMEI) {
		writeError(w, http.StatusBadRequest, "that is not an IMEI: it has 15 digits, and the last one checks the others")
		return
	}
	if err := s.db.SetTracker(r.Context(), d.ID, in.IMEI); errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "another device has this tracker already")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "tracker.set", "device:"+d.ID, nil, map[string]any{"imei": in.IMEI})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteTracker(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if !c.can(d.OwnerWorkspace, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	if err := s.db.DeleteTracker(r.Context(), d.ID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "it has no tracker")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, d.OwnerWorkspace, "tracker.delete", "device:"+d.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

type sums struct {
	Passes int `json:"passes"`
	vehicle.Done
}

func (x *sums) add(p store.RoadPass) {
	x.Passes++
	for _, r := range p.Plowed {
		x.PlowedKm += (r[1] - r[0]) / 1000
	}
	for _, r := range p.Treated {
		x.TreatedKm += (r[1] - r[0]) / 1000
	}
	if p.Kg != nil {
		x.Kg += *p.Kg
	}
	if p.Litres != nil {
		x.Litres += *p.Litres
	}
}

// roadService tells when each road of ?workspace= and those inside it was
// last plowed and treated, and how much was spread on it since ?from=.
func (s *Server) roadService(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, ok := s.within(w, r, c)
	if !ok {
		return
	}
	from, to, ok := s.period(w, r, engine.ServiceLook+time.Hour, "a week")
	if !ok {
		return
	}
	roads, err := s.db.Roads(ctx, nonNil(wss))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, len(roads))
	for i, x := range roads {
		ids[i] = x.Asset.ID
	}
	// The state is as of the end of the period.
	since := to.Add(-engine.ServiceLook)
	if from.Before(since) {
		since = from
	}
	passes, err := s.db.RoadPasses(ctx, ids, since, to, 1_000_000)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by := map[string][]store.RoadPass{}
	for _, p := range passes {
		by[p.Road] = append(by[p.Road], p)
	}
	names, err := s.vehicleNames(ctx, c, passes)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		Road    model.Resource  `json:"road"`
		Path    [][2]float64    `json:"path"`
		OneWay  bool            `json:"oneWay,omitempty"`
		Service vehicle.Service `json:"service"`
		// Since when all of it, in both directions, has been.
		PlowedAt    *time.Time `json:"plowedAt,omitempty"`
		TreatedAt   *time.Time `json:"treatedAt,omitempty"`
		Sums        sums       `json:"sums"` // of the period
		LastVehicle string     `json:"lastVehicle,omitempty"`
		LastPass    *time.Time `json:"lastPass,omitempty"`
	}
	out := []item{}
	var all sums
	for _, x := range roads {
		path := x.Corners()
		if path == nil {
			continue
		}
		road := &vehicle.Road{ID: x.Asset.ID, Path: path, OneWay: x.OneWay}
		if road.Length() < 1 {
			continue
		}
		it := item{Road: x.Asset, Path: path, OneWay: x.OneWay}
		mine := by[x.Asset.ID]
		plain := make([]vehicle.Pass, len(mine))
		for i, p := range mine {
			plain[i] = p.Pass
			if !p.End.Before(from) {
				it.Sums.add(p)
				all.add(p)
			}
		}
		it.Service = vehicle.ServiceOf(road, plain)
		if t := it.Service.Plowed(); !t.IsZero() {
			it.PlowedAt = &t
		}
		if t := it.Service.Treated(); !t.IsZero() {
			it.TreatedAt = &t
		}
		if len(mine) > 0 {
			it.LastVehicle, it.LastPass = names[mine[0].VehicleID], &mine[0].End
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "items": out, "sums": all})
}

// vehicleNames returns the names of the vehicles that made passes, of those
// the caller may see.
func (s *Server) vehicleNames(ctx context.Context, c *caller, passes []store.RoadPass) (map[string]string, error) {
	seen := map[string]bool{}
	var ids []string
	for _, p := range passes {
		if !seen[p.VehicleID] {
			seen[p.VehicleID] = true
			ids = append(ids, p.VehicleID)
		}
	}
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := s.db.Resources(ctx, ids)
	if err != nil {
		return nil, err
	}
	gate := s.gate(c)
	for _, d := range list {
		dec, err := gate.decide(ctx, access.Request{Resource: d, Permission: access.PermView})
		if err != nil {
			return nil, err
		}
		if dec.Allowed {
			out[d.ID] = d.Name
		}
	}
	return out, nil
}

// roadPasses lists the passes over a road in a period, the newest first.
func (s *Server) roadPasses(w http.ResponseWriter, r *http.Request, c *caller) {
	road, _, ok := s.loadResource(w, r, c, access.PermReadData, "")
	if !ok {
		return
	}
	if !c.visibleWorkspace(road.OwnerWorkspace) {
		writeError(w, http.StatusForbidden, "only members of the road's workspace see who served it")
		return
	}
	from, to, ok := s.period(w, r, maxPassPeriod, "a month")
	if !ok {
		return
	}
	passes, err := s.db.RoadPasses(r.Context(), []string{road.ID}, from, to, maxPasses+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	more := len(passes) > maxPasses
	passes = passes[:min(len(passes), maxPasses)]
	names, err := s.vehicleNames(r.Context(), c, passes)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		store.RoadPass
		Vehicle string `json:"vehicle,omitempty"`
	}
	out := make([]item, len(passes))
	for i, p := range passes {
		out[i] = item{p, names[p.VehicleID]}
		if out[i].Vehicle == "" {
			out[i].VehicleID = ""
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "items": out, "more": more})
}
