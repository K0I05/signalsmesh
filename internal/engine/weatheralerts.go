package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

const (
	// alertEvery is how often the services are asked, and how often places are
	// held against the alerts when nothing else changed.
	alertEvery = time.Minute
	// alertStale is how old the last list may be until people are told that
	// alerts may be missing.
	alertStale = 10 * time.Minute
	// alertBeat is how often the streams of a place are written again. What
	// reads them takes values up to 15 minutes old.
	alertBeat = 10 * time.Minute
	// zoneRound is how many areas of the US service are read in one round, and
	// zoneTime for how long. The next round, some seconds later, goes on.
	zoneRound = 200
	zoneTime  = 20 * time.Second
	zoneSlots = 4
	zoneAge   = 90 * 24 * time.Hour
	// alertKeep is for how long alerts that are over are kept.
	alertKeep = 30 * 24 * time.Hour
	// alertCalm is how long an alert must be gone until people hear that it is
	// over: an update may come a little after what it replaces went.
	alertCalm = 5 * time.Minute

	matchSource = "match"
	managedWx   = "weather-alert|"
)

// The streams of a place that alerts act for.
const (
	streamAlertLevel   = "weather_alert.level"          // 0 none to 4 extreme, of the worst one
	streamAlertCount   = "weather_alert.count"          // how many
	streamAlertName    = "weather_alert.name"           // the official name of the worst one
	streamAlertIssuer  = "weather_alert.issuer"         // who issued it
	streamAlertHazards = "weather_alert.hazards"        // what they are about, such as "ice, wind"
	streamAlertWarned  = "weather_alert.warned_hazards" // the same, of those from moderate on
)

// alertSeverities are those of the alarms, by level.
var alertSeverities = []string{"", "info", "warning", "major", "critical"}

// AlertsLate reports whether what a source last said is so old that alerts
// may be missing.
func AlertsLate(x store.WeatherSource, now time.Time) bool { return now.Sub(x.ReadAt) > alertStale }

// RunWeatherAlerts reads the official weather alerts, finds the places that
// they touch, and does what each workspace chose.
func (e *Engine) RunWeatherAlerts(ctx context.Context) error {
	if e.Alerts == nil {
		return nil
	}
	now := e.Now().UTC().Truncate(time.Millisecond)
	choices, err := e.db.WeatherChoices(ctx)
	if err != nil {
		return err
	}
	states, err := e.db.WeatherSources(ctx)
	if err != nil {
		return err
	}
	// The last choice may just have been dropped, with alarms still open.
	if last, ok := states[matchSource]; len(choices.By) == 0 && (!ok || last.CheckedAt.Unix() > 0) {
		return nil
	}
	news := false
	for _, s := range wxalert.Sources {
		n, err := e.readAlerts(ctx, s.ID, choices, states[s.ID], now)
		if err != nil {
			return err
		}
		news = news || n
	}
	last := states[matchSource]
	if since := now.Sub(last.CheckedAt); !news && since >= 0 && since < alertEvery-5*time.Second {
		return nil
	}
	list, missing, err := e.db.Alerts(ctx, now, true)
	if err != nil {
		return err
	}
	got, more, err := e.readZones(ctx, choices, list, missing, now)
	if err != nil {
		return err
	}
	if got {
		if list, _, err = e.db.Alerts(ctx, now, true); err != nil {
			return err
		}
	}
	hits, err := e.matchAlerts(ctx, choices, list, now)
	if err != nil {
		return err
	}
	if err := e.act(ctx, choices, hits, now); err != nil {
		return err
	}
	done := store.WeatherSource{CheckedAt: now, ReadAt: now}
	if more {
		done.CheckedAt = time.Unix(0, 0) // the next round goes on at once
	}
	return e.db.SetWeatherSource(ctx, matchSource, done)
}

// wanted returns the regions that alerts of a source are wanted for, nil for
// all, and whether anybody wants any.
func wanted(choices store.WeatherChoices, source string) (regions []string, any bool) {
	all := false
	for _, x := range choices.By {
		a := x.Settings.Alerts
		if !a.Enabled || !slices.Contains(a.Sources, source) {
			continue
		}
		mine := slices.DeleteFunc(slices.Clone(a.Regions), func(r string) bool {
			return !slices.ContainsFunc(wxalert.Regions, func(x wxalert.Region) bool { return x.ID == r && x.Source == source })
		})
		if len(a.Regions) == 0 {
			all, any = true, true
		} else if len(mine) > 0 {
			regions, any = append(regions, mine...), true
		}
	}
	if all {
		return nil, true
	}
	slices.Sort(regions)
	return slices.Compact(regions), any
}

// readAlerts reads a source if that is due, and reports whether there is
// anything new. What is wrong with the source is noted: the alerts it gave
// before stay until their time is over.
func (e *Engine) readAlerts(ctx context.Context, source string, choices store.WeatherChoices, was store.WeatherSource, now time.Time) (bool, error) {
	regions, any := wanted(choices, source)
	if !any {
		if was.Mark == "" {
			return false, nil
		}
		// Nobody wants them any more, and nobody will notice when they end.
		return true, e.db.ReplaceAlerts(ctx, source, nil, store.WeatherSource{CheckedAt: now, ReadAt: was.ReadAt})
	}
	if since := now.Sub(was.CheckedAt); since >= 0 && since < alertEvery-5*time.Second {
		return false, nil
	}
	x := was
	x.CheckedAt = now
	var list []wxalert.Alert
	var mark string
	changed := false
	err := error(nil)
	if source == wxalert.Canada {
		if ok, terr := e.db.TakeWeatherRequests(ctx, now, wxalert.Requests, radarRequests); terr != nil {
			return false, terr
		} else if !ok {
			err = errUsedUp
		}
	}
	if err == nil {
		list, mark, changed, err = e.Alerts.Read(ctx, source, regions, was.Mark)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		if was.Problem == "" {
			slog.Warn("no weather alerts", "source", source, "err", err)
		}
		x.Problem = err.Error()
		return false, e.db.SetWeatherSource(ctx, source, x)
	}
	x.ReadAt, x.Problem, x.Mark = now, "", mark
	if !changed {
		return false, e.db.SetWeatherSource(ctx, source, x)
	}
	return true, e.db.ReplaceAlerts(ctx, source, list, x)
}

// readZones reads areas that alerts name, the most severe alerts first, and
// reports whether there are new ones, and whether there are more to read.
func (e *Engine) readZones(ctx context.Context, choices store.WeatherChoices, list []wxalert.Alert, missing map[string]bool, now time.Time) (news, more bool, err error) {
	if len(missing) == 0 {
		return false, false, nil
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, wxalert.Compare)
	var names []string
	for _, a := range list {
		if !anyWants(choices, a) {
			continue
		}
		for _, z := range a.Zones {
			if !missing[z] {
				continue
			}
			if len(names) == zoneRound {
				more = true
				break
			}
			names = append(names, z)
			delete(missing, z)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var fail, broken error
	got := false
	began := time.Now()
	slots := make(chan struct{}, zoneSlots)
	for _, name := range names {
		if time.Since(began) > zoneTime {
			more = true
			break
		}
		slots <- struct{}{}
		mu.Lock()
		stop := fail != nil || broken != nil
		mu.Unlock()
		if stop {
			<-slots
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			z, err := e.Alerts.Zone(ctx, name)
			var serr error
			if err == nil || errors.Is(err, wxalert.ErrNoZone) {
				serr, err = e.db.SetZone(ctx, name, z, now), nil
			}
			mu.Lock()
			defer mu.Unlock()
			got = got || err == nil && serr == nil
			fail, broken = cmp.Or(fail, err), cmp.Or(broken, serr)
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	if fail != nil { // it is tried again in a minute
		slog.Warn("areas of weather alerts not read", "err", fail)
		more = false
	}
	return got, more, broken
}

func anyWants(choices store.WeatherChoices, a wxalert.Alert) bool {
	for _, x := range choices.By {
		if x.Settings.Alerts.Wants(a) {
			return true
		}
	}
	return false
}

// AlertSite is a device or asset that alerts can touch.
type AlertSite struct {
	model.Resource
	Line [][2]float64 // with longitude first
}

// AlertSites lists everything in some workspaces that has a place.
func (e *Engine) AlertSites(ctx context.Context, workspaces []string) ([]AlertSite, error) {
	var all []model.Resource
	for _, kind := range []model.Kind{model.KindAsset, model.KindDevice} {
		list, err := e.db.ListDevices(ctx, store.DeviceFilter{Workspaces: workspaces, Kind: kind})
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
	}
	ids := resourceIDs(all)
	latest, err := e.db.LatestOf(ctx, ids, overview.PositionStreams)
	if err != nil {
		return nil, err
	}
	notes, err := e.db.AttributesOf(ctx, ids, overview.PositionNotes)
	if err != nil {
		return nil, err
	}
	var out []AlertSite
	for _, r := range all {
		x := AlertSite{Resource: r}
		for _, q := range overview.LineOf(notes[r.ID]) {
			x.Line = append(x.Line, [2]float64{q.Lon, q.Lat})
		}
		if len(x.Line) == 0 {
			streams := map[string]store.Point{}
			for k, v := range latest[r.ID] {
				streams[k] = store.Point{TS: v.TS, Value: v.Value()}
			}
			q := overview.PlaceOf(streams, notes[r.ID])
			if q == nil {
				continue
			}
			x.Line = [][2]float64{{q.Lon, q.Lat}}
		}
		out = append(out, x)
	}
	return out, nil
}

// AlertHit is a place with the alerts that touch it, the worst first.
type AlertHit struct {
	AlertSite
	choice store.WeatherChoice
	chosen bool // alerts act for it
	touch  []wxalert.Alert
	acts   []wxalert.Alert // of these, those that do something now
}

// matchAlerts holds the places against the alerts, and keeps which touch
// which. It returns the places that are chosen or touched.
func (e *Engine) matchAlerts(ctx context.Context, choices store.WeatherChoices, list []wxalert.Alert, now time.Time) ([]AlertHit, error) {
	var workspaces []string
	of := map[string]store.WeatherChoice{}
	for ws := range choices.Parents {
		of[ws] = choices.Of(ws)
	}
	for ws := range choices.By { // those without a parent
		of[ws] = choices.Of(ws)
	}
	for ws, x := range of {
		if x.Settings.Alerts.Enabled {
			workspaces = append(workspaces, ws)
		}
	}
	var hits []AlertHit
	if len(workspaces) > 0 {
		sites, err := e.AlertSites(ctx, workspaces)
		if err != nil {
			return nil, err
		}
		for _, h := range Touching(sites, func(ws string) store.WeatherChoice { return of[ws] }, list, now) {
			if h.chosen || len(h.touch) > 0 {
				hits = append(hits, h)
			}
		}
	}
	before, err := e.db.AlertPlaces(ctx, nil)
	if err != nil {
		return nil, err
	}
	had := map[store.AlertPlace]bool{}
	for _, x := range before {
		had[x] = true
	}
	var add, drop []store.AlertPlace
	still := map[[3]string]bool{}
	for _, h := range hits {
		for _, a := range h.touch {
			x := store.AlertPlace{ResourceID: h.ID, Source: a.Source, AlertID: a.ID, Acts: slices.ContainsFunc(h.acts, func(b wxalert.Alert) bool { return b.ID == a.ID && b.Source == a.Source })}
			still[[3]string{x.ResourceID, x.Source, x.AlertID}] = true
			if !had[x] {
				add = append(add, x)
			}
		}
	}
	for _, x := range before {
		if !still[[3]string{x.ResourceID, x.Source, x.AlertID}] {
			drop = append(drop, x)
		}
	}
	return hits, e.db.SetAlertPlaces(ctx, add, drop)
}

// Touching finds the alerts that touch each place, by the choice of its
// workspace.
func Touching(sites []AlertSite, of func(ws string) store.WeatherChoice, list []wxalert.Alert, now time.Time) []AlertHit {
	list = slices.Clone(list)
	slices.SortStableFunc(list, wxalert.Compare)
	areas := make([]wxalert.Area, len(list))
	for i, a := range list {
		areas[i] = a.Shape.Area()
	}
	wants := map[string][]int{} // by workspace, the alerts that pass its filters
	out := make([]AlertHit, len(sites))
	for i, s := range sites {
		h := AlertHit{AlertSite: s, choice: of(s.OwnerWorkspace)}
		set := h.choice.Settings.Alerts
		h.chosen = set.Enabled && set.Places.Chooses(s.Kind == model.KindAsset, s.Labels)
		mine, ok := wants[s.OwnerWorkspace]
		if !ok {
			mine = []int{}
			for k, a := range list {
				if set.Wants(a) {
					mine = append(mine, k)
				}
			}
			wants[s.OwnerWorkspace] = mine
		}
		for _, k := range mine {
			if areas[k].Touches(s.Line, set.Within) {
				h.touch = append(h.touch, list[k])
				if h.chosen && set.ActsNow(list[k], now) {
					h.acts = append(h.acts, list[k])
				}
			}
		}
		out[i] = h
	}
	return out
}

// Chosen reports whether alerts act for this place.
func (h AlertHit) Chosen() bool { return h.chosen }

// Alerts are those that touch the place, the worst first.
func (h AlertHit) Alerts() []wxalert.Alert { return h.touch }

// act writes the streams of the places, raises and clears alarms, and sends
// emails.
func (e *Engine) act(ctx context.Context, choices store.WeatherChoices, hits []AlertHit, now time.Time) error {
	if err := e.writeAlertStreams(ctx, hits, now); err != nil {
		return err
	}
	if err := e.alertAlarms(ctx, hits, now); err != nil {
		return err
	}
	return e.alertMails(ctx, choices, hits, now)
}

func alertValues(h AlertHit) map[string]any {
	v := map[string]any{streamAlertLevel: 0.0, streamAlertCount: float64(len(h.acts)), streamAlertName: "none", streamAlertIssuer: "none", streamAlertHazards: "none", streamAlertWarned: "none"}
	if len(h.acts) == 0 {
		return v
	}
	w := h.acts[0].In(h.choice.Settings.Alerts.Language)
	v[streamAlertLevel], v[streamAlertName], v[streamAlertIssuer] = float64(h.acts[0].Level), w.Name, w.Issuer
	about := func(from int) string {
		var out []string
		for _, a := range h.acts {
			if a.Level >= from && !slices.Contains(out, a.Hazard) {
				out = append(out, a.Hazard)
			}
		}
		return cmp.Or(strings.Join(out, ", "), "none")
	}
	v[streamAlertHazards], v[streamAlertWarned] = about(wxalert.Minor), about(wxalert.Moderate)
	return v
}

// writeAlertStreams writes what is new, and all of it now and then. A device
// gets the values at the time of its last reading at the latest, so that one
// that went quiet does not seem to go on.
func (e *Engine) writeAlertStreams(ctx context.Context, hits []AlertHit, now time.Time) error {
	before, err := e.db.AlertStreams(ctx)
	if err != nil {
		return err
	}
	var devices []string
	for _, h := range hits {
		if h.chosen && h.Kind == model.KindDevice {
			devices = append(devices, h.ID)
		}
	}
	for id := range before {
		if !slices.ContainsFunc(hits, func(h AlertHit) bool { return h.ID == id }) {
			devices = append(devices, id) // or an asset, which has none
		}
	}
	last, err := e.db.LastSent(ctx, devices)
	if err != nil {
		return err
	}
	var points []store.ResourceValues
	var set []store.AlertStreams
	for _, h := range hits {
		if !h.chosen {
			continue
		}
		ts := now
		if h.Kind == model.KindDevice {
			sent, ok := last[h.ID]
			if !ok {
				continue // it never sent anything
			}
			if sent.Before(ts) {
				ts = sent
			}
		}
		v := alertValues(h)
		was, ok := before[h.ID]
		delete(before, h.ID)
		if ts.Before(was.TS) {
			ts = was.TS
		}
		if ok && reflect.DeepEqual(was.Values, v) && ts.Sub(was.TS) < alertBeat {
			continue
		}
		points = append(points, store.ResourceValues{ResourceID: h.ID, TS: ts, Values: v})
		set = append(set, store.AlertStreams{ResourceID: h.ID, Values: v, TS: ts})
	}
	// What is left is no longer chosen. It must not go on saying something.
	var drop []string
	for id, was := range before {
		drop = append(drop, id)
		if reflect.DeepEqual(was.Values, alertValues(AlertHit{})) {
			continue
		}
		ts := now
		if sent, ok := last[id]; ok && sent.Before(now) {
			ts = sent
		}
		if ts.Before(was.TS) {
			ts = was.TS
		}
		points = append(points, store.ResourceValues{ResourceID: id, TS: ts, Values: alertValues(AlertHit{})})
	}
	if err := e.db.WriteMany(ctx, points); err != nil {
		return err
	}
	return e.db.SetAlertStreams(ctx, set, drop)
}

// ruleOf names the rule that the alarm for an alert hangs on. An alert that
// gets worse has another one, so that people hear of it.
func ruleOf(a wxalert.Alert) string {
	return fmt.Sprintf("%s%s|%d|%s", managedWx, a.Source, a.Level, strings.ToLower(a.In("en").Name))
}

func aboutOf(a wxalert.Alert, language string) store.AlarmAbout {
	w := a.In(language)
	text := w.Text
	if w.Instruction != "" {
		text += "\n\n" + w.Instruction
	}
	return store.AlarmAbout{Source: a.Source, AlertID: a.ID, Issuer: w.Issuer, Headline: w.Headline, Text: text, Area: w.Area, Until: a.Until(), URL: a.URL}
}

// alertAlarms has one open alarm for each place and kind of alert there, for
// the workspaces that want alarms.
func (e *Engine) alertAlarms(ctx context.Context, hits []AlertHit, now time.Time) error {
	open, err := e.db.ManagedAlarms(ctx)
	if err != nil {
		return err
	}
	type spot struct{ ws, resource, rule string }
	have := map[spot]string{}
	for _, a := range open {
		if strings.HasPrefix(a.Managed, managedWx) {
			have[spot{a.WorkspaceID, a.ResourceID, a.Managed}] = a.ID
		}
	}
	rules := map[[2]string]store.AlarmRule{}
	var problems []error
	for _, h := range hits {
		set := h.choice.Settings.Alerts
		if set.Alarm.From == 0 {
			continue
		}
		seen := map[string]bool{}
		for _, a := range h.acts {
			key := ruleOf(a)
			if a.Level < set.Alarm.From || seen[key] {
				continue
			}
			seen[key] = true
			at, about := spot{h.choice.WorkspaceID, h.ID, key}, aboutOf(a, set.Language)
			if id, ok := have[at]; ok {
				delete(have, at)
				if err := e.db.SetAlarmAbout(ctx, id, about); err != nil {
					return err
				}
				continue
			}
			rule, ok := rules[[2]string{at.ws, key}]
			if !ok {
				// Only what shows the rule reads this; the engine works out the alarm here.
				spec, err := json.Marshal(AlarmSpec{Source: FlowSource{Labels: map[string]string{"weather-alert": a.Source}, Stream: streamAlertLevel},
					Condition: Condition{Op: "gte", Value: float64(a.Level)}, Severity: alertSeverities[a.Level]})
				if err != nil {
					return err
				}
				if rule, err = e.db.ManagedRule(ctx, at.ws, key, a.In(set.Language).Name, spec); errors.Is(err, store.ErrNotFound) {
					continue // the workspace was just deleted
				} else if err != nil {
					return err
				}
				rules[[2]string{at.ws, key}] = rule
			}
			level := float64(a.Level)
			err := e.db.InTx(ctx, func(tx *store.Store) error {
				raised, err := tx.RaiseAlarm(ctx, rule, h.ID, alertSeverities[a.Level], now, &level, false)
				if err != nil {
					return err
				}
				if err := tx.SetAlarmAbout(ctx, raised.ID, about); err != nil {
					return err
				}
				return e.tell(ctx, tx, AlarmSpec{}, Event{Kind: "raised", Alarm: raised})
			})
			if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
				continue // it is open already, or the place was just deleted
			} else if taken(err) || ctx.Err() != nil {
				return err
			} else if err != nil {
				problems = append(problems, err) // the others must not suffer from one
			}
		}
	}
	for _, id := range have {
		err := e.db.InTx(ctx, func(tx *store.Store) error {
			cleared, err := tx.ClearAlarm(ctx, id, now)
			if err != nil {
				return err
			}
			return e.tell(ctx, tx, AlarmSpec{}, Event{Kind: "cleared", Alarm: cleared})
		})
		if err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return errors.Join(problems...)
}

// alertMails tells people about each alert once, again when it gets worse or
// reaches more of their places, and if they want when it is over.
func (e *Engine) alertMails(ctx context.Context, choices store.WeatherChoices, hits []AlertHit, now time.Time) error {
	before, err := e.db.AlertMails(ctx)
	if err != nil {
		return err
	}
	told := map[[2]string]store.AlertMail{}
	for _, m := range before {
		told[[2]string{m.WorkspaceID, m.Key}] = m
	}
	type news struct {
		top   wxalert.Alert
		areas []string
		sites map[string]string // ID and name
	}
	by := map[[2]string]*news{}
	for _, h := range hits {
		set := h.choice.Settings.Alerts
		for _, a := range h.acts {
			if set.Notify.From == 0 || a.Level < set.Notify.From {
				continue
			}
			k := [2]string{h.choice.WorkspaceID, a.Key}
			n := by[k]
			if n == nil {
				n = &news{top: a, sites: map[string]string{}}
				by[k] = n
			}
			if wxalert.Compare(a, n.top) < 0 {
				n.top = a
			}
			if area := a.In(set.Language).Area; !slices.Contains(n.areas, area) {
				n.areas = append(n.areas, area)
			}
			n.sites[h.ID] = h.Name
		}
	}
	send := func(ws string, m Mail) (bool, error) {
		m.To = choices.By[ws].Settings.Alerts.Notify.Emails
		if e.Mail == nil {
			return false, nil
		}
		// Like those of alarms, these do not count towards the limit of an hour.
		problem := ""
		if err := e.Mail.Send(m); err != nil {
			slog.Error("email about a weather alert not sent; it is tried again", "workspace", ws, "err", err)
			problem = err.Error()
		} else if err := e.db.CountNotification(ctx, ws); err != nil {
			slog.Warn("notification metering failed", "err", err)
		}
		return problem == "", e.db.SetMailProblem(ctx, ws, problem)
	}
	keys := slices.SortedFunc(maps.Keys(by), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	for _, k := range keys {
		n := by[k]
		was, known := told[k]
		delete(told, k)
		ids := slices.Sorted(maps.Keys(n.sites))
		more := slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(was.Places, id) })
		set := choices.By[k[0]].Settings.Alerts
		if known && n.top.Level <= was.Level && !more {
			if was.GoneSince != nil {
				was.GoneSince = nil
				if err := e.db.SetAlertMail(ctx, was); err != nil {
					return err
				}
			}
			continue
		}
		if ok, err := send(k[0], alertMail(n.top, n.areas, slices.Sorted(maps.Values(n.sites)), set.Language, known, known && n.top.Level > was.Level)); err != nil {
			return err
		} else if !ok {
			continue
		}
		// Places that were told once stay, so that a border that moves back and
		// forth does not send an email each time.
		for _, id := range was.Places {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if err := e.db.SetAlertMail(ctx, store.AlertMail{WorkspaceID: k[0], Key: k[1], Level: n.top.Level, Places: ids, Name: n.top.In(set.Language).Name}); err != nil {
			return err
		}
	}
	for k, was := range told {
		set := choices.By[k[0]].Settings.Alerts
		if set.Enabled && set.Notify.From > 0 {
			if was.GoneSince == nil {
				was.GoneSince = &now
				if err := e.db.SetAlertMail(ctx, was); err != nil {
					return err
				}
				continue
			}
			if now.Sub(*was.GoneSince) < alertCalm {
				continue
			}
			if set.Notify.Ended {
				if ok, err := send(k[0], Mail{Subject: "Over: " + was.Name, Text: fmt.Sprintf("%s is no longer in force at any of your chosen places.\n", was.Name)}); err != nil {
					return err
				} else if !ok {
					continue
				}
			}
		}
		if err := e.db.DropAlertMail(ctx, k[0], k[1]); err != nil {
			return err
		}
	}
	return nil
}

const mailPlaces = 30 // named in one email

// alertMail passes an alert on in the words of its issuer.
func alertMail(a wxalert.Alert, areas, places []string, language string, again, worse bool) Mail {
	w := a.In(language)
	subject := fmt.Sprintf("%s (%s)", w.Name, w.Issuer)
	switch {
	case worse:
		subject = "Now more severe: " + subject
	case again:
		subject = "Reaches more places: " + subject
	}
	var b strings.Builder
	line := func(name, text string) {
		if text != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, text)
		}
	}
	at := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("Mon 2 Jan 2006 15:04 UTC")
	}
	fmt.Fprintf(&b, "%s\n\n", w.Name)
	line("Issued by", w.Issuer)
	line("Severity", w.Severity)
	line("For", strings.Join(areas, "; "))
	line("Issued", at(a.Sent))
	line("Begins", at(a.Begins))
	line("Until", at(a.Until()))
	b.WriteString("\nYour places in the area:\n")
	for i, p := range places {
		if i == mailPlaces {
			fmt.Fprintf(&b, "- and %d more\n", len(places)-i)
			break
		}
		fmt.Fprintf(&b, "- %s\n", p)
	}
	fmt.Fprintf(&b, "\nThe official text:\n\n%s\n", cmp.Or(w.Text, w.Headline))
	if w.Instruction != "" {
		fmt.Fprintf(&b, "\n%s\n", w.Instruction)
	}
	fmt.Fprintf(&b, "\nAll alerts of this service: %s\n", a.URL)
	return Mail{Subject: subject, Text: b.String()}
}

// Unread lists the sources of these settings that nobody asked for so far, or
// only for other regions. What is known now says nothing about them.
func Unread(choices store.WeatherChoices, states map[string]store.WeatherSource, a wxalert.AlertSettings) []string {
	out := []string{}
	for _, s := range a.Sources {
		have, any := wanted(choices, s)
		covered := any && states[s].ReadAt.Unix() > 0
		if s != wxalert.Canada && have != nil { // Canada always sends all
			one := store.WeatherChoices{By: map[string]store.WeatherChoice{"": {Settings: wxalert.Settings{Alerts: a}}}}
			want, _ := wanted(one, s)
			covered = covered && want != nil && !slices.ContainsFunc(want, func(r string) bool { return !slices.Contains(have, r) })
		}
		if !covered {
			out = append(out, s)
		}
	}
	return out
}
