// Package live fans change notices out to browsers. Every server LISTENs on
// the Postgres channel the store notifies (store.LiveChannel), so a change
// written through any server reaches subscribers on all of them without a
// separate message bus.
package live

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/K0I05/signalsmesh/internal/store"
)

// Hub delivers changes to subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[*Sub]bool
	done <-chan struct{}
}

// Done is closed when the hub stops, so open streams can end and let the
// server shut down.
func (h *Hub) Done() <-chan struct{} { return h.done }

// Sub is one subscriber: changes to its resources arrive on C. A slow
// subscriber loses changes rather than holding others up; Lost reports it.
type Sub struct {
	C    chan store.Change
	ids  map[string]bool
	lost bool
	hub  *Hub
}

// Start listens until ctx ends, reconnecting after errors.
func Start(ctx context.Context, pool *pgxpool.Pool) *Hub {
	h := &Hub{subs: map[*Sub]bool{}, done: ctx.Done()}
	go func() {
		for ctx.Err() == nil {
			if err := h.listen(ctx, pool); err != nil && ctx.Err() == nil {
				slog.Warn("live listener stopped; retrying", "err", err)
				select {
				case <-ctx.Done():
				case <-time.After(2 * time.Second):
				}
			}
		}
	}()
	return h
}

// NewHub returns a hub fed only through Publish (tests).
func NewHub() *Hub { return &Hub{subs: map[*Sub]bool{}} }

func (h *Hub) listen(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+store.LiveChannel); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), "UNLISTEN "+store.LiveChannel) //nolint:errcheck
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var changes []store.Change
		if err := json.Unmarshal([]byte(n.Payload), &changes); err != nil {
			slog.Warn("live notice unreadable", "err", err)
			continue
		}
		h.Publish(changes...)
	}
}

// Publish hands changes to the subscribers that follow their resources.
func (h *Hub) Publish(changes ...store.Change) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		for _, c := range changes {
			if !s.ids[c.ID] {
				continue
			}
			select {
			case s.C <- c:
			default:
				s.lost = true
			}
		}
	}
}

// Subscribe follows changes to the given resources.
func (h *Hub) Subscribe(ids []string) *Sub {
	s := &Sub{C: make(chan store.Change, 256), ids: map[string]bool{}, hub: h}
	for _, id := range ids {
		s.ids[id] = true
	}
	h.mu.Lock()
	h.subs[s] = true
	h.mu.Unlock()
	return s
}

// Lost reports, and resets, whether changes were dropped because the
// subscriber fell behind.
func (s *Sub) Lost() bool {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	l := s.lost
	s.lost = false
	return l
}

// Close stops the subscription.
func (s *Sub) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
}
