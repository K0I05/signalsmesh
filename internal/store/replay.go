package store

import (
	"context"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/jackc/pgx/v5"
)

// openThen are the alarms that were open at $1.
const openThen = `a.raised_at <= $1 AND (a.cleared_at IS NULL OR a.cleared_at > $1)`

// lastBefore selects cols of the last sample p up to $1 of each stream l that
// fits where. Streams that are still younger than that need no search.
func lastBefore(cols, where string) string {
	return `SELECT ` + cols + ` FROM stream_latest l CROSS JOIN LATERAL (
		SELECT l.ts, l.num, l.txt, l.mark, l.checks WHERE l.ts <= $1
		UNION ALL
		(SELECT ts, num, txt, mark, checks FROM stream_points WHERE l.ts > $1 AND resource_id = l.resource_id AND stream = l.stream AND ts <= $1 ORDER BY ts DESC LIMIT 1)) p
		WHERE ` + where
}

// LookBack reads a Glance of some workspaces as it was at a time. What people
// set, such as names, labels, places and systems, is as it is now: only its
// present state is kept. The workspaces are whole trees, so that a system has
// all of its equipment.
func (s *Store) LookBack(ctx context.Context, workspaces []string, at time.Time, positions, notes []string) (*Glance, error) {
	if workspaces == nil {
		workspaces = []string{}
	}
	g, err := s.look(ctx, workspaces, &at, positions, notes)
	if err != nil {
		return nil, err
	}
	// A device that was added later is no silent one of that time.
	seen := g.Resources[:0]
	for _, r := range g.Resources {
		if _, sent := g.Seen[r.ID]; sent || !r.CreatedAt.After(at) || r.Kind != model.KindDevice {
			seen = append(seen, r)
		}
	}
	g.Resources = seen
	return g, nil
}

// latestBefore is latestOf at a time.
func (s *Store) latestBefore(ctx context.Context, at time.Time, workspaces, streams []string) (map[string]map[string]Point, error) {
	rows, err := s.db.Query(ctx, lastBefore(`l.resource_id::text, l.stream, p.ts, p.num, p.txt`, `p.`+notBad+` AND l.stream = ANY($2)
		AND l.resource_id IN (SELECT id FROM resources WHERE owner_workspace = ANY($3::uuid[]))`), at, streams, uids(workspaces))
	if err != nil {
		return nil, err
	}
	return collectPoints(rows)
}

// LatestThen is LatestMany at a time.
func (s *Store) LatestThen(ctx context.Context, resourceIDs, streams []string, at time.Time) (map[string]map[string]Point, error) {
	if len(streams) == 0 {
		streams = nil
	}
	rows, err := s.db.Query(ctx, lastBefore(`l.resource_id::text, l.stream, p.ts, p.num, p.txt, p.mark, p.checks`,
		`l.resource_id = ANY($2::uuid[]) AND ($3::text[] IS NULL OR l.stream = ANY($3))`), at, uids(resourceIDs), streams)
	if err != nil {
		return nil, err
	}
	return collectMarked(rows)
}

// AlarmsThen returns the alarms on some devices and assets that were open at a
// time, as they were then. Whether one was shelved is not kept.
func (s *Store) AlarmsThen(ctx context.Context, ids []string, at time.Time) ([]Alarm, error) {
	rows, err := s.db.Query(ctx, alarmSelect+`WHERE a.resource_id = ANY($2::uuid[]) AND `+openThen+` ORDER BY a.raised_at, a.id`, at, uids(ids))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alarm, error) {
		a, err := scanAlarm(r)
		a.ClearedAt, a.Shelved, a.Unsure = nil, nil, false
		if a.AckedAt != nil && a.AckedAt.After(at) {
			a.AckedAt, a.AckedBy, a.AckedByName, a.AckNote = nil, nil, "", ""
		}
		return a, err
	})
}

// ApprovalsThen returns the proposals that waited for a person at a time.
func (s *Store) ApprovalsThen(ctx context.Context, workspaces []string, at time.Time, limit int) ([]Approval, error) {
	return s.approvals(ctx, `SELECT `+approvalCols+` FROM approvals a WHERE a.workspace_id = ANY($1::uuid[])
		AND a.created_at <= $3 AND a.expires_at > $3 AND (a.decided_at IS NULL OR a.decided_at > $3) ORDER BY a.expires_at, a.id LIMIT $2`, uids(workspaces), limit, at)
}

// IncidentsIn returns the incidents that were open at any time in [from, to],
// the oldest first.
func (s *Store) IncidentsIn(ctx context.Context, workspaces []string, from, to time.Time, limit int) ([]Incident, error) {
	rows, err := s.db.Query(ctx, `SELECT `+incidentCols+` FROM incidents i WHERE i.workspace_id = ANY($1::uuid[])
		AND i.created_at <= $3 AND (i.closed_at IS NULL OR i.closed_at > $2) ORDER BY i.created_at DESC, i.number DESC LIMIT $4`, uids(workspaces), from, to, limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Incident, error) { return scanIncident(r) })
	slices.Reverse(list)
	return list, err
}

// AlarmSpan is when an alarm was open.
type AlarmSpan struct {
	ID         string     `json:"id"`
	ResourceID string     `json:"resourceId"`
	Name       string     `json:"name"` // of the device or asset
	Rule       string     `json:"rule"`
	Severity   string     `json:"severity"`
	RaisedAt   time.Time  `json:"raisedAt"`
	ClearedAt  *time.Time `json:"clearedAt,omitempty"`
}

// AlarmSpans returns the alarms that were open at any time in [from, to], the
// oldest first. When there are more than limit, the least severe are left out.
func (s *Store) AlarmSpans(ctx context.Context, workspaces []string, from, to time.Time, limit int) (list []AlarmSpan, more bool, err error) {
	rows, err := s.db.Query(ctx, `SELECT a.id::text, a.resource_id::text, res.name, r.name, a.severity, a.raised_at, a.cleared_at
		FROM alarms a JOIN alarm_rules r ON r.id = a.rule_id JOIN resources res ON res.id = a.resource_id
		WHERE a.workspace_id = ANY($1::uuid[]) AND a.raised_at <= $3 AND (a.cleared_at IS NULL OR a.cleared_at > $2)
		ORDER BY array_position(ARRAY['critical', 'major', 'minor', 'warning', 'info'], a.severity), a.raised_at DESC, a.id LIMIT $4`, uids(workspaces), from, to, limit+1)
	if err != nil {
		return nil, false, err
	}
	if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[AlarmSpan]); err != nil {
		return nil, false, err
	}
	if len(list) > limit {
		list, more = list[:limit], true
	}
	slices.SortStableFunc(list, func(a, b AlarmSpan) int { return a.RaisedAt.Compare(b.RaisedAt) })
	return list, more, nil
}
