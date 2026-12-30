package store

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/ingest"
)

// Data that failed is remembered with the reason, so that a report on data
// delivery can tell what became of each message.

const (
	failuresEvery = time.Second // how often those the server refused are written
	mostFailures  = 20000       // waiting to be written; a flood of bad data is cut there
	mostReason    = 300         // bytes
)

// Failure is why there is no data, or not all of it, of one time.
type Failure struct {
	TS     time.Time
	Reason string
}

type failureKey struct {
	resource string
	micros   int64
}

// refusals holds what the server refused until it is written, so that a
// device that keeps sending bad data does not cost a write for each message.
type refusals struct {
	writing sync.Mutex // held until those taken from next are in the database
	mu      sync.Mutex
	next    map[failureKey]string
	full    bool
	stop    chan struct{}
	done    chan struct{}
}

func (s *Store) startRefusals() {
	s.refused = &refusals{next: map[failureKey]string{}, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.refused.done)
		t := time.NewTicker(failuresEvery)
		defer t.Stop()
		for end := false; !end; {
			select {
			case <-t.C:
			case <-s.refused.stop:
				end = true
			}
			if err := s.writeRefused(context.Background()); err != nil {
				slog.Warn("could not note which data was refused", "err", err)
			}
		}
	}()
}

func (s *Store) stopRefusals() {
	if s.refused != nil {
		close(s.refused.stop)
		<-s.refused.done
	}
}

// Refused notes that a message of a device was refused before its time was
// known.
func (s *Store) Refused(id, reason string) {
	s.refuse(id, []time.Time{time.Now().Truncate(time.Second)}, reason)
}

func (s *Store) refuse(id string, times []time.Time, reason string) {
	r := s.refused
	if r == nil {
		return
	}
	reason = "Refused by the server: " + reason
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range times {
		k := failureKey{id, t.UnixMicro()}
		if _, ok := r.next[k]; !ok && len(r.next) >= mostFailures {
			if !r.full {
				slog.Warn("so much data is refused that not all of it is noted", "device", id)
			}
			r.full = true
			return
		}
		r.next[k] = reason
	}
}

// refusedFor notes samples that broke a rule or passed a quota. Any other
// error is the server's own, and the device sends them again.
func (s *Store) refusedFor(id string, samples []ingest.Sample, err error) {
	var invalid *InvalidError
	var quota *QuotaError
	if !errors.As(err, &invalid) && !errors.As(err, &quota) {
		return
	}
	now := time.Now()
	times := make([]time.Time, len(samples))
	for i, sm := range samples {
		if times[i] = sm.TS; !sane(sm.TS, now) {
			times[i] = now.Truncate(time.Second)
		}
	}
	s.refuse(id, times, err.Error())
}

func (s *Store) writeRefused(ctx context.Context) error {
	r := s.refused
	if r == nil {
		return nil
	}
	// Whoever reads the failures next must not miss those being written.
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	next := r.next
	r.next, r.full = map[failureKey]string{}, false
	r.mu.Unlock()
	if len(next) == 0 {
		return nil
	}
	ids, times, reasons := make([]string, 0, len(next)), make([]time.Time, 0, len(next)), make([]string, 0, len(next))
	for k, reason := range next {
		ids, times, reasons = append(ids, k.resource), append(times, time.UnixMicro(k.micros)), append(reasons, clip(reason))
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.insertFailures(ctx, ids, times, reasons)
}

// clip shortens a reason and leaves out what Postgres can't store.
func clip(s string) string {
	if len(s) > mostReason {
		s = s[:mostReason]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

func (s *Store) insertFailures(ctx context.Context, ids []string, times []time.Time, reasons []string) error {
	// A device may have been deleted since. The order is one everywhere, so
	// that transactions rarely deadlock.
	_, err := s.db.Exec(ctx, `INSERT INTO data_failures (resource_id, ts, reason)
		SELECT n.id, n.ts, n.reason FROM unnest($1::uuid[], $2::timestamptz[], $3::text[]) AS n(id, ts, reason)
		WHERE EXISTS (SELECT 1 FROM resources WHERE id = n.id) ORDER BY n.id, n.ts
		ON CONFLICT (resource_id, ts) DO UPDATE SET reason = EXCLUDED.reason`, ids, times, reasons)
	return err
}

// AddFailures notes what an edge node could not read from a device.
func (s *Store) AddFailures(ctx context.Context, id string, failures []Failure) error {
	byTime := map[int64]string{} // one statement can't write a row twice
	now := time.Now()
	for _, f := range failures {
		if !sane(f.TS, now) {
			return &InvalidError{Msg: "ts is in the future or before 1970; check the clock"}
		}
		byTime[f.TS.UnixMicro()] = clip(f.Reason)
	}
	ids, times, reasons := make([]string, 0, len(byTime)), make([]time.Time, 0, len(byTime)), make([]string, 0, len(byTime))
	for at, reason := range byTime {
		ids, times, reasons = append(ids, id), append(times, time.UnixMicro(at)), append(reasons, reason)
	}
	return s.insertFailures(ctx, ids, times, reasons)
}

// Failures returns those of a device in [from, to), oldest first.
func (s *Store) Failures(ctx context.Context, id string, from, to time.Time) ([]Failure, error) {
	if err := s.writeRefused(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT ts, reason FROM data_failures WHERE resource_id = $1::uuid AND ts >= $2 AND ts < $3 ORDER BY ts`, uid(id), from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Failure])
}
