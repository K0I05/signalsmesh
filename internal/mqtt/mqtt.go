// Package mqtt runs the embedded MQTT broker that devices publish to.
//
// Devices connect with their access token as the MQTT username (the password
// is ignored) and publish JSON samples to the topic "sm/v1/streams", in the
// same format as the HTTP ingest endpoint.
package mqtt

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
)

// StreamsTopic is the topic devices publish samples to.
const StreamsTopic = "sm/v1/streams"

// Store is what the broker needs from storage.
type Store interface {
	DeviceByToken(ctx context.Context, token string) (model.Resource, error)
	WritePoints(ctx context.Context, resourceID string, ts time.Time, values map[string]any) error
}

// Broker wraps the embedded MQTT server.
type Broker struct{ srv *mochi.Server }

// Start listens on addr (for example ":1883") and serves until Close.
func Start(addr string, db Store) (*Broker, error) {
	srv := mochi.New(&mochi.Options{InlineClient: false, Logger: slog.Default().With("component", "mqtt")})
	if err := srv.AddHook(&hook{db: db, devices: map[string]string{}}, nil); err != nil {
		return nil, err
	}
	if err := srv.AddListener(listeners.NewTCP(listeners.Config{Type: "tcp", ID: "tcp", Address: addr})); err != nil {
		return nil, err
	}
	go func() {
		if err := srv.Serve(); err != nil {
			slog.Error("mqtt broker stopped", "err", err)
		}
	}()
	return &Broker{srv: srv}, nil
}

// Close stops the broker.
func (b *Broker) Close() error { return b.srv.Close() }

type hook struct {
	mochi.HookBase
	db      Store
	mu      sync.Mutex
	devices map[string]string // client ID -> device ID
}

func (h *hook) ID() string { return "signalsmesh-devices" }

func (h *hook) Provides(b byte) bool {
	return bytes.Contains([]byte{mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnPublish, mochi.OnDisconnect}, []byte{b})
}

func (h *hook) OnConnectAuthenticate(cl *mochi.Client, pk packets.Packet) bool {
	token := string(pk.Connect.Username)
	if token == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := h.db.DeviceByToken(ctx, token)
	if err != nil {
		return false
	}
	h.mu.Lock()
	h.devices[cl.ID] = d.ID
	h.mu.Unlock()
	return true
}

// OnACLCheck lets devices publish samples and nothing else, for now.
func (h *hook) OnACLCheck(cl *mochi.Client, topic string, write bool) bool {
	return write && topic == StreamsTopic
}

func (h *hook) OnDisconnect(cl *mochi.Client, err error, expire bool) {
	h.mu.Lock()
	delete(h.devices, cl.ID)
	h.mu.Unlock()
}

func (h *hook) OnPublish(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	h.mu.Lock()
	deviceID := h.devices[cl.ID]
	h.mu.Unlock()
	if deviceID == "" || pk.TopicName != StreamsTopic {
		return pk, packets.ErrRejectPacket
	}
	sample, err := ingest.Parse(pk.Payload, time.Now())
	if err != nil {
		slog.Warn("mqtt payload rejected", "device", deviceID, "err", err)
		return pk, packets.ErrRejectPacket
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.db.WritePoints(ctx, deviceID, sample.TS, sample.Values); err != nil {
		slog.Error("mqtt write failed", "device", deviceID, "err", err)
		return pk, errors.Join(packets.ErrRejectPacket, err)
	}
	return pk, nil
}
