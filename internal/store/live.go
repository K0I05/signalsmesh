package store

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

// LiveChannel is the Postgres channel that carries change notices between
// servers, so browsers connected to any server hear about every change.
const LiveChannel = "sm_live"

// Change kinds.
const (
	ChangeData       = "data"       // new stream values
	ChangeAlarm      = "alarm"      // an alarm was raised, cleared or acknowledged
	ChangeAttributes = "attributes" // attributes were set or removed
	ChangeCommand    = "command"    // a command was queued, sent, answered or expired
	ChangeApproval   = "approval"   // a command was proposed, or a proposal was answered or closed
	ChangeTag        = "tag"        // a tag was hung on a device or taken off
	ChangeIncident   = "incident"   // an incident changed; the ID is the incident's
)

// LiveFlushEvery is how often pending change notices are sent. Changes to
// one resource within this time become one notice.
var LiveFlushEvery = 500 * time.Millisecond

// maxNotify keeps a notice under Postgres's 8000-byte payload limit.
const maxNotify = 7000

// Change is one notice: something of Kind changed on resource ID.
type Change struct {
	Kind string `json:"k"`
	ID   string `json:"id"`
}

type liveBuf struct {
	mu      sync.Mutex
	pending map[Change]bool
	stop    chan struct{}
	done    chan struct{}
}

// touch records a change, to be sent with the next flush.
func (s *Store) touch(kind string, ids ...string) {
	b := s.live
	if b == nil {
		return
	}
	b.mu.Lock()
	for _, id := range ids {
		if id != "" {
			b.pending[Change{Kind: kind, ID: id}] = true
		}
	}
	b.mu.Unlock()
}

func (s *Store) startLive() {
	s.live = &liveBuf{pending: map[Change]bool{}, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.live.done)
		t := time.NewTicker(LiveFlushEvery)
		defer t.Stop()
		for {
			select {
			case <-s.live.stop:
				s.flushLive()
				return
			case <-t.C:
				s.flushLive()
			}
		}
	}()
}

func (s *Store) stopLive() {
	if s.live != nil {
		close(s.live.stop)
		<-s.live.done
	}
}

// flushLive sends pending notices, several per NOTIFY up to the size limit.
func (s *Store) flushLive() {
	b := s.live
	b.mu.Lock()
	if len(b.pending) == 0 {
		b.mu.Unlock()
		return
	}
	changes := make([]Change, 0, len(b.pending))
	for c := range b.pending {
		changes = append(changes, c)
	}
	b.pending = map[Change]bool{}
	b.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for len(changes) > 0 {
		n, size := 0, 2
		for n < len(changes) && size+len(changes[n].Kind)+len(changes[n].ID)+16 < maxNotify {
			size += len(changes[n].Kind) + len(changes[n].ID) + 16
			n++
		}
		payload, _ := json.Marshal(changes[:n])
		changes = changes[n:]
		if _, err := s.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, LiveChannel, string(payload)); err != nil {
			slog.Warn("live notice not sent", "err", err)
			return
		}
	}
}
