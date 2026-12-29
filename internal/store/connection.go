package store

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ways in which a device sends data.
const (
	ViaMQTT        = "mqtt"
	ViaHTTP        = "http"
	ViaIntegration = "integration"
	ViaTracker     = "tracker"
)

// viaEvery is how often the time is written while the way stays the same:
// seldom, so that a hundred thousand devices are no load.
const viaEvery = 10 * time.Minute

type viaNote struct {
	via string
	at  time.Time
}

// viaNotes remembers what was written, so that not every message costs a write.
type viaNotes struct {
	mu   sync.Mutex
	last map[string]viaNote
}

// CameBy notes that data of a device was taken, and which way it came. The
// data counts more than the note, so a failure is only logged.
func (s *Store) CameBy(ctx context.Context, id, via string) {
	now := time.Now()
	n := s.vias
	if n == nil {
		return
	}
	n.mu.Lock()
	if l, ok := n.last[id]; ok && l.via == via && now.Sub(l.at) < viaEvery {
		n.mu.Unlock()
		return
	}
	if n.last == nil || len(n.last) > 200_000 {
		n.last = map[string]viaNote{}
	}
	n.last[id] = viaNote{via, now}
	n.mu.Unlock()
	if _, err := s.db.Exec(ctx, `UPDATE device_credentials SET via = $2, via_at = now() WHERE resource_id = $1::uuid`, uid(id), via); err != nil {
		slog.Warn("could not note how a device sends", "device", id, "err", err)
	}
}

// Refusal is a message of a device that was not taken.
type Refusal struct {
	TS     time.Time `json:"ts"`
	Reason string    `json:"reason"`
}

// Connection is what is known of how a device signs in by itself.
type Connection struct {
	TokenAt *time.Time `json:"tokenAt,omitempty"` // when its token was made
	Via     string     `json:"via,omitempty"`     // how it last sent data
	ViaAt   *time.Time `json:"viaAt,omitempty"`   // and when, to ten minutes
	Refused []Refusal  `json:"refused"`           // the newest messages that were not taken
}

// DeviceConnection returns that, with the messages refused since a time.
func (s *Store) DeviceConnection(ctx context.Context, id string, since time.Time) (Connection, error) {
	c := Connection{Refused: []Refusal{}}
	if err := s.db.QueryRow(ctx, `SELECT c.created_at, coalesce(c.via, ''), c.via_at
		FROM resources r LEFT JOIN device_credentials c ON c.resource_id = r.id WHERE r.id = $1::uuid`, uid(id)).Scan(&c.TokenAt, &c.Via, &c.ViaAt); err != nil {
		return c, mapErr(err)
	}
	rows, err := s.db.Query(ctx, `SELECT ts, reason FROM data_failures WHERE resource_id = $1::uuid AND ts >= $2 ORDER BY ts DESC LIMIT 3`, uid(id), since)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Refusal
		if err := rows.Scan(&f.TS, &f.Reason); err != nil {
			return c, err
		}
		c.Refused = append(c.Refused, f)
	}
	return c, rows.Err()
}

// TypeConnection is how a device of a type is connected.
type TypeConnection struct {
	ID          string
	Name        string
	WorkspaceID string
	Labels      map[string]string
	NodeID      string // the edge node that reads it as the app says
	LoRa        bool
}

// ConnectionsOfType lists the devices of a type.
func (s *Store) ConnectionsOfType(ctx context.Context, typeID string) ([]TypeConnection, error) {
	rows, err := s.db.Query(ctx, `SELECT r.id::text, r.name, r.owner_workspace::text, r.labels, coalesce(e.node_id::text, ''), l.resource_id IS NOT NULL
		FROM resources r LEFT JOIN edge_devices e ON e.resource_id = r.id LEFT JOIN lorawan_devices l ON l.resource_id = r.id
		WHERE r.device_type_id = $1::uuid AND r.kind = 'device' ORDER BY r.name, r.id`, uid(typeID))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TypeConnection, error) {
		var d TypeConnection
		var labels []byte
		if err := r.Scan(&d.ID, &d.Name, &d.WorkspaceID, &labels, &d.NodeID, &d.LoRa); err != nil {
			return d, err
		}
		return d, json.Unmarshal(labels, &d.Labels)
	})
}

// SetLoRaProfile changes the class and payload format of a LoRaWAN device. It
// keeps its keys and its session.
func (s *Store) SetLoRaProfile(ctx context.Context, id, class string, codec json.RawMessage) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_devices SET class = $2, codec = $3::jsonb WHERE resource_id = $1::uuid`, uid(id), class, string(codec))
	return err
}
