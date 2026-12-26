package ascsim

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// bench is a controller whose time a test moves on.
type bench struct {
	*Controller
	t   *testing.T
	at  time.Time
	was [maxPhases + 1]int // step that each phase was in
	in  [maxPhases + 1]int // ticks in it
}

func newBench(t *testing.T, cfg Config, at time.Time) *bench {
	b := &bench{t: t, at: at}
	cfg.now = func() time.Time { return b.at }
	if cfg.Seed == 0 {
		cfg.Seed = 7
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.Controller = c
	c.db.single[standardZone] = 0
	return b
}

// run lets time pass, and holds the signals to what must always be true.
func (b *bench) run(d time.Duration, each func()) {
	b.t.Helper()
	for range int(d / (100 * time.Millisecond)) {
		b.at = b.at.Add(100 * time.Millisecond)
		b.advance()
		b.inspect()
		if each != nil {
			each()
		}
	}
}

func (b *bench) inspect() {
	b.t.Helper()
	c := b.Controller
	fail := func(format string, args ...any) {
		b.t.Helper()
		b.t.Fatalf("tick %d, plan %d, preempt %d (stage %d), flash %d: "+format+"\nrings %+v", append(append([]any{c.ticks, c.plan.running, c.pre.current, c.pre.stage, c.flash}, args...), c.rings)...)
	}
	open := func(p int) bool { g := c.ringOf(p); return g != nil && (g.step == stepGreen || g.step == stepYellow) }
	for p := 1; p <= maxPhases; p++ {
		if !open(p) {
			continue
		}
		for q := p + 1; q <= maxPhases; q++ {
			if c.ringOf(q) != nil && c.ringOf(q).step != stepRed && !c.concurrent(p, q) {
				fail("phases %d and %d are on together", p, q)
			}
		}
	}
	for n := 1; n <= maxOverlaps; n++ {
		o := c.overlaps[n]
		if o.color != stepGreen && o.color != stepYellow || c.flash != flashNone {
			continue
		}
		for q := 1; q <= maxPhases; q++ {
			included := c.db.overlap.text(n, ovIncluded)
			if open(q) && !slices.ContainsFunc(included, func(p byte) bool { return int(p) == q || c.concurrent(int(p), q) }) {
				fail("overlap %d shows %d with phase %d", n, o.color, q)
			}
		}
	}
	for p := 1; p <= maxPhases; p++ {
		step := stepRed
		if g := c.ringOf(p); g != nil {
			step = g.step
		}
		if b.in[p]++; step == b.was[p] {
			continue
		}
		if c.flash == flashNone {
			switch {
			case b.was[p] == stepGreen && step != stepYellow:
				fail("phase %d went from green to %d", p, step)
			case b.was[p] == stepGreen && c.pre.current == 0 && b.in[p] < c.param(p, minGreen)*10:
				fail("phase %d was green for %d", p, b.in[p])
			case b.was[p] == stepYellow && b.in[p] < c.param(p, yellowChange):
				fail("phase %d was yellow for %d", p, b.in[p])
			}
		}
		b.was[p], b.in[p] = step, 0
	}
}

var (
	monday = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	rushAt = monday.Add(8 * time.Hour)
)

func TestSignalsServeEveryone(t *testing.T) {
	for name, at := range map[string]time.Time{"free": monday.Add(5 * time.Hour), "morning": rushAt, "midday": monday.Add(12 * time.Hour), "evening": monday.Add(17 * time.Hour)} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, Config{}, at)
			longest := 0
			b.run(30*time.Minute, func() {
				for p := range b.phases {
					longest = max(longest, b.phases[p].waiting)
				}
			})
			if limit := 2400; longest > limit {
				t.Errorf("a call waited for %d tenths", longest)
			}
			for _, a := range b.traffic {
				t.Logf("phase %d: %d passed, %d waiting", a.phase, a.passed, a.queue)
				if a.queue > 20 {
					t.Errorf("phase %d has a queue of %d", a.phase, a.queue)
				}
			}
			want := map[string]int{"morning": 1, "midday": 2, "evening": 3}[name]
			if b.plan.running != want || b.plan.transitioning {
				t.Errorf("runs pattern %d (free status %d, transitioning %v), want %d", b.plan.running, b.plan.freeWhy, b.plan.transitioning, want)
			}
		})
	}
}

// TestSignalsStaySafe throws everything at a controller at random.
func TestSignalsStaySafe(t *testing.T) {
	for seed := range uint64(12) {
		b := newBench(t, Config{Seed: seed + 1, Traffic: 150, Version: int(seed%2) + 1}, rushAt)
		r := rand.New(rand.NewPCG(seed, 1))
		if seed%3 == 0 {
			b.db.overlap.setText(1, ovModifier, []byte{2})
			b.db.overlap.set(2, ovTrailGreen, 4)
			b.db.overlap.set(2, ovTrailYellow, 35)
			b.db.overlap.set(2, ovTrailRed, 15)
			b.db.preempt.setText(5, preCyclePhase, []byte{2, 6})
		}
		b.run(2*time.Hour, func() {
			if r.IntN(100) != 0 {
				return
			}
			k := &b.control
			switch r.IntN(16) {
			case 0:
				k.pattern = []int{0, 1, 2, 3, 4, 5, 9, 254, 255}[r.IntN(9)]
				b.contact()
			case 1:
				b.inputs.preempt[1+r.IntN(maxPreempts)] = r.IntN(3) == 0
			case 2:
				k.preempt[1+r.IntN(maxPreempts)] = r.IntN(2)
				b.contact()
			case 3:
				k.phase[0][2+r.IntN(6)] = r.IntN(256) & r.IntN(256) & r.IntN(256)
				b.contact()
			case 4:
				k.ring[2+r.IntN(7)] = r.IntN(4) & r.IntN(4)
				b.contact()
			case 5:
				b.loops[1+r.IntN(16)].fault = r.IntN(numFaults)
			case 6:
				b.inputs.localFlash = r.IntN(4) == 0
			case 7:
				b.inputs.mmuFlash = r.IntN(6) == 0
			case 8:
				b.message(msgRequest, request{id: 1 + r.IntN(200), vehicle: noVehicle, class: 1 + r.IntN(10), level: 1, strategy: 1 + r.IntN(maxStrategies), arrive: 1 + r.IntN(60), depart: 10 + r.IntN(60), received: b.ticks})
			case 9:
				k.sync, k.syncAt = r.IntN(100), b.ticks
				b.contact()
			case 10:
				b.db.single[correctionMode] = int32(2 + r.IntN(3))
			case 11:
				b.db.single[forceMode] = int32(2 + r.IntN(2))
			case 12:
				k.unit = r.IntN(256) &^ 3
				b.contact()
			default:
				b.control, b.inputs = controls{}, inputs{}
			}
		})
	}
}
