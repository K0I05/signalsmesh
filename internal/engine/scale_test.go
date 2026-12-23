package engine

import (
	"testing"
	"time"
)

// Flows and alarm rules must reach every device, however many there are.
func TestManyDevices(t *testing.T) {
	f := newFixture(t, "engine_scale")
	const n = 5200
	if _, err := f.db.Pool().Exec(f.ctx, `WITH d AS (INSERT INTO resources (kind, owner_workspace, name, labels)
		SELECT 'device', $1, 'd' || i, '{"kind": "meter"}' FROM generate_series(1, $2::int) i RETURNING id),
		p AS (INSERT INTO stream_points (resource_id, stream, ts, num) SELECT id, 'v', $3::timestamptz + s * interval '10 seconds', s FROM d, generate_series(0, 2) s)
		INSERT INTO stream_latest (resource_id, stream, ts, num) SELECT id, 'v', $3::timestamptz + interval '20 seconds', 2 FROM d`,
		f.ws, n, f.now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	fl := f.flow("avg", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"kind": "meter"}, "stream": "v"},
		"aggregate": map[string]any{"fn": "avg", "window": "1m"},
		"output":    map[string]any{"stream": "avg"},
	}, f.now.Add(-5*time.Minute))
	if err := f.eng.RunFlow(f.ctx, fl); err != nil {
		t.Fatal(err)
	}
	var devices, wrong int
	if err := f.db.Pool().QueryRow(f.ctx, `SELECT count(DISTINCT resource_id), count(*) FILTER (WHERE num <> 1)
		FROM stream_points WHERE stream = 'avg'`).Scan(&devices, &wrong); err != nil {
		t.Fatal(err)
	}
	if devices != n || wrong != 0 {
		t.Fatalf("averages for %d of %d devices, %d wrong", devices, n, wrong)
	}
	devs, err := f.eng.sources(f.ctx, f.ws, "", map[string]string{"kind": "meter"})
	if err != nil || len(devs) != n {
		t.Fatalf("%d devices for a rule, %v", len(devs), err)
	}
}
