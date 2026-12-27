package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
)

// Readings are checked in the transaction that stores them, so that nobody
// ever sees one that is not marked yet. The checks are calculations of the
// kind "quality". Which of them applies to a device is looked up once and
// remembered for a few seconds.

const (
	qualityFor    = 10 * time.Second // changes made on other servers count after this
	neighboursFor = 30 * time.Second
	mostNear      = 8 // neighbours that are looked at
)

// QualityKind is the kind of a calculation that holds quality checks.
const QualityKind = "quality"

// notBad is the condition that leaves out readings marked bad.
const notBad = `mark IS DISTINCT FROM 2`

// qualityCalc is a calculation with checks.
type qualityCalc struct {
	id, name, workspace string
	source              struct {
		ResourceID string            `json:"resourceId"`
		Labels     map[string]string `json:"labels"`
		Kind       model.Kind        `json:"kind"`
	}
	spec *quality.Spec

	mu     sync.Mutex
	area   *area
	areaAt time.Time
}

// area is the devices of a calculation, with their places and last readings.
type area struct {
	list []*member
	byID map[string]*member
}

type member struct {
	id       string
	lat, lon *float64
	height   *float64
	readings map[string]RawPoint // only those that nothing is wrong with
	near     []*member           // worked out when first asked for
	looked   bool
}

type qualityEntry struct {
	profile *quality.Profile // nil: nothing checks it
	calc    *qualityCalc
	problem string // why the device's own limits do not count
	at      time.Time
}

type qualityCache struct {
	mu      sync.Mutex
	at      time.Time // when calcs was read; zero: read again
	calcs   []*qualityCalc
	parents map[string]string
	devices map[string]*qualityEntry
}

// forget makes the next readings look everything up again.
func (c *qualityCache) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = time.Time{}
	c.devices = nil
}

// load returns the calculations with checks.
func (c *qualityCache) load(ctx context.Context, db dbtx) ([]*qualityCalc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < qualityFor {
		return c.calcs, nil
	}
	rows, err := db.Query(ctx, `SELECT id::text, name, workspace_id::text, spec->'source', spec->'quality' FROM calculations
		WHERE enabled AND spec->>'kind' = $1 ORDER BY created_at, id`, QualityKind)
	if err != nil {
		return nil, err
	}
	calcs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*qualityCalc, error) {
		var q qualityCalc
		var source, spec []byte
		if err := r.Scan(&q.id, &q.name, &q.workspace, &source, &spec); err != nil {
			return nil, err
		}
		err := json.Unmarshal(source, &q.source)
		if err == nil {
			q.spec, err = quality.Decode(spec)
		}
		if err != nil { // it was checked when it was saved
			slog.Error("quality checks cannot be used", "calculation", q.id, "err", err)
			q.spec = nil
		}
		q.source.Kind = cmp.Or(q.source.Kind, model.KindDevice)
		return &q, nil
	})
	if err != nil {
		return nil, err
	}
	calcs = slices.DeleteFunc(calcs, func(q *qualityCalc) bool { return q.spec == nil })
	c.parents = nil
	if len(calcs) > 0 {
		if c.parents, err = (&Store{db: db}).WorkspaceParents(ctx); err != nil {
			return nil, err
		}
	}
	c.calcs, c.at = calcs, time.Now()
	return calcs, nil
}

// pick returns the calculation that applies to a device: the one that names
// it, or else that with the most labels, or else the oldest.
func pick(calcs []*qualityCalc, parents map[string]string, r model.Resource) *qualityCalc {
	var best *qualityCalc
	rank := func(q *qualityCalc) int {
		if q.source.ResourceID != "" {
			return math.MaxInt
		}
		return len(q.source.Labels)
	}
	within := access.Ancestors(r.OwnerWorkspace, func(c string) (string, bool) { p, ok := parents[c]; return p, ok })
	for _, q := range calcs {
		if !slices.Contains(within, q.workspace) || best != nil && rank(q) <= rank(best) {
			continue
		}
		if id := q.source.ResourceID; id != "" && id != r.ID || id == "" && (q.source.Kind != r.Kind || !hasLabels(r.Labels, q.source.Labels)) {
			continue
		}
		best = q
	}
	return best
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if x, ok := have[k]; !ok || x != v {
			return false
		}
	}
	return true
}

// qualityOf returns the checks of the devices, leaving out those that have
// none.
func (s *Store) qualityOf(ctx context.Context, db dbtx, ids []string) (map[string]*qualityEntry, error) {
	c := s.quality
	calcs, err := c.load(ctx, db)
	if err != nil || len(calcs) == 0 {
		return nil, err
	}
	out := map[string]*qualityEntry{}
	var missing []string
	c.mu.Lock()
	parents, at := c.parents, c.at
	for _, id := range ids {
		if e := c.devices[id]; e != nil && time.Since(e.at) < qualityFor {
			if e.profile != nil {
				out[id] = e
			}
		} else {
			missing = append(missing, id)
		}
	}
	c.mu.Unlock()
	if len(missing) == 0 {
		return out, nil
	}
	missing = uids(missing)
	rows, err := db.Query(ctx, `SELECT `+resourceCols+` FROM resources WHERE id = ANY($1::uuid[])`, missing)
	if err != nil {
		return nil, err
	}
	devices, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Resource, error) { return scanResource(r) })
	if err != nil {
		return nil, err
	}
	found := map[string]*qualityEntry{}
	for _, id := range missing {
		found[id] = &qualityEntry{at: time.Now()}
	}
	var checked []string
	for _, d := range devices {
		if q := pick(calcs, parents, d); q != nil {
			e := found[d.ID]
			e.calc, e.profile = q, &quality.Profile{Spec: q.spec}
			if q.spec.Near != nil {
				e.profile.Neighbours = q.neighboursOf(d.ID)
			}
			checked = append(checked, d.ID)
		}
	}
	if len(checked) > 0 {
		var id, stream string
		var raw []byte
		if rows, err = db.Query(ctx, `SELECT resource_id::text, value FROM device_attributes WHERE resource_id = ANY($1::uuid[]) AND scope = 'server' AND key = $2`,
			checked, quality.LimitsKey); err != nil {
			return nil, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&id, &raw}, func() error {
			e := found[id]
			var err error
			if e.profile.Changes, err = quality.ParseChanges(raw); err != nil {
				e.problem = err.Error()
			}
			return nil
		}); err != nil {
			return nil, err
		}
		var h quality.Hold
		if rows, err = db.Query(ctx, `SELECT resource_id::text, stream, mark, until FROM quality_holds WHERE resource_id = ANY($1::uuid[])`, checked); err != nil {
			return nil, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&id, &stream, &h.Mark, &h.Until}, func() error {
			h.Stream = stream
			found[id].profile.Holds = append(found[id].profile.Holds, h)
			h.Until = nil
			return nil
		}); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.Equal(at) { // not told to forget meanwhile
		if c.devices == nil {
			c.devices = map[string]*qualityEntry{}
		}
		for id, e := range c.devices {
			if time.Since(e.at) >= qualityFor {
				delete(c.devices, id)
			}
		}
	}
	for id, e := range found {
		if c.at.Equal(at) {
			c.devices[id] = e
		}
		if e.profile != nil {
			out[id] = e
		}
	}
	return out, nil
}

// ---- Neighbours ----

// look reads the places and last readings of a calculation's devices, if
// that was not done just now. Neighbours are compared by what was known then.
func (q *qualityCalc) look(ctx context.Context, db dbtx, parents map[string]string) error {
	if q.spec.Near == nil || q.source.ResourceID != "" {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.area != nil && time.Since(q.areaAt) < neighboursFor {
		return nil
	}
	tree := []string{q.workspace}
	for i := 0; i < len(tree); i++ {
		for child, parent := range parents {
			if parent == tree[i] && !slices.Contains(tree, child) {
				tree = append(tree, child)
			}
		}
	}
	a := &area{byID: map[string]*member{}}
	rows, err := db.Query(ctx, `SELECT id::text FROM resources WHERE kind = $2 AND owner_workspace = ANY($1::uuid[]) AND labels @> $3`,
		tree, string(q.source.Kind), labelsJSON(q.source.Labels))
	if err != nil {
		return err
	}
	var id string
	var ids []string
	if _, err = pgx.ForEachRow(rows, []any{&id}, func() error {
		m := &member{id: id, readings: map[string]RawPoint{}}
		a.list, a.byID[id] = append(a.list, m), m
		ids = append(ids, id)
		return nil
	}); err != nil {
		return err
	}
	if err := a.places(ctx, db, ids); err != nil {
		return err
	}
	var streams []string // those compared, but with no * filled in
	for name, l := range q.spec.Streams {
		if l.Near != nil {
			streams = append(streams, likeOf(name))
		}
	}
	if rows, err = db.Query(ctx, `SELECT resource_id::text, stream, ts, num FROM stream_latest WHERE resource_id = ANY($1::uuid[])
		AND stream LIKE ANY($2) AND num IS NOT NULL AND COALESCE(mark, 0) = 0`, ids, streams); err != nil {
		return err
	}
	var stream string
	var p RawPoint
	if _, err = pgx.ForEachRow(rows, []any{&id, &stream, &p.TS, &p.Num}, func() error {
		a.byID[id].readings[stream] = p
		p.Num = nil
		return nil
	}); err != nil {
		return err
	}
	q.area, q.areaAt = a, time.Now()
	return nil
}

// places finds out where the devices are. A place that people set counts more
// than one that the device sends, as on the map.
func (a *area) places(ctx context.Context, db dbtx, ids []string) error {
	lat, lon := []string{"latitude", "lat"}, []string{"longitude", "lon", "lng"}
	keys := slices.Concat(lat, lon)
	known := map[string]map[string]float64{} // by device, and scope/key
	note := func(id, key string, v float64) {
		if known[id] == nil {
			known[id] = map[string]float64{}
		}
		known[id][key] = v
	}
	var id, scope, key string
	var raw []byte
	rows, err := db.Query(ctx, `SELECT resource_id::text, scope, key, value FROM device_attributes WHERE resource_id = ANY($1::uuid[]) AND key = ANY($2)`,
		ids, append(slices.Clone(keys), "elevation", "station"))
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&id, &scope, &key, &raw}, func() error {
		if key == "station" { // what a road weather station tells about itself
			var x struct {
				Elevation *float64 `json:"elevation"`
			}
			if json.Unmarshal(raw, &x) == nil && x.Elevation != nil {
				note(id, "station/elevation", *x.Elevation)
			}
			return nil
		}
		var v float64
		if json.Unmarshal(raw, &v) == nil {
			note(id, scope+"/"+key, v)
		}
		return nil
	}); err != nil {
		return err
	}
	var num *float64
	if rows, err = db.Query(ctx, `SELECT resource_id::text, stream, num FROM stream_latest WHERE resource_id = ANY($1::uuid[]) AND stream = ANY($2) AND num IS NOT NULL`,
		ids, keys); err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&id, &key, &num}, func() error { note(id, "sent/"+key, *num); return nil }); err != nil {
		return err
	}
	first := func(k map[string]float64, scope string, names []string) *float64 {
		for _, n := range names {
			if v, ok := k[scope+"/"+n]; ok {
				return &v
			}
		}
		return nil
	}
	for _, m := range a.list {
		k := known[m.id]
		for _, scope := range []string{ScopeServer, ScopeShared, "sent", ScopeClient} {
			y, x := first(k, scope, lat), first(k, scope, lon)
			if y != nil && x != nil && math.Abs(*y) <= 90 && math.Abs(*x) <= 180 {
				m.lat, m.lon = y, x
				break
			}
		}
		for _, scope := range []string{ScopeServer, ScopeShared, ScopeClient, "station"} {
			if m.height == nil {
				m.height = first(k, scope, []string{"elevation"})
			}
		}
	}
	return nil
}

// neighboursOf returns the function that gives a device its neighbours'
// readings.
func (q *qualityCalc) neighboursOf(id string) func(string, time.Time) []float64 {
	return func(stream string, at time.Time) []float64 {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.area == nil {
			return nil
		}
		var out []float64
		for _, m := range q.nearest(q.area.byID[id]) {
			if p, ok := m.readings[stream]; ok && p.TS.Sub(at).Abs() <= q.spec.Near.Within.D() {
				if out = append(out, *p.Num); len(out) == mostNear {
					break
				}
			}
		}
		return out
	}
}

// nearest lists the neighbours of a device, the closest first.
func (q *qualityCalc) nearest(m *member) []*member {
	if m == nil || m.looked || m.lat == nil {
		if m == nil {
			return nil
		}
		return m.near
	}
	m.looked = true
	n := q.spec.Near
	type other struct {
		*member
		away float64
	}
	var found []other
	for _, o := range q.area.list {
		if o == m || o.lat == nil || math.Abs(*o.lat-*m.lat)*110 > n.Km {
			continue
		}
		if n.Height > 0 && m.height != nil && o.height != nil && math.Abs(*m.height-*o.height) > n.Height {
			continue
		}
		if d := expr.Distance(*m.lat, *m.lon, *o.lat, *o.lon) / 1000; d <= n.Km {
			found = append(found, other{o, d})
		}
	}
	slices.SortFunc(found, func(a, b other) int { return cmp.Compare(a.away, b.away) })
	for _, o := range found[:min(len(found), 4*mostNear)] { // some may be quiet
		m.near = append(m.near, o.member)
	}
	return m.near
}

// ---- Checking what is written ----

// marked is what was found about the values of one sample.
type marked struct {
	results map[string]quality.Result
	extra   map[string]any // streams of the checks themselves
}

// check marks the samples of a group. It is worked out again each time the
// group is saved, so that trying again changes nothing.
func (s *Store) check(ctx context.Context, tx pgx.Tx, group []*write) error {
	ids := make([]string, 0, len(group))
	for _, w := range group {
		w.marks = nil
		ids = append(ids, w.resource)
	}
	slices.Sort(ids)
	entries, err := s.qualityOf(ctx, tx, slices.Compact(ids))
	if err != nil {
		return err
	}
	now := time.Now()
	var checked []string
	for _, w := range group {
		e := entries[w.resource]
		if e == nil || slices.Contains(checked, w.resource) {
			continue
		}
		if slices.ContainsFunc(w.samples, func(sm sample) bool { return e.profile.Checks(sm.Values, now) }) {
			checked = append(checked, w.resource)
		}
	}
	last := map[string]map[string]quality.Last{}
	if len(checked) > 0 {
		s.quality.mu.Lock()
		parents := s.quality.parents
		s.quality.mu.Unlock()
		var calcs []*qualityCalc
		for _, id := range checked {
			if q := entries[id].calc; !slices.Contains(calcs, q) {
				calcs = append(calcs, q)
			}
		}
		for _, q := range calcs {
			if err := q.look(ctx, tx, parents); err != nil {
				return err
			}
		}
		// Whoever else writes to these devices waits until this is done.
		if last, err = lastChecked(ctx, tx, checked, `ORDER BY resource_id, stream FOR UPDATE`); err != nil {
			return err
		}
	}
	for _, w := range group {
		e := entries[w.resource]
		if e != nil && !slices.Contains(checked, w.resource) {
			e = nil
		}
		if e == nil && !w.suspect {
			continue
		}
		w.marks = make([]marked, len(w.samples))
		for i, sm := range w.samples {
			m := &w.marks[i]
			if e != nil {
				if last[w.resource] == nil {
					last[w.resource] = map[string]quality.Last{}
				}
				m.results = e.profile.Check(now, sm.TS, sm.Values, last[w.resource])
				m.extra = e.profile.Summary(sm.TS, m.results, last[w.resource])
			}
			if w.suspect {
				if m.results == nil {
					m.results = map[string]quality.Result{}
				}
				for stream := range sm.Values {
					r := m.results[stream]
					r.Fail(quality.Suspect, quality.CheckInput)
					m.results[stream] = r
				}
			}
		}
	}
	return nil
}

// lastChecked reads the newest readings of devices with their marks.
func lastChecked(ctx context.Context, db dbtx, ids []string, order string) (map[string]map[string]quality.Last, error) {
	rows, err := db.Query(ctx, `SELECT resource_id::text, stream, ts, num, txt, mark, checks, quality FROM stream_latest
		WHERE resource_id = ANY($1::uuid[]) `+order, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]quality.Last{}
	for rows.Next() {
		var id, stream string
		var l quality.Last
		var num *float64
		var txt *string
		var state []byte
		if err := rows.Scan(&id, &stream, &l.TS, &num, &txt, &l.Mark, &l.Checks, &state); err != nil {
			return nil, err
		}
		l.Value = joinValue(num, txt)
		if state != nil {
			if err := json.Unmarshal(state, &l.State); err != nil {
				return nil, err
			}
		}
		if out[id] == nil {
			out[id] = map[string]quality.Last{}
		}
		out[id][stream] = l
	}
	return out, rows.Err()
}

type suspectKey struct{}

// WithSuspect marks what is written with ctx as worked out from suspect
// readings.
func WithSuspect(ctx context.Context) context.Context {
	return context.WithValue(ctx, suspectKey{}, true)
}

func suspectOf(ctx context.Context) bool {
	v, _ := ctx.Value(suspectKey{}).(bool)
	return v
}

// ---- What people decide ----

// QualityHold is what someone decided about a stream.
type QualityHold struct {
	Stream string       `json:"stream"`
	Mark   quality.Mark `json:"mark"` // good: trust it; bad: out of use
	Note   string       `json:"note"`
	Since  time.Time    `json:"since"`
	Until  *time.Time   `json:"until,omitempty"`
	SetBy  string       `json:"setBy"`
	SetAt  time.Time    `json:"setAt"`
}

// QualityHolds lists the holds on a device that count at now.
func (s *Store) QualityHolds(ctx context.Context, deviceID string, now time.Time) ([]QualityHold, error) {
	rows, err := s.db.Query(ctx, `SELECT stream, mark, note, since, until, set_by_name, set_at FROM quality_holds
		WHERE resource_id = $1::uuid AND (until IS NULL OR until > $2) ORDER BY stream`, uid(deviceID), now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (QualityHold, error) {
		var h QualityHold
		return h, r.Scan(&h.Stream, &h.Mark, &h.Note, &h.Since, &h.Until, &h.SetBy, &h.SetAt)
	})
}

// HoldQuality trusts a stream or takes it out of use, also for the readings
// there are since h.Since.
func (s *Store) HoldQuality(ctx context.Context, deviceID string, h QualityHold) error {
	defer s.quality.forget()
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, `INSERT INTO quality_holds (resource_id, stream, mark, note, since, until, set_by_name, set_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (resource_id, stream) DO UPDATE SET mark = EXCLUDED.mark, note = EXCLUDED.note,
				since = EXCLUDED.since, until = EXCLUDED.until, set_by_name = EXCLUDED.set_by_name, set_at = EXCLUDED.set_at`,
			uid(deviceID), h.Stream, int16(h.Mark), h.Note, h.Since, h.Until, h.SetBy, h.SetAt); err != nil {
			return mapErr(err)
		}
		did := "Readings of " + h.Stream + " are trusted"
		mark, checks := `CASE WHEN 'range' = ANY(checks) THEN 2 ELSE 0 END`, `array_remove(COALESCE(checks, '{}'), 'operator')`
		if h.Mark == quality.Bad {
			did = "Readings of " + h.Stream + " are left out"
			mark, checks = `2`, `array_append(array_remove(COALESCE(checks, '{}'), 'operator'), 'operator')`
		}
		if err := tx.remark(ctx, deviceID, h.Stream, h.Since, mark, checks, h.SetAt); err != nil {
			return err
		}
		if h.Since.Before(h.SetAt.Add(-time.Minute)) {
			did += " since " + h.Since.UTC().Format("Jan 2 15:04 MST")
		}
		if h.Until != nil {
			did += " until " + h.Until.UTC().Format("Jan 2 15:04 MST")
		}
		return tx.logFor(ctx, deviceID, h.SetAt, LogQuality, did+": "+h.Note, h.SetBy)
	})
	if err == nil {
		s.touch(ChangeData, deviceID)
	}
	return err
}

// EndQualityHold lets the checks decide again. With undo, the readings since
// it began get the marks that the checks gave them.
func (s *Store) EndQualityHold(ctx context.Context, deviceID, stream string, undo bool, by string, now time.Time) error {
	entries, err := s.qualityOf(ctx, s.db, []string{deviceID})
	if err != nil {
		return err
	}
	severe := []string{quality.CheckRange}
	if e := entries[deviceID]; e != nil {
		for _, r := range e.profile.Spec.Agree {
			if *r.Mark == quality.Bad {
				severe = append(severe, r.Name)
			}
		}
	}
	defer s.quality.forget()
	err = s.InTx(ctx, func(tx *Store) error {
		var since time.Time
		err := tx.db.QueryRow(ctx, `DELETE FROM quality_holds WHERE resource_id = $1::uuid AND stream = $2 RETURNING since`, uid(deviceID), stream).Scan(&since)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		did := "The checks decide about " + stream + " again"
		if undo {
			did += ", also for the readings since " + since.UTC().Format("Jan 2 15:04 MST")
			left := `array_remove(COALESCE(checks, '{}'), 'operator')`
			if err := tx.remark(ctx, deviceID, stream, since, `CASE WHEN `+left+` && $5::text[] THEN 2 WHEN cardinality(`+left+`) > 0 THEN 1 ELSE 0 END`,
				left, now, severe); err != nil {
				return err
			}
		}
		return tx.logFor(ctx, deviceID, now, LogQuality, did, by)
	})
	if err == nil {
		s.touch(ChangeData, deviceID)
	}
	return err
}

// remark gives the readings of a stream since a time other marks. The newest
// one tells since when, too.
func (s *Store) remark(ctx context.Context, deviceID, stream string, since time.Time, mark, checks string, now time.Time, more ...any) error {
	args := append([]any{uid(deviceID), stream, since, now}, more...)
	if _, err := s.db.Exec(ctx, `UPDATE stream_points SET mark = `+mark+`, checks = `+checks+`
		WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts <= $4::timestamptz + interval '1 day'`, args...); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `UPDATE stream_latest SET mark = `+mark+`, checks = `+checks+`,
		quality = COALESCE(quality, '{}') || jsonb_build_object('m', to_jsonb(LEAST(ts, $4::timestamptz)))
		WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3`, args...)
	return err
}

// ---- Showing it ----

// QualityStream is how a stream of a device is doing.
type QualityStream struct {
	Stream  string          `json:"stream"`
	TS      time.Time       `json:"ts"`
	Value   any             `json:"value"`
	Mark    *quality.Mark   `json:"mark"` // null: not checked
	Checks  []string        `json:"checks,omitempty"`
	Since   *time.Time      `json:"since,omitempty"` // when it got this mark
	Limits  *quality.Limits `json:"limits,omitempty"`
	Derived []string        `json:"derived,omitempty"`
	Day     *QualityShare   `json:"day,omitempty"`
	Week    *QualityShare   `json:"week,omitempty"`
}

// QualityShare counts the readings of a period.
type QualityShare struct {
	Readings int `json:"readings"`
	Suspect  int `json:"suspect"`
	Bad      int `json:"bad"`
}

// Quality is what the checks say about a device.
type Quality struct {
	Calculation string          `json:"calculation,omitempty"` // ID; empty: nothing checks it
	Name        string          `json:"name,omitempty"`
	Spec        *quality.Spec   `json:"spec,omitempty"`
	Changes     quality.Changes `json:"changes,omitempty"` // the device's own limits
	Problem     string          `json:"problem,omitempty"`
	Streams     []QualityStream `json:"streams"`
	Holds       []QualityHold   `json:"holds"`
	// Of the last 24 hours: how many reports came, and how many should have,
	// going by the usual time between two.
	Reports  int     `json:"reports"`
	Expected int     `json:"expected"`
	Every    float64 `json:"every"` // seconds
}

// Quality returns what the checks say about a device.
func (s *Store) Quality(ctx context.Context, deviceID string, now time.Time) (Quality, error) {
	out := Quality{Streams: []QualityStream{}}
	entries, err := s.qualityOf(ctx, s.db, []string{deviceID})
	if err != nil {
		return out, err
	}
	if out.Holds, err = s.QualityHolds(ctx, deviceID, now); err != nil {
		return out, err
	}
	e := entries[deviceID]
	if e != nil {
		out.Calculation, out.Name, out.Spec, out.Changes, out.Problem = e.calc.id, e.calc.name, e.profile.Spec, e.profile.Changes, e.problem
	}
	last, err := lastChecked(ctx, s.db, []string{uid(deviceID)}, `ORDER BY stream`)
	if err != nil {
		return out, err
	}
	for stream, l := range last[deviceID] {
		if quality.Own(stream) {
			continue
		}
		x := QualityStream{Stream: stream, TS: l.TS, Value: l.Value, Mark: l.Mark, Checks: l.Checks, Since: l.State.Since}
		if e != nil {
			x.Limits, x.Derived = e.profile.LimitsOf(stream), e.profile.Spec.Derived[stream]
		}
		out.Streams = append(out.Streams, x)
	}
	slices.SortFunc(out.Streams, func(a, b QualityStream) int { return cmp.Compare(a.Stream, b.Stream) })
	if e == nil {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT stream, count(*) FILTER (WHERE ts > $3), count(*) FILTER (WHERE ts > $3 AND mark = 1), count(*) FILTER (WHERE ts > $3 AND mark = 2),
			count(*), count(*) FILTER (WHERE mark = 1), count(*) FILTER (WHERE mark = 2)
		FROM stream_points WHERE resource_id = $1::uuid AND ts > $2 AND ts <= $4 AND mark IS NOT NULL GROUP BY stream`,
		uid(deviceID), now.Add(-7*24*time.Hour), now.Add(-24*time.Hour), now)
	if err != nil {
		return out, err
	}
	var stream string
	var day, week QualityShare
	if _, err = pgx.ForEachRow(rows, []any{&stream, &day.Readings, &day.Suspect, &day.Bad, &week.Readings, &week.Suspect, &week.Bad}, func() error {
		if i := slices.IndexFunc(out.Streams, func(x QualityStream) bool { return x.Stream == stream }); i >= 0 {
			d, w := day, week
			out.Streams[i].Day, out.Streams[i].Week = &d, &w
		}
		return nil
	}); err != nil {
		return out, err
	}
	// The checks add good_percent to each report that they looked at.
	var median *float64
	var oldest *time.Time
	if err := s.db.QueryRow(ctx, `SELECT count(*), min(ts), percentile_cont(0.5) WITHIN GROUP (ORDER BY gap) FROM (
			SELECT ts, extract(epoch FROM ts - lag(ts) OVER (ORDER BY ts))::float8 AS gap FROM stream_points
			WHERE resource_id = $1::uuid AND stream = $2 AND ts > $3 AND ts <= $4) x`,
		uid(deviceID), quality.StreamPercent, now.Add(-24*time.Hour), now).Scan(&out.Reports, &oldest, &median); err != nil {
		return out, err
	}
	if median != nil && *median > 0 && out.Reports >= 5 {
		out.Every = *median
		out.Expected = max(out.Reports, int(math.Round(now.Sub(*oldest).Seconds() / *median)))
	}
	return out, nil
}

// SetQualityLimits replaces a device's own limits; none takes them away.
func (s *Store) SetQualityLimits(ctx context.Context, deviceID string, raw json.RawMessage) error {
	c, err := quality.ParseChanges(raw)
	if err != nil {
		return &InvalidError{Msg: err.Error()}
	}
	// The limits must also make sense together with those of the checks.
	entries, err := s.qualityOf(ctx, s.db, []string{deviceID})
	if err != nil {
		return err
	}
	if e := entries[deviceID]; e != nil {
		if err := e.profile.Spec.Fits(c); err != nil {
			return &InvalidError{Msg: err.Error()}
		}
	}
	defer s.quality.forget()
	if len(c) == 0 {
		if err := s.DeleteAttribute(ctx, deviceID, ScopeServer, quality.LimitsKey); !errors.Is(err, ErrNotFound) {
			return err
		}
		return nil
	}
	return s.SetAttributes(ctx, deviceID, ScopeServer, map[string]json.RawMessage{quality.LimitsKey: raw})
}

// likeOf turns a stream pattern into one for LIKE.
func likeOf(pattern string) string {
	out := ""
	for _, c := range pattern {
		switch c {
		case '*':
			out += "%"
		case '_', '%', '\\':
			out += `\` + string(c)
		default:
			out += string(c)
		}
	}
	return out
}

// Validate checks what a person asked for.
func (h QualityHold) Validate() error {
	if h.Mark != quality.Good && h.Mark != quality.Bad {
		return fmt.Errorf("mark must be good (trust it) or bad (leave it out)")
	}
	if h.Note == "" || len([]rune(h.Note)) > 500 {
		return errors.New("say why in note, in at most 500 characters")
	}
	if h.Until != nil && !h.Until.After(h.SetAt) {
		return errors.New("until must be in the future")
	}
	if h.Since.After(h.SetAt) || h.Since.Before(h.SetAt.Add(-90*24*time.Hour)) {
		return errors.New("since must be within the last 90 days")
	}
	return nil
}

// SamplesOf returns everything a device sent from from up to and including
// to, bad readings too, oldest first. cut tells that there was more than max,
// so that the oldest are missing.
func (s *Store) SamplesOf(ctx context.Context, resourceID string, from, to time.Time, max int) (list []quality.Sample, cut bool, err error) {
	rows, err := s.db.Query(ctx, `SELECT stream, ts, num, txt FROM stream_points
		WHERE resource_id = $1::uuid AND ts > $2 AND ts <= $3 ORDER BY ts DESC LIMIT $4`, uid(resourceID), from, to, max+1)
	if err != nil {
		return nil, false, err
	}
	n := 0
	var stream string
	var ts time.Time
	var num *float64
	var txt *string
	if _, err = pgx.ForEachRow(rows, []any{&stream, &ts, &num, &txt}, func() error {
		if n++; n > max {
			cut = true
			return nil
		}
		if len(list) == 0 || !list[len(list)-1].TS.Equal(ts) {
			list = append(list, quality.Sample{TS: ts, Values: map[string]any{}})
		}
		list[len(list)-1].Values[stream] = joinValue(num, txt)
		return nil
	}); err != nil {
		return nil, false, err
	}
	if cut && len(list) > 1 {
		list = list[:len(list)-1] // it may not be whole
	}
	slices.Reverse(list)
	return list, cut, nil
}
