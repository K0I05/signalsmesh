package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/signalperf"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	maxSignalLog    = 32 << 20       // bytes in one request
	maxSignalPeriod = 24 * time.Hour // in one report
)

// deviceSignalEvents takes part of a traffic signal's log from the device.
func (s *Server) deviceSignalEvents(w http.ResponseWriter, r *http.Request, d model.Resource) {
	s.receiveSignalEvents(w, r, d)
}

// uploadSignalEvents adds a log file by hand.
func (s *Server) uploadSignalEvents(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.loadDevice(w, r, c, access.PermManage)
	if !ok {
		return
	}
	if n, ok := s.receiveSignalEvents(w, r, d); ok {
		s.audit(r, c, d.OwnerWorkspace, "signal_events.upload", "device:"+d.ID, nil, map[string]any{"added": n})
	}
}

// receiveSignalEvents stores a log in CSV: time, event code and parameter.
// ?timezone= is that of times that don't say theirs, UTC unless given.
func (s *Server) receiveSignalEvents(w http.ResponseWriter, r *http.Request, d model.Resource) (int, bool) {
	refuse := func(code int, msg string) (int, bool) {
		writeError(w, code, msg)
		return 0, false
	}
	loc, err := time.LoadLocation(r.URL.Query().Get("timezone"))
	if err != nil {
		return refuse(http.StatusBadRequest, "timezone must be a name like America/Halifax")
	}
	events, err := signalperf.ParseCSV(http.MaxBytesReader(w, r.Body, maxSignalLog), loc)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refuse(http.StatusRequestEntityTooLarge, "a log is at most 32 MiB; send it in parts")
	} else if err != nil {
		return refuse(http.StatusBadRequest, err.Error())
	}
	now := s.now()
	first, last := events[0].Time, events[0].Time
	for _, e := range events {
		if e.Time.Before(first) {
			first = e.Time
		}
		if e.Time.After(last) {
			last = e.Time
		}
	}
	if first.Year() < 2000 || last.After(now.Add(24*time.Hour)) {
		return refuse(http.StatusBadRequest, "the log has times in the future or before 2000; check the signal's clock")
	}
	n, err := s.db.AddSignalEvents(r.Context(), d, events, now)
	var quota *store.QuotaError
	if errors.As(err, &quota) {
		return refuse(http.StatusTooManyRequests, quota.Msg)
	} else if err != nil {
		s.fail(w, r, err)
		return 0, false
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"events": len(events), "added": n, "from": first.UTC(), "to": last.UTC()})
	return n, true
}

// signalPerformance reports on a period of a signal's log, with the cycles
// of one phase if ?phase= names it.
func (s *Server) signalPerformance(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, store.SignalStream)
	if !ok {
		return
	}
	q := r.URL.Query()
	to := s.now()
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "to must be RFC 3339")
			return
		}
	}
	from := to.Add(-time.Hour)
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			writeError(w, http.StatusBadRequest, "from must be RFC 3339")
			return
		}
	}
	phase := 0
	if v := q.Get("phase"); v != "" {
		if phase, err = strconv.Atoi(v); err != nil || phase < 1 || phase > 255 {
			writeError(w, http.StatusBadRequest, "phase must be 1 to 255")
			return
		}
	}
	if from.Before(dec.DataFrom) {
		from = dec.DataFrom
	}
	from, to = from.UTC().Truncate(time.Second), to.UTC().Truncate(time.Second)
	if !to.After(from) || to.Sub(from) > maxSignalPeriod+time.Hour { // a day may have 25 hours
		writeError(w, http.StatusBadRequest, "the period must end after it starts, and be at most a day")
		return
	}
	setup, err := s.db.SignalSetup(r.Context(), d.ID)
	problem := ""
	var invalid *store.InvalidError
	if errors.As(err, &invalid) {
		problem = invalid.Msg
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	// A share may not reach back to the events before.
	since := from.Add(-signalperf.Lead)
	if since.Before(dec.DataFrom) {
		since = dec.DataFrom
	}
	events, err := s.db.SignalEvents(r.Context(), d.ID, since, to.Add(signalperf.Lead))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		signalperf.Report
		Setup   []signalperf.Detector `json:"setup"`
		Problem string                `json:"problem,omitempty"`
	}{signalperf.Analyze(events, from, to, setup, phase), nonNil(setup.Detectors), problem})
}

// listSignals returns the signals with a log, each summed up over the last
// 24 hours that are worked out.
func (s *Server) listSignals(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	wss, err := s.visibleWorkspaces(ctx, c, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	shared, err := s.sharedWith(ctx, c, "", model.KindDevice)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]string, 0, len(shared))
	for id := range shared {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	from := s.now().Add(-25 * time.Hour)
	list, err := s.db.Signals(ctx, wss, ids, from)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		Device   deviceView         `json:"device"`
		LastAt   time.Time          `json:"lastAt"`
		Recorded float64            `json:"recorded"`
		Phases   []signalperf.Phase `json:"phases"`
	}
	out := []item{}
	gate := &streamGate{s: s, c: c, grants: map[string][]access.Grant{}}
	for _, x := range list {
		// The sums reach back a day, so a share has to as well.
		ok, err := gate.allowed(ctx, x.Device, store.SignalStream, from)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !ok {
			if ok, err = gate.allowed(ctx, x.Device, store.SignalStream, s.now()); err != nil {
				s.fail(w, r, err)
				return
			} else if !ok {
				continue
			}
			x.Recorded, x.Phases = 0, []signalperf.Phase{}
		}
		it := item{Device: deviceView{Resource: x.Device, Access: "owner"}, LastAt: x.LastAt, Recorded: x.Recorded, Phases: x.Phases}
		if !c.visibleWorkspace(x.Device.OwnerWorkspace) {
			it.Device.Access, it.Device.GrantID = "shared", shared[x.Device.ID]
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
