package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/winter"
)

const (
	// winterLate is until when a plan waits for the new forecast of its roads.
	winterLate = 25 * time.Minute
	// winterOld is how old a road's forecast may be to plan with.
	winterOld = 3 * time.Hour
	// winterTracked is how long after the last recorded round a route counts
	// as one whose rounds are recorded.
	winterTracked = 7 * 24 * time.Hour
	// winterSoon is how long before a round a warning begins.
	winterSoon = 2 * time.Hour
	// WinterWait is how long the choice "wait" waits, unless asked for.
	WinterWait = 2
	// maxWinterPasses is how many passes one plan looks at.
	maxWinterPasses = 5000
)

// runWinter makes the plans of this hour for winter routes.
func (e *Engine) runWinter(ctx context.Context, part, parts int) error {
	now := e.Now().UTC()
	began := time.Now()
	ids, err := e.db.DueWinterRoutes(ctx, now, part, parts)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if time.Since(began) > roadRound {
			return nil // the next round goes on
		}
		if err := e.runWinterRoute(ctx, id, now); taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("winter maintenance plan failed", "asset", id, "err", err)
		}
	}
	return nil
}

func (e *Engine) runWinterRoute(ctx context.Context, id string, now time.Time) error {
	x, err := e.db.WinterRoute(ctx, id)
	if err != nil {
		return err
	}
	hour := now.Add(-lineWait).Truncate(time.Hour)
	seen := x.Due
	x.Due = hour.Add(time.Hour + lineWait)
	in, note, soon, err := WinterInput(ctx, e.db, x, now)
	var why winterProblem
	if errors.As(err, &why) {
		if why.wait && (now.Sub(hour) < winterLate || x.Hour.IsZero() || x.Hour.Unix() <= 0) {
			x.Due = now.Add(lineRetry)
			if x.Problem = ""; hour.Sub(x.Hour) > time.Hour {
				x.Problem = why.Error()
			}
			return e.db.SetWinterRoute(ctx, x, seen)
		}
		// There is no plan, and no warning that rests on an old one.
		was := x.Soon
		x.Problem, x.Note, x.Soon, x.Plan, x.State = why.Error(), "", false, nil, nil
		if err := e.db.SetWinterRoute(ctx, x, seen); err != nil || !was {
			return err
		}
		return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: id, TS: now, Values: map[string]any{"winter.round_soon": 0.0}}})
	} else if err != nil {
		return err
	}
	if soon {
		x.Due = now.Add(lineRetry) // a road that was just added
	}
	if in.At.Before(hour) && now.Sub(hour) < winterLate {
		x.Due = now.Add(lineRetry) // the roads are not done yet
		if x.Plan != nil && !x.Hour.Before(in.At) {
			return e.db.SetWinterRoute(ctx, x, seen)
		}
	}
	plan := winter.Make(in, WinterWait)
	x.Hour, x.Problem, x.Note, x.Plan, x.State = in.At, "", note, &plan, in.Remember()
	best, none := plan.Options[0], plan.Options[len(plan.Options)-1]
	x.Soon = len(best.Acts) > 0 && best.Acts[0].At.Sub(now) <= winterSoon
	if err := e.db.SetWinterRoute(ctx, x, seen); err != nil {
		return err
	}
	if len(best.Acts) > 0 && !best.Acts[0].At.After(now) {
		if err := e.advise(ctx, id, best.Acts[0], now); err != nil {
			return err
		}
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: id, TS: now, Values: map[string]any{
		"winter.round_soon": number(x.Soon), "winter.rounds_24h": float64(len(best.Acts)), "winter.salt_24h": best.Salt,
		"winter.bad_hours_24h": best.Bad, "winter.bad_hours_untreated_24h": none.Bad,
	}}})
}

// advise records advice that is due now. While nobody acts on it or answers,
// the same advice an hour later is not a new one.
func (e *Engine) advise(ctx context.Context, id string, act winter.Act, now time.Time) error {
	last, err := e.db.WinterLog(ctx, []string{id}, now.Add(-12*time.Hour), now.Add(time.Minute), 1)
	if err != nil {
		return err
	}
	if len(last) == 1 && last[0].Kind == "done" && !act.At.After(last[0].At) {
		return nil // it was done meanwhile
	}
	if len(last) == 1 && last[0].Kind == "advice" {
		x := last[0]
		since := x.At
		if x.Again != nil {
			since = *x.Again
		}
		open := x.Decision == ""
		switch {
		case !act.At.After(since) && open:
			return e.db.AdviseAgain(ctx, x.ID, since, act)
		case !act.At.After(since):
			return nil // answered already
		case open && act.At.Sub(since) <= time.Hour:
			if served, err := e.servedSince(ctx, act, x); err != nil {
				return err
			} else if !served {
				return e.db.AdviseAgain(ctx, x.ID, act.At, act)
			}
		}
	}
	return e.db.AddWinterEntry(ctx, &store.WinterEntry{RouteID: id, Kind: "advice", At: act.At, Act: act})
}

// servedSince tells whether vehicles worked on the route after advice.
func (e *Engine) servedSince(ctx context.Context, act winter.Act, x store.WinterEntry) (bool, error) {
	r, err := e.db.WinterRoute(ctx, x.RouteID)
	if err != nil {
		return false, err
	}
	setup, err := winter.ParseSetup(r.Setup)
	if err != nil {
		return false, nil
	}
	names, err := WinterRoads(ctx, e.db, r.Workspace, setup)
	if err != nil {
		return false, err
	}
	passes, err := e.db.RoadPasses(ctx, setup.Roads, x.At, act.At.Add(time.Hour), maxWinterPasses)
	return slices.ContainsFunc(passes, func(p store.RoadPass) bool { return names[p.Road] != "" && len(p.Plowed)+len(p.Treated) > 0 }), err
}

// winterProblem is why there can be no plan.
type winterProblem struct {
	msg  string
	wait bool // it may come soon
}

func (p winterProblem) Error() string { return p.msg }

// WinterInput gathers what a plan for a route is made from. note says what it
// had to do without, and soon whether that may be there in some minutes. An
// error that is meant for people is a winterProblem.
func WinterInput(ctx context.Context, db *store.Store, x store.WinterRoute, now time.Time) (in winter.Input, note string, soon bool, err error) {
	setup, err := winter.ParseSetup(x.Setup)
	if err != nil {
		return in, "", false, winterProblem{msg: err.Error()}
	}
	if !setup.Enabled {
		return in, "", false, winterProblem{}
	}
	guide, err := db.WinterGuide(ctx, x.Workspace)
	if err != nil {
		return in, "", false, err
	}
	names, err := WinterRoads(ctx, db, x.Workspace, setup)
	if err != nil {
		return in, "", false, err
	}
	lines, err := db.RoadLines(ctx, setup.Roads)
	if err != nil {
		return in, "", false, err
	}
	in = winter.Input{Setup: setup, Guide: guide.Guide}
	var missing []string
	gone := 0
	var use []store.RoadLine
	for _, id := range setup.Roads {
		i := slices.IndexFunc(lines, func(l store.RoadLine) bool { return l.ID == id })
		switch {
		case names[id] == "":
			gone++
		case i < 0:
			missing = append(missing, names[id]+" (its forecast by stretches is switched off)")
		case noPlanWith(lines[i], now) != "":
			missing = append(missing, names[id]+" ("+noPlanWith(lines[i], now)+")")
			soon = soon || lines[i].Due.Sub(now) < 5*time.Minute
		default:
			use = append(use, lines[i])
			if lines[i].Hour.After(in.At) {
				in.At = lines[i].Hour
			}
		}
	}
	if gone > 0 {
		note = fmt.Sprintf("%d of its roads no longer exist or belong to another workspace. ", gone)
	}
	if len(missing) > 0 {
		note += "Left out for want of a forecast: " + strings.Join(missing[:min(len(missing), 3)], ", ")
		if n := len(missing) - 3; n > 0 {
			note += fmt.Sprintf(" and %d more", n)
		}
		note += "."
	}
	for _, l := range use {
		in.Pieces = append(in.Pieces, winterPieces(l, in.At)...)
	}
	if len(in.Pieces) == 0 {
		return in, "", false, winterProblem{msg: strings.TrimSpace("none of its roads has a forecast to plan with. " + note), wait: soon}
	}

	// What lies on it follows from what was recorded, if anybody records it;
	// else from the forecast, which counts on the usual work.
	passes, err := db.RoadPasses(ctx, setup.Roads, now.Add(-winterTracked), now, maxWinterPasses)
	if err != nil {
		return in, "", false, err
	}
	log, err := db.WinterLog(ctx, []string{x.ID}, now.Add(-winterTracked), now, 1000)
	if err != nil {
		return in, "", false, err
	}
	var plain []vehicle.Pass
	for _, p := range passes {
		if names[p.Road] != "" && len(p.Plowed)+len(p.Treated) > 0 {
			plain = append(plain, p.Pass)
		}
	}
	var rounds []winter.Act
	for _, r := range log {
		if r.Kind == "done" {
			rounds = append(rounds, r.Act)
		}
	}
	if len(plain)+len(rounds) == 0 {
		note = strings.TrimSpace(note + " No rounds are recorded here, so it begins with the road as the forecast has it, salted and plowed as usual.")
		return in, note, soon, nil
	}
	works := in.Works(plain, rounds)
	in.CarryOn(x.State, works)
	in.Done = works // those before in.At are over
	return in, strings.TrimSpace(note), soon, nil
}

// WinterRoads returns the names of the roads of a route that count: whoever
// sees the route may see the roads of its workspace and of those below it,
// not others.
func WinterRoads(ctx context.Context, db *store.Store, workspace string, setup winter.Setup) (map[string]string, error) {
	below, err := db.Descendants(ctx, workspace)
	if err != nil {
		return nil, err
	}
	assets, err := db.Resources(ctx, setup.Roads)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, a := range assets {
		if a.Kind == model.KindAsset && slices.Contains(below, a.OwnerWorkspace) {
			names[a.ID] = a.Name
		}
	}
	return names, nil
}

// noPlanWith says why the forecast of a road is no use for a plan, or nothing.
func noPlanWith(l store.RoadLine, now time.Time) string {
	old := func(s stretch.Stretch) bool {
		return len(s.Road) == 0 || len(s.Line) == 0 || len(s.Dew) != len(s.Road) || len(s.Wind) != len(s.Road)
	}
	switch {
	case len(l.Stretches) == 0 && l.Problem != "":
		return strings.TrimSuffix(l.Problem, ".")
	case len(l.Stretches) == 0:
		return "its first forecast is being made"
	case now.Sub(l.Hour) > winterOld+lineWait:
		return "its last forecast is more than 3 hours old"
	case !slices.ContainsFunc(l.Stretches, func(s stretch.Stretch) bool { return !old(s) }):
		return "its last forecast was made by an older version; the next one comes within the hour"
	}
	return ""
}

// winterPieces turns the forecast of a road into pieces of a route, from an
// hour on.
func winterPieces(l store.RoadLine, at time.Time) (out []winter.Piece) {
	setup, _ := stretch.ParseSetup(l.Setup)
	late := int(at.Sub(l.Hour) / time.Hour)
	for _, s := range l.Stretches {
		n := len(s.Road)
		if n == 0 || len(s.Line) == 0 || len(s.Dew) != n || len(s.Wind) != n {
			continue // made by an older version
		}
		p := winter.Piece{RoadID: l.ID, From: s.From, To: s.To, On: roadcast.Lying{Surface: s.On},
			Road: roadcast.Road{Lat: s.Line[0][0], Lon: s.Line[0][1], Bridge: s.Bridge, Concrete: s.Concrete, SkyView: s.Sky, Traffic: setup.Traffic}}
		for h := range winter.Hours + 1 {
			k := min(h+late, n-1) // an older forecast ends early; it goes on as it ended
			p.Sky = append(p.Sky, roadcast.Sky{Road: s.Road[k], Air: s.Air[k], Dew: s.Dew[k], Wind: s.Wind[k], Precip: s.Precip[k], Snow: s.Snow[k]})
			p.Ice = append(p.Ice, s.Ice[k])
		}
		out = append(out, p)
	}
	return out
}

// WinterServed is what vehicles did for advice.
type WinterServed struct {
	Plowed  float64    `json:"plowed"`  // share of what it was for, 0 to 1, over all lanes
	Treated float64    `json:"treated"` // the same
	Kg      float64    `json:"kg"`      // spread on it
	Litres  float64    `json:"litres,omitempty"`
	First   *time.Time `json:"first,omitempty"`
}

// ServedFor sums up the passes that belong to advice: those over its parts
// from an hour before it until its round could be done.
func ServedFor(act winter.Act, until time.Time, setup winter.Setup, lengths map[string]float64, passes []store.RoadPass) *WinterServed {
	parts := act.Parts
	if act.Whole {
		parts = nil
		for id, m := range lengths {
			parts = append(parts, winter.Part{Road: id, To: m})
		}
	}
	total := 0.0
	for _, p := range parts {
		total += (p.To - p.From) * float64(setup.Lanes)
	}
	var out WinterServed
	over := func(rs []vehicle.Range, p winter.Part) (m float64) {
		for _, r := range rs {
			m += max(0, min(r[1], p.To)-max(r[0], p.From))
		}
		return m
	}
	for _, x := range passes {
		if x.End.Before(act.At.Add(-time.Hour)) || !x.End.Before(until) {
			continue
		}
		for _, p := range parts {
			if p.Road != x.Road {
				continue
			}
			plow, treat := over(x.Plowed, p), over(x.Treated, p)
			if plow+treat == 0 {
				continue
			}
			out.Plowed += plow
			out.Treated += treat
			all := 0.0
			for _, r := range x.Treated {
				all += r[1] - r[0]
			}
			if x.Kg != nil && all > 0 {
				out.Kg += *x.Kg * treat / all
			}
			if x.Litres != nil && all > 0 {
				out.Litres += *x.Litres * treat / all
			}
			if out.First == nil || x.Start.Before(*out.First) {
				t := x.Start
				out.First = &t
			}
		}
	}
	if out.First == nil || total == 0 {
		return nil
	}
	share := func(v float64) float64 { return math.Round(min(v/total, 1)*100) / 100 }
	out.Plowed, out.Treated, out.Kg, out.Litres = share(out.Plowed), share(out.Treated), math.Round(out.Kg), math.Round(out.Litres)
	return &out
}
