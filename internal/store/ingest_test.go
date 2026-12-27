package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func ingestFixture(t *testing.T, devices int) (*Store, string, []model.Resource) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, testdb.URL(t, "store_ingest"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, err := s.CreateWorkspace(ctx, model.Workspace{Name: "Plant", Slug: "plant"})
	if err != nil {
		t.Fatal(err)
	}
	var devs []model.Resource
	for i := range devices {
		d, _, err := s.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: fmt.Sprintf("d%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		devs = append(devs, d)
	}
	return s, ws.ID, devs
}

func (s *Store) count(t *testing.T, sql string, args ...any) (n int) {
	t.Helper()
	if err := s.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var at = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func sampleAt(n int, vals map[string]any) []ingest.Sample {
	return []ingest.Sample{{TS: at.Add(time.Duration(n) * time.Second), Values: vals}}
}

// Many devices writing at once: everything that is accepted is stored and
// counted, and a quota is used up exactly.
func TestIngestGroupsKeepQuota(t *testing.T) {
	s, ws, devs := ingestFixture(t, 40)
	ctx := context.Background()
	limit := int64(500)
	if err := s.SetQuota(ctx, Quota{WorkspaceID: ws, MaxPointsPerDay: &limit}); err != nil {
		t.Fatal(err)
	}
	var ok, refused atomic.Int64
	var wg sync.WaitGroup
	for _, d := range devs {
		wg.Go(func() {
			for i := range 10 { // 800 points in all
				err := s.IngestMany(ctx, d, sampleAt(i, map[string]any{"a": float64(i), "b": "x"}))
				var q *QuotaError
				if err == nil {
					ok.Add(1)
				} else if errors.As(err, &q) {
					refused.Add(1)
				} else {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if ok.Load() != 250 || refused.Load() != 150 {
		t.Fatalf("stored %d, refused %d", ok.Load(), refused.Load())
	}
	if n := s.count(t, `SELECT count(*) FROM stream_points`); n != 500 {
		t.Fatalf("%d points", n)
	}
	if n := s.count(t, `SELECT points_in FROM workspace_usage WHERE workspace_id = $1`, ws); n != 500 {
		t.Fatalf("%d metered", n)
	}
}

// A write the database refuses must not take others of its group with it.
func TestIngestGroupLeavesOutBadWrites(t *testing.T) {
	s, _, devs := ingestFixture(t, 9)
	ctx := context.Background()
	if err := s.DeleteResource(ctx, devs[3].ID); err != nil {
		t.Fatal(err)
	}
	var group []*write
	for i, d := range devs {
		v := any(1.0)
		if i == 6 {
			v = "a\xffb" // Postgres cannot store this
		}
		group = append(group, &write{resource: d.ID, samples: sampleAt(0, map[string]any{"a": v}), points: 1})
	}
	s.save(ctx, group)
	for i, w := range group {
		if bad := i == 3 || i == 6; bad != (w.err != nil) {
			t.Errorf("device %d: %v", i, w.err)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM stream_points`); n != 7 {
		t.Fatalf("%d points", n)
	}
}

// Every sample that changes something is queued once, in order, also when
// one group holds the same time twice.
func TestIngestQueuesChanges(t *testing.T) {
	s, ws, devs := ingestFixture(t, 2)
	ctx := context.Background()
	if _, err := s.CreateProcessor(ctx, Calculations, Processor{WorkspaceID: ws, Name: "c", Spec: []byte(`{}`), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a, b := devs[0].ID, devs[1].ID
	one := func(id string, n int, v float64) *write {
		return &write{resource: id, samples: sampleAt(n, map[string]any{"v": v}), points: 1}
	}
	group := []*write{one(b, 1, 1), one(a, 1, 1), one(a, 1, 1), one(a, 1, 2), one(a, 0, 5)}
	group[0].trail = Trail{IDs: []string{a, b}, Backfill: true}
	s.save(ctx, group)
	for _, w := range group {
		if w.err != nil {
			t.Fatal(w.err)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT resource_id::text, vals->>'v', cardinality(trail), backfill FROM data_queue ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, v string
		var n int
		var back bool
		if err := rows.Scan(&id, &v, &n, &back); err != nil {
			t.Fatal(err)
		}
		name := "a"
		if id == b {
			name = "b"
		}
		got = append(got, fmt.Sprintf("%s=%s trail=%d backfill=%t", name, v, n, back))
	}
	if want := "[b=1 trail=2 backfill=true a=1 trail=0 backfill=false a=2 trail=0 backfill=false a=5 trail=0 backfill=false]"; fmt.Sprint(got) != want {
		t.Fatalf("queued %v, want %v", got, want)
	}
	latest, err := s.Latest(ctx, a)
	if err != nil || latest["v"].Value != 2.0 {
		t.Fatalf("latest %v %v", latest, err)
	}
}

func TestUnknownIDsMatchNothing(t *testing.T) {
	s, _, devs := ingestFixture(t, 1)
	ctx := context.Background()
	if _, err := s.GetResource(ctx, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	got, err := s.ListDevices(ctx, DeviceFilter{Workspaces: []string{"nope"}, IDs: []string{"nope", devs[0].ID}})
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
}
