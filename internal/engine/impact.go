package engine

import (
	"context"
	"slices"

	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/twin"
)

// maxAffected is how many things a notification names.
const maxAffected = 10

// Causes returns, for each of some open alarms that another open one likely
// explains, that other one. see says of which workspaces alarms may be told;
// the way from one to the other may lead through things of others.
func (e *Engine) Causes(ctx context.Context, db *store.Store, open []store.Alarm, see func(workspace string) bool) (map[string]store.Alarm, error) {
	ids := make([]string, len(open))
	for i, a := range open {
		ids[i] = a.ResourceID
	}
	g, err := twin.Load(ctx, db, ids, e.Now(), twin.Up)
	if err != nil {
		return nil, err
	}
	if !g.Any() {
		return nil, nil
	}
	others, err := db.OpenAlarmsOn(ctx, g.Nodes)
	if err != nil {
		return nil, err
	}
	by := map[string]store.Alarm{}
	var list []twin.Alarm
	for _, a := range others {
		// An official weather alert is not about equipment.
		if a.About != nil || !see(a.WorkspaceID) {
			continue
		}
		by[a.ID] = a
		list = append(list, twin.Alarm{ID: a.ID, On: a.ResourceID, Raised: a.RaisedAt, Rank: slices.Index(severities, a.Severity), Silent: a.Silent})
	}
	out := map[string]store.Alarm{}
	for id, cause := range g.Causes(list) {
		out[id] = by[cause]
	}
	return out, nil
}

// explain adds to an alarm that is raised what it affects and what likely
// causes it. It names only things of the rule's workspace and those inside.
func (e *Engine) explain(ctx context.Context, tx *store.Store, ev *Event) error {
	if ev.Alarm.About != nil {
		return nil
	}
	down, err := twin.Load(ctx, tx, []string{ev.Alarm.ResourceID}, e.Now(), twin.Down)
	if err != nil || !down.Any() {
		return err
	}
	tree, err := tx.Descendants(ctx, ev.Alarm.WorkspaceID)
	if err != nil {
		return err
	}
	hits := down.Affects(ev.Alarm.ResourceID, !ev.Alarm.Silent)
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	things, err := tx.Resources(ctx, ids)
	if err != nil {
		return err
	}
	for _, h := range hits {
		if d, ok := things[h.ID]; ok && len(ev.Affects) < maxAffected && slices.Contains(tree, d.OwnerWorkspace) {
			ev.Affects = append(ev.Affects, d.Name)
		} else {
			ev.AffectsMore++
		}
	}
	causes, err := e.Causes(ctx, tx, []store.Alarm{ev.Alarm}, func(ws string) bool { return slices.Contains(tree, ws) })
	if a, ok := causes[ev.Alarm.ID]; ok {
		ev.Cause = &EventCause{AlarmID: a.ID, Rule: a.RuleName, Resource: a.ResourceName, RaisedAt: a.RaisedAt}
	}
	return err
}
