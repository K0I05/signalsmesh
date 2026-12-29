package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

const (
	vehicleBatch = 100
	vehicleRound = 5 * time.Second // like roadRound
	// vehicleRest is how long a vehicle that keeps moving is left alone, so
	// that its last minutes are not read over and over.
	vehicleRest = 15 * time.Second
	// vehicleChunk is how much new data one look goes through.
	vehicleChunk = 6 * time.Hour
	netsKeep     = time.Minute // how long a change of a road takes to count
	// serviceEvery is how often the time since a road was plowed or treated is
	// written down.
	serviceEvery = 5 * time.Minute
)

// ServiceLook is how far back the service of a road counts.
const ServiceLook = 7 * 24 * time.Hour

// Streams of a road.
const (
	hoursPlowed  = "service.hours_since_plowed"
	hoursTreated = "service.hours_since_treated"
)

// RunVehicles works out the passes over roads of all vehicles with new
// positions, and how long ago roads were served.
func (e *Engine) RunVehicles(ctx context.Context) error {
	if err := e.runVehicles(ctx, 0, 1); err != nil {
		return err
	}
	return e.runRoadService(ctx)
}

// roadNets keeps the roads of the install for a while.
type roadNets struct {
	mu    sync.Mutex
	read  time.Time
	roads map[string][]*vehicle.Road // by workspace
	nets  map[string]*vehicle.Net    // for the vehicles of a workspace
	chain func(ws string) []string   // a workspace and those it is inside of
}

// roadsFor returns the roads that vehicles of a workspace serve: its own, and
// those of workspaces inside it and around it. So the trucks of a contractor
// in a workspace of an agency serve the agency's roads.
func (e *Engine) roadsFor(ctx context.Context, ws string) (*vehicle.Net, error) {
	n := &e.roads
	n.mu.Lock()
	defer n.mu.Unlock()
	if now := e.Now(); n.nets == nil || now.Sub(n.read).Abs() >= netsKeep {
		list, err := e.db.Roads(ctx, nil)
		if err != nil {
			return nil, err
		}
		parents, err := e.db.WorkspaceParents(ctx)
		if err != nil {
			return nil, err
		}
		n.read, n.roads, n.nets = now, map[string][]*vehicle.Road{}, map[string]*vehicle.Net{}
		n.chain = func(ws string) []string {
			return access.Ancestors(ws, func(c string) (string, bool) { p, ok := parents[c]; return p, ok })
		}
		for _, r := range list {
			if path := r.Corners(); path != nil {
				n.roads[r.Asset.OwnerWorkspace] = append(n.roads[r.Asset.OwnerWorkspace], &vehicle.Road{ID: r.Asset.ID, Path: path, OneWay: r.OneWay})
			}
		}
	}
	if net := n.nets[ws]; net != nil {
		return net, nil
	}
	var mine []*vehicle.Road
	above := n.chain(ws)
	for owner, roads := range n.roads {
		if slices.Contains(above, owner) || slices.Contains(n.chain(owner), ws) {
			mine = append(mine, roads...)
		}
	}
	net := vehicle.NewNet(mine)
	n.nets[ws] = net
	return net, nil
}

func (e *Engine) runVehicles(ctx context.Context, part, parts int) error {
	began := time.Now()
	for time.Since(began) < vehicleRound {
		now := e.Now().UTC()
		list, err := e.db.VehicleChanges(ctx, now.Add(-vehicleRest), part, parts, vehicleBatch)
		if err != nil || len(list) == 0 {
			return err
		}
		more := len(list) == vehicleBatch
		for _, c := range list {
			more = more || c.To.Sub(c.From) > vehicleChunk
			if time.Since(began) > vehicleRound {
				return nil // the next round goes on
			}
			if err := e.runVehicle(ctx, c, now); taken(err) || ctx.Err() != nil {
				return err
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				slog.Warn("passes of a vehicle not worked out", "device", c.ID, "err", err)
			}
		}
		if !more {
			return nil
		}
	}
	return nil
}

func (e *Engine) runVehicle(ctx context.Context, c store.VehicleChange, now time.Time) error {
	net, err := e.roadsFor(ctx, c.Workspace)
	if err != nil {
		return err
	}
	done := c.To
	if done.Sub(c.From) > vehicleChunk {
		done = c.From.Add(vehicleChunk)
	}
	var passes []vehicle.Pass
	if len(net.Roads) > 0 {
		from, to, err := e.db.PassSpan(ctx, c.ID, c.From, done)
		if err != nil {
			return err
		}
		// A little more on both sides, so that the first and the last pass are
		// seen from their beginning to their end.
		from, to = from.Add(-2*vehicle.PassGap), to.Add(2*vehicle.PassGap)
		points, err := e.db.VehiclePoints(ctx, c.ID, vehicle.Streams, from, to)
		if err != nil {
			return err
		}
		for _, p := range net.Passes(vehicle.Fixes(points, from)) {
			// Only those that the change can alter are replaced.
			if !p.End.Before(c.From.Add(-vehicle.PassGap)) && !p.Start.After(done.Add(vehicle.PassGap)) {
				passes = append(passes, p)
			}
		}
	}
	looked := now
	if done.Before(c.To) {
		looked = now.Add(-vehicleRest) // the rest of it need not wait
	}
	gone, err := e.db.SetPasses(ctx, c, done, passes, looked)
	if err != nil {
		return err
	}
	touched := gone
	for _, p := range passes {
		touched = append(touched, p.Road)
	}
	slices.Sort(touched)
	return e.tellService(ctx, slices.Compact(touched), now)
}

// runRoadService writes down how long ago roads were served, for those that
// were in the last days. So an alarm can say that a road waits for a plow.
func (e *Engine) runRoadService(ctx context.Context) error {
	now := e.Now().UTC()
	ids, err := e.db.ServedRoads(ctx, now.Add(-ServiceLook))
	if err != nil {
		return err
	}
	return e.tellService(ctx, ids, now)
}

func (e *Engine) tellService(ctx context.Context, ids []string, now time.Time) error {
	for group := range slices.Chunk(ids, 200) {
		passes, err := e.db.RoadPasses(ctx, group, now.Add(-ServiceLook), now.Add(24*time.Hour), 1_000_000)
		if err != nil {
			return err
		}
		roads, err := e.db.RoadsByID(ctx, group)
		if err != nil {
			return err
		}
		by := map[string][]vehicle.Pass{}
		for _, p := range passes {
			by[p.Road] = append(by[p.Road], p.Pass)
		}
		var out []store.ResourceValues
		for _, r := range roads {
			path := r.Corners()
			if path == nil {
				continue
			}
			s := vehicle.ServiceOf(&vehicle.Road{ID: r.Asset.ID, Path: path, OneWay: r.OneWay}, by[r.Asset.ID])
			values := map[string]any{}
			if at := s.Plowed(); !at.IsZero() {
				values[hoursPlowed] = hoursSince(at, now)
			}
			if at := s.Treated(); !at.IsZero() {
				values[hoursTreated] = hoursSince(at, now)
			}
			if len(values) > 0 {
				out = append(out, store.ResourceValues{ResourceID: r.Asset.ID, TS: now, Values: values})
			}
		}
		if err := e.db.WriteMany(ctx, out); err != nil {
			return err
		}
	}
	return nil
}

func hoursSince(at, now time.Time) float64 {
	return max(0, math.Round(now.Sub(at).Hours()*100)/100)
}
