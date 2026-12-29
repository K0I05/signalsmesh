package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("not within %s: %s", d, what)
}

// server is an engine with database connections of its own, as in a process
// of its own.
type server struct {
	eng  *Engine
	db   *store.Store
	stop context.CancelFunc
	done chan struct{}
}

func startServer(t *testing.T, url string, every time.Duration, up func(*Engine)) *server {
	t.Helper()
	db, err := store.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{eng: New(db), db: db, done: make(chan struct{})}
	if up != nil {
		up(s.eng)
	}
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	go func() { s.eng.Run(ctx, every); db.Close(); close(s.done) }()
	return s
}

func (s *server) working() bool { ok, _ := s.eng.Working(); return ok }

func (s *server) leave() { s.stop(); <-s.done }

// A server that joins takes its share, and one that stops hands over at once.
func TestServersJoinAndLeave(t *testing.T) {
	url := testdb.URL(t, "engine_servers")
	f := fixtureAt(t, url, "engine_servers")
	a := startServer(t, url, 100*time.Millisecond, nil)
	waitFor(t, "the first server works", 5*time.Second, a.working)
	b := startServer(t, url, 100*time.Millisecond, nil)
	waitFor(t, "both servers know of each other", 5*time.Second, func() bool {
		_, n := a.eng.Working()
		_, m := b.eng.Working()
		return n == 2 && m == 2
	})
	if n := a.eng.share(queueBuckets); n != queueBuckets/2 {
		t.Errorf("one of two servers takes %d buckets", n)
	}
	a.leave()
	var n, id int64
	if err := f.db.Pool().QueryRow(f.ctx, `SELECT count(*), max(id) FROM engine_servers`).Scan(&n, &id); err != nil || n != 1 || id != b.eng.member.id.Load() {
		t.Fatalf("%d servers left, the last is %d, %v", n, id, err)
	}
	b.leave()
}

// While a server with an older version leads, a new one keeps out.
func TestOlderLeader(t *testing.T) {
	url := testdb.URL(t, "engine_older")
	f := fixtureAt(t, url, "engine_older")
	conn, err := f.db.Pool().Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(f.ctx, `SELECT pg_advisory_lock($1)`, 0x5349474e414c53); err != nil {
		t.Fatal(err)
	}
	a := startServer(t, url, 100*time.Millisecond, nil)
	defer a.leave()
	time.Sleep(500 * time.Millisecond)
	if a.working() {
		t.Fatal("works next to an older leader")
	}
	if _, err := conn.Exec(f.ctx, `SELECT pg_advisory_unlock($1)`, 0x5349474e414c53); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "works once the older one is gone", 5*time.Second, a.working)
}

// A server that was given up cannot change anything for the work it had.
func TestGivenUpServerIsRefused(t *testing.T) {
	f := newFixture(t, "engine_refused")
	d := f.device("d", nil)
	calc := f.calc("c", `{"source":{"resourceId":"`+d+`"},"outputs":[{"stream":"x","expr":"v"}]}`)
	auto := f.auto("a", `{"source":{"resourceId":"`+d+`"},"on":"data","inputs":{"v":{"stream":"v"}},"steps":[{"type":"command","command":"go"}]}`)
	raw, _ := json.Marshal(map[string]any{"source": map[string]any{"deviceId": d, "stream": "v"}, "condition": map[string]any{"op": "gt", "value": 1}})
	rule, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "r", Spec: raw, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.write(d, "v", f.now, 5)

	join := func() *store.Member {
		m, err := f.db.Join(f.ctx, "test", "")
		if err != nil || m == nil {
			t.Fatal(m, err)
		}
		return m
	}
	old, next := join(), join()
	defer next.Leave(f.ctx)
	take := func(m *store.Member) store.Work {
		w, err := f.db.TakeOne(f.ctx, m.ID, store.WorkRule, rule.ID, f.now)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	mine := store.WithWork(f.ctx, take(old))
	if _, err := f.db.TakeOne(f.ctx, next.ID, store.WorkRule, rule.ID, f.now); !errors.Is(err, store.ErrTaken) {
		t.Fatalf("taken from a server that is there: %v", err)
	}
	if err := f.db.WritePoints(mine, d, f.now, map[string]any{"y": 1.0}); err != nil {
		t.Fatal(err)
	}
	old.Leave(f.ctx)
	theirs := store.WithWork(f.ctx, take(next))

	for what, do := range map[string]func(context.Context) error{
		"values": func(ctx context.Context) error { return f.db.WritePoints(ctx, d, f.now, map[string]any{"y": 2.0}) },
		"attributes": func(ctx context.Context) error {
			return f.db.SetAttributes(ctx, d, store.ScopeServer, map[string]json.RawMessage{"k": json.RawMessage(`1`)})
		},
		"results": func(ctx context.Context) error {
			return f.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: d, TS: f.now, Values: map[string]any{"z": 2.0}}})
		},
		"level": func(ctx context.Context) error { return f.db.SetLevelState(ctx, calc, d, 1) },
		"run": func(ctx context.Context) error {
			return f.db.CreateRun(ctx, store.Run{AutomationID: auto, ResourceID: d, TS: f.now, Spec: []byte(`{}`), State: []byte(`{}`), Trail: []string{}}, 1, f.now)
		},
		"alarm": func(ctx context.Context) error { return f.eng.RunAlarmRule(ctx, rule) },
	} {
		if err := do(mine); !errors.Is(err, store.ErrTaken) {
			t.Errorf("%s of a server that was given up: %v", what, err)
		}
		if err := do(theirs); err != nil {
			t.Errorf("%s of the server that has it now: %v", what, err)
		}
	}
	if as, _ := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, Limit: 10}); len(as) != 1 {
		t.Errorf("%d alarms", len(as))
	}

	// The same for a run that another server goes on with.
	runs, err := f.db.TakeRuns(f.ctx, 1, f.now, time.Minute, 10)
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	if again, err := f.db.TakeRuns(f.ctx, 2, f.now.Add(2*time.Minute), time.Minute, 10); err != nil || len(again) != 1 {
		t.Fatal(again, err)
	}
	if err := f.db.SaveRun(f.ctx, runs[0]); !errors.Is(err, store.ErrTaken) {
		t.Errorf("run saved by the first server: %v", err)
	}
}

// A flow that reads another flow's results must not close a window before
// those are written, whichever server runs which.
func TestFlowWaitsForItsInput(t *testing.T) {
	f := newFixture(t, "engine_chain")
	d := f.device("m", map[string]string{"k": "m"})
	start := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	f.now = start.Add(time.Hour + 30*time.Second)
	flow := func(name, in, out, window string) store.Flow {
		return f.flow(name, map[string]any{"source": map[string]any{"labels": map[string]string{"k": "m"}, "stream": in},
			"aggregate": map[string]any{"fn": "sum", "window": window, "grace": "10s"}, "output": map[string]any{"stream": out}}, start)
	}
	second := flow("hours", "per_minute", "per_hour", "1h") // made first, so it runs first
	first := flow("minutes", "v", "per_minute", "1m")
	for i := range 60 {
		f.write(d, "v", start.Add(time.Duration(i)*time.Minute), 1)
	}
	if err := f.db.SyncWork(f.ctx, f.now, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Pool().Exec(f.ctx, `UPDATE flows SET created_at = $1`, f.now.Add(-25*time.Second)); err != nil {
		t.Fatal(err)
	}
	run := func(fl store.Flow) {
		t.Helper()
		w, err := f.db.TakeOne(f.ctx, 0, store.WorkFlow, fl.ID, f.now)
		if err != nil {
			t.Fatal(err)
		}
		if fl, err = f.db.GetFlow(f.ctx, fl.ID); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.runFlow(store.WithWork(f.ctx, w), fl, w, 10*time.Second, false); err != nil {
			t.Fatal(err)
		}
	}
	run(second)
	if got := f.points(d, "per_hour"); len(got) != 0 {
		t.Fatalf("did not wait: %v", got)
	}
	run(first)
	run(second)
	if got := f.points(d, "per_hour")[start]; got != 60 {
		t.Fatalf("got %v", got)
	}
	// One that has not run for a while holds nobody up.
	f.now = f.now.Add(time.Hour + settleWait + time.Second)
	run(second)
	if fl, _ := f.db.GetFlow(f.ctx, second.ID); !fl.Watermark.Equal(start.Add(2 * time.Hour)) {
		t.Fatalf("still waits: %v", fl.Watermark)
	}
}

// A group result whose server stopped before writing it is worked out again.
func TestRollupSurvivesItsServer(t *testing.T) {
	f := newFixture(t, "engine_rollup_lost")
	f.device("d", map[string]string{"site": "n", "kind": "x"})
	a := f.asset("N", map[string]string{"site": "n"})
	c := f.calc("sum", `{"kind":"rollup","source":{"labels":{"kind":"x"}},"to":{"label":"site","kind":"asset"},"outputs":[{"stream":"n","expr":"1","fn":"count"}],"inputs":{"v":{"stream":"v"}}}`)
	if err := f.db.MarkRollup(f.ctx, c, a, 0, f.now, []string{}); err != nil {
		t.Fatal(err)
	}
	take := func() []store.Rollup {
		rs, err := f.db.TakeRollups(f.ctx, f.now, time.Minute, 10)
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	if len(take()) != 1 || len(take()) != 0 {
		t.Fatal("not taken once")
	}
	f.now = f.now.Add(2 * time.Minute)
	rs := take()
	if len(rs) != 1 {
		t.Fatal("lost")
	}
	if err := f.db.FinishRollups(f.ctx, rs); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Minute)
	if len(take()) != 0 {
		t.Fatal("worked out again although it was finished")
	}
}

// Servers join, stop and lose their connections at random moments while data
// comes in. In the end every result is there, each crossing of a limit gave
// one alarm, and each alarm one command and one notification.
func TestNothingLostOrDoubled(t *testing.T) {
	url := testdb.URL(t, "engine_chaos")
	f := fixtureAt(t, url, "engine_chaos")
	const devices, rounds, pace = 24, 11, 700 * time.Millisecond

	var mu sync.Mutex
	hooks := map[string]int{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev Event
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		hooks[r.Header.Get("Idempotency-Key")]++
		mu.Unlock()
	}))
	defer hook.Close()
	var ids []string
	for i := range devices {
		ids = append(ids, f.device(fmt.Sprintf("d%02d", i), map[string]string{"kind": "x", "g": fmt.Sprint(i % 4), "id": fmt.Sprint(i)}))
	}
	// Counts its own results, so an item handled twice, left out or out of
	// order shows.
	f.calc("count", `{"source":{"labels":{"kind":"x"}},"inputs":{"n":{"stream":"n"},"before":{"stream":"seen","default":0}},"to":{"label":"id","kind":"device"},
		"outputs":[{"stream":"seen","expr":"n == before + 1 ? n : before"}]}`)
	auto := f.auto("act", `{"source":{"labels":{"kind":"x"}},"on":"data","mode":"change","inputs":{"n":{"stream":"n"}},"when":"n % 2 == 1","maxPerHour":1000,
		"steps":[{"type":"command","command":"act","params":{"n":"{{n}}"}}]}`)
	for g := range 4 {
		raw, _ := json.Marshal(map[string]any{"source": map[string]any{"labels": map[string]string{"g": fmt.Sprint(g)}, "stream": "limit"},
			"condition": map[string]any{"op": "gt", "value": 0}, "notify": map[string]any{"webhook": hook.URL}})
		if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: fmt.Sprintf("over %d", g), Spec: raw, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		f.flow(fmt.Sprintf("sum %d", g), map[string]any{"source": map[string]any{"labels": map[string]string{"g": fmt.Sprint(g)}, "stream": "n"},
			"aggregate": map[string]any{"fn": "count", "window": "10s", "grace": "1s"}, "output": map[string]any{"stream": "counted"}}, time.Now().Add(-time.Minute))
	}

	every := 100 * time.Millisecond
	servers := []*server{startServer(t, url, every, nil), startServer(t, url, every, nil), startServer(t, url, every, nil)}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(rand.N(600 * time.Millisecond)):
			}
			i := rand.IntN(len(servers))
			if rand.IntN(3) == 0 { // one stops and another joins
				servers[i].leave()
				servers[i] = startServer(t, url, every, nil)
				continue
			}
			// Some connections break in the middle of whatever they do.
			_, _ = f.db.Pool().Exec(f.ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
				WHERE datname = current_database() AND pid <> pg_backend_pid() AND query NOT LIKE 'fixture%' AND random() < 0.2`)
		}
	}()

	// Values go up by one; the limit is crossed and left in turn, slowly
	// enough for each rule to look in between.
	alarms := func() int {
		var n int
		for {
			if err := f.db.Pool().QueryRow(f.ctx, `SELECT count(*) + count(cleared_at) FROM alarms`).Scan(&n); err == nil {
				return n
			}
		}
	}
	keep := func(do func() error) {
		for tries := 0; ; tries++ {
			err := do()
			if err == nil {
				return
			}
			if tries > 50 {
				t.Error(err)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	began := time.Now()
	for n := 1; n <= rounds; n++ {
		ts := time.Now().UTC().Truncate(time.Millisecond)
		for _, id := range ids {
			keep(func() error {
				return f.db.WritePoints(f.ctx, id, ts, map[string]any{"n": float64(n), "limit": float64(n % 2)})
			})
		}
		waitFor(t, fmt.Sprintf("every rule saw round %d", n), 30*time.Second, func() bool { return alarms() == n*devices })
		time.Sleep(rand.N(pace))
	}
	close(stop)
	<-stopped
	// What a broken connection left half sent is due when its claim ends.
	if _, err := f.db.Pool().Exec(f.ctx, `UPDATE alarm_notices SET next_at = now()`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the queue is empty and every run done", 40*time.Second, func() bool {
		var n int
		err := f.db.Pool().QueryRow(f.ctx, `SELECT (SELECT count(*) FROM data_queue) + (SELECT count(*) FROM alarm_notices) +
			(SELECT count(*) FROM automation_runs WHERE status <> 'done')`).Scan(&n)
		return err == nil && n == 0
	})
	for _, s := range servers {
		s.leave()
	}
	// A server whose connection broke as it left still has its work until
	// another server, of which there is none now, finds it gone.
	waitFor(t, "no server is left", 20*time.Second, func() bool {
		left, _, err := f.db.DropGoneServers(f.ctx, time.Now().UTC())
		return err == nil && left == 0
	})
	f.now = time.Now().Add(15 * time.Second) // when the last window is over
	if err := f.eng.RunOnce(f.ctx); err != nil {
		t.Fatal(err)
	}

	for _, id := range ids {
		if got := f.latest(id, "seen"); got != float64(rounds) {
			t.Errorf("%s counted to %v", id, got)
		}
		cmds, err := f.db.Commands(f.ctx, id, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, c := range cmds {
			var p struct{ N any }
			_ = json.Unmarshal(c.Params, &p)
			var n int
			_, _ = fmt.Sscan(fmt.Sprint(p.N), &n)
			got = append(got, n)
		}
		slices.Sort(got)
		var want []int
		for n := 1; n <= rounds; n += 2 {
			want = append(want, n)
		}
		if !slices.Equal(got, want) {
			t.Errorf("commands for %v, want %v", got, want)
		}
		pts, err := f.db.Points(f.ctx, id, "counted", began.Add(-time.Minute), f.now, 10000)
		if err != nil {
			t.Fatal(err)
		}
		sum := 0.0
		for _, p := range pts {
			sum += p.Value.(float64)
		}
		if sum != rounds {
			t.Errorf("flows counted %v values of %d", sum, rounds)
		}
	}
	runs, err := f.db.RunLog(f.ctx, auto, 10000)
	if err != nil || len(runs) != devices*(rounds+1)/2 {
		t.Errorf("%d runs, %v", len(runs), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(hooks) != devices*rounds {
		t.Errorf("%d of %d notifications came", len(hooks), devices*rounds)
	}
	for key, n := range hooks {
		if n > 1 {
			t.Logf("%s came %d times (allowed when a connection broke right after it was sent)", key, n)
		}
	}
	f.noErrors(store.Calculations)
	f.noErrors(store.Automations)
}

// A server whose computer was in standby does not take the time it slept for
// silence, but raises the alarm of a device that stays quiet.
func TestServerWakesFromStandby(t *testing.T) {
	url := testdb.URL(t, "engine_standby")
	f := fixtureAt(t, url, "engine_standby")
	var ahead atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	labels := map[string]string{"kind": "station"}
	d := f.device("station", labels)
	spec, _ := json.Marshal(map[string]any{
		"source": map[string]any{"labels": labels, "stream": "wind_speed"}, "condition": map[string]any{"op": "silent"}, "for": "5m", "severity": "warning",
	})
	if err := f.db.WritePoints(f.ctx, d, now(), map[string]any{"wind_speed": 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "quiet", Spec: spec, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	raised := func() bool {
		as, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(as) > 0
	}
	s := startServer(t, url, 200*time.Millisecond, func(e *Engine) { e.Now = now })
	defer s.leave()
	waitFor(t, "the server works", 10*time.Second, s.working)
	ahead.Add(int64(2 * time.Hour))
	for end := time.Now().Add(aliveEvery + 2*time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if raised() {
			t.Fatal("an alarm for the time in standby")
		}
	}
	for range 6 { // the wait goes by faster, in steps too short to look like standby
		ahead.Add(int64(awayAfter - 6*time.Second))
		time.Sleep(aliveEvery + 200*time.Millisecond)
	}
	waitFor(t, "the alarm of a station that stays quiet", 5*time.Second, raised)
}
