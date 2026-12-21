package engine

import (
	"context"
	"testing"
	"time"
)

// Two engines on one database: only one leads, and the other takes over
// when the first stops.
func TestLeaderElection(t *testing.T) {
	f := newFixture(t, "engine_leader")
	a, b := New(f.db), New(f.db)
	ctxA, stopA := context.WithCancel(context.Background())
	ctxB, stopB := context.WithCancel(context.Background())
	defer stopB()
	doneA := make(chan struct{})
	go func() { a.Run(ctxA, 50*time.Millisecond); close(doneA) }()
	waitFor(t, a.Leading)
	go b.Run(ctxB, 50*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	if b.Leading() {
		t.Fatal("two leaders")
	}
	stopA()
	<-doneA
	waitFor(t, b.Leading)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met in 2s")
}
