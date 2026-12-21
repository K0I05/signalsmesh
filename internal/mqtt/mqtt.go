// Package mqtt runs the embedded MQTT broker that devices publish to.
//
// Devices connect with their access token as the MQTT username (the password
// is ignored) and publish JSON samples to the topic "sm/v1/streams", in the
// same format as the HTTP ingest endpoint. To receive commands a device
// subscribes to "sm/v1/commands/<device ID>" and answers on
// "sm/v1/commands/result" with {"id": ..., "ok": true, "result": {...}}.
package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Topics.
const (
	StreamsTopic       = "sm/v1/streams"         // devices publish samples here
	CommandsPrefix     = "sm/v1/commands/"       // + device ID: devices subscribe here
	CommandResultTopic = "sm/v1/commands/result" // devices answer commands here
)

// PollEvery is how often the broker checks for commands for the devices
// connected to it. Checking the database keeps several servers simple: a
// command reaches its device whichever server the device is connected to.
var PollEvery = 2 * time.Second

const redeliverAfter = 2 * time.Minute

// Store is what the broker needs from storage.
type Store interface {
	DeviceByToken(ctx context.Context, token string) (model.Resource, error)
	IngestMany(ctx context.Context, d model.Resource, samples []ingest.Sample) error
	PendingFor(ctx context.Context, deviceIDs []string, redeliverAfter time.Duration) ([]string, error)
	TakeCommands(ctx context.Context, deviceID string, redeliverAfter time.Duration) ([]store.Command, error)
	FinishCommand(ctx context.Context, deviceID, id string, ok bool, result json.RawMessage, errMsg string) (store.Command, error)
}

// Broker wraps the embedded MQTT server.
type Broker struct {
	srv  *mochi.Server
	stop chan struct{}
}

// Start listens on addr (for example ":1883") and serves until Close.
func Start(addr string, db Store) (*Broker, error) {
	srv := mochi.New(&mochi.Options{InlineClient: true, Logger: slog.Default().With("component", "mqtt")})
	h := &hook{db: db, devices: map[string]model.Resource{}, listening: map[string]int{}}
	if err := srv.AddHook(h, nil); err != nil {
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
	b := &Broker{srv: srv, stop: make(chan struct{})}
	go b.deliver(h)
	return b, nil
}

// Close stops the broker.
func (b *Broker) Close() error {
	close(b.stop)
	return b.srv.Close()
}

// deliver publishes pending commands to subscribed devices.
func (b *Broker) deliver(h *hook) {
	t := time.NewTicker(PollEvery)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
		}
		ids := h.listeningDevices()
		if len(ids) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		pending, err := h.db.PendingFor(ctx, ids, redeliverAfter)
		if err != nil {
			slog.Warn("mqtt command check failed", "err", err)
		}
		for _, id := range pending {
			cmds, err := h.db.TakeCommands(ctx, id, redeliverAfter)
			if err != nil {
				slog.Warn("mqtt command take failed", "device", id, "err", err)
				continue
			}
			for _, c := range cmds {
				payload, _ := json.Marshal(map[string]any{"id": c.ID, "name": c.Name, "params": c.Params, "expiresAt": c.ExpiresAt})
				if err := b.srv.Publish(CommandsPrefix+id, payload, false, 1); err != nil {
					slog.Warn("mqtt command publish failed", "device", id, "err", err)
				}
			}
		}
		cancel()
	}
}

type hook struct {
	mochi.HookBase
	db        Store
	mu        sync.Mutex
	devices   map[string]model.Resource // client ID -> device
	listening map[string]int            // device ID -> clients subscribed to its commands
	subbed    map[string]string         // client ID -> device ID, for clients subscribed to commands
}

func (h *hook) listeningDevices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.listening))
	for id := range h.listening {
		out = append(out, id)
	}
	return out
}

func (h *hook) ID() string { return "signalsmesh-devices" }

func (h *hook) Provides(b byte) bool {
	return bytes.Contains([]byte{mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnPublish, mochi.OnDisconnect,
		mochi.OnSubscribed, mochi.OnUnsubscribed}, []byte{b})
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
	h.devices[cl.ID] = d
	h.mu.Unlock()
	return true
}

// OnACLCheck lets devices publish samples and command results, and read
// only their own commands.
func (h *hook) OnACLCheck(cl *mochi.Client, topic string, write bool) bool {
	if cl.Net.Inline {
		return true
	}
	if write {
		return topic == StreamsTopic || topic == CommandResultTopic
	}
	h.mu.Lock()
	dev, ok := h.devices[cl.ID]
	h.mu.Unlock()
	return ok && topic == CommandsPrefix+dev.ID
}

func (h *hook) OnSubscribed(cl *mochi.Client, pk packets.Packet, reasonCodes []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, ok := h.devices[cl.ID]
	if !ok {
		return
	}
	for i, f := range pk.Filters {
		if f.Filter == CommandsPrefix+dev.ID && (i >= len(reasonCodes) || reasonCodes[i] < 0x80) {
			if h.subbed == nil {
				h.subbed = map[string]string{}
			}
			if _, already := h.subbed[cl.ID]; !already {
				h.subbed[cl.ID] = dev.ID
				h.listening[dev.ID]++
			}
		}
	}
}

func (h *hook) OnUnsubscribed(cl *mochi.Client, pk packets.Packet) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range pk.Filters {
		if id, ok := h.subbed[cl.ID]; ok && f.Filter == CommandsPrefix+id {
			h.forget(cl.ID)
		}
	}
}

// forget drops a client's command subscription; h.mu must be held.
func (h *hook) forget(clientID string) {
	if id, ok := h.subbed[clientID]; ok {
		delete(h.subbed, clientID)
		if h.listening[id]--; h.listening[id] <= 0 {
			delete(h.listening, id)
		}
	}
}

func (h *hook) OnDisconnect(cl *mochi.Client, err error, expire bool) {
	h.mu.Lock()
	delete(h.devices, cl.ID)
	h.forget(cl.ID)
	h.mu.Unlock()
}

func (h *hook) OnPublish(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	h.mu.Lock()
	dev, ok := h.devices[cl.ID]
	h.mu.Unlock()
	if cl.Net.Inline {
		return pk, nil
	}
	if ok && pk.TopicName == CommandResultTopic {
		return pk, h.commandResult(dev, pk.Payload)
	}
	if !ok || pk.TopicName != StreamsTopic {
		return pk, packets.ErrRejectPacket
	}
	samples, err := ingest.ParseMany(pk.Payload, time.Now())
	if err != nil {
		slog.Warn("mqtt payload rejected", "device", dev.ID, "err", err)
		return pk, packets.ErrRejectPacket
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.db.IngestMany(ctx, dev, samples); err != nil {
		slog.Warn("mqtt sample not stored", "device", dev.ID, "err", err)
		return pk, errors.Join(packets.ErrRejectPacket, err)
	}
	return pk, nil
}

func (h *hook) commandResult(dev model.Resource, payload []byte) error {
	var in struct {
		ID     string          `json:"id"`
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.Unmarshal(payload, &in); err != nil || in.ID == "" {
		slog.Warn("mqtt command result rejected", "device", dev.ID, "err", err)
		return packets.ErrRejectPacket
	}
	if len(in.Error) > 2000 {
		in.Error = in.Error[:2000]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.db.FinishCommand(ctx, dev.ID, in.ID, in.OK, in.Result, in.Error); err != nil {
		slog.Warn("mqtt command result not stored", "device", dev.ID, "command", in.ID, "err", err)
	}
	return nil
}
