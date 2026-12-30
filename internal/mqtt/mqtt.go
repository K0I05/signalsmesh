// Package mqtt runs the embedded MQTT broker that devices publish to.
//
// Devices connect with their access token as the MQTT username (the password
// is ignored) and publish JSON samples to the topic "sm/v1/streams", in the
// same format as the HTTP ingest endpoint. To receive commands a device
// subscribes to "sm/v1/commands/<device ID>" and answers on
// "sm/v1/commands/result" with {"id": ..., "ok": true, "result": {...}}.
//
// Devices report client attributes as a JSON object on "sm/v1/attributes".
// A device subscribed to "sm/v1/attributes/<device ID>" receives all its
// shared attributes as one JSON object when it subscribes and whenever
// they change, whichever server the change was made on.
//
// Cameras publish pictures, as plain JPEG or PNG bytes, on "sm/v1/images".
package mqtt

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/K0I05/signalsmesh/internal/images"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Topics.
const (
	StreamsTopic       = "sm/v1/streams"         // devices publish samples here
	ImagesTopic        = "sm/v1/images"          // cameras publish pictures here
	CommandsPrefix     = "sm/v1/commands/"       // + device ID: devices subscribe here
	CommandResultTopic = "sm/v1/commands/result" // devices answer commands here
	AttributesTopic    = "sm/v1/attributes"      // devices report client attributes here
	AttributesPrefix   = "sm/v1/attributes/"     // + device ID: shared attributes are pushed here
)

// PollEvery is how often the broker checks for commands for the devices
// connected to it. Checking the database keeps several servers simple: a
// command reaches its device whichever server the device is connected to.
var PollEvery = 2 * time.Second

const redeliverAfter = 2 * time.Minute

// RecheckEvery is how often the broker checks that the tokens of connected
// devices still hold. One that was replaced, or whose device was deleted,
// is disconnected.
var RecheckEvery = 30 * time.Second

// Store is what the broker needs from storage.
type Store interface {
	DeviceByToken(ctx context.Context, token string) (model.Resource, error)
	DevicesByTokenHash(ctx context.Context, hashes [][]byte) (map[string]model.Resource, error)
	IngestMany(ctx context.Context, d model.Resource, samples []ingest.Sample) error
	Refused(deviceID, reason string)
	CameBy(ctx context.Context, deviceID, via string)
	AddImage(ctx context.Context, d model.Resource, ts time.Time, p images.Picture) (store.Image, error)
	PendingFor(ctx context.Context, deviceIDs []string, redeliverAfter time.Duration) ([]string, error)
	TakeCommands(ctx context.Context, deviceID string, redeliverAfter time.Duration) ([]store.Command, error)
	FinishCommand(ctx context.Context, deviceID, id string, ok bool, result json.RawMessage, errMsg string) (store.Command, error)
	SetAttributes(ctx context.Context, deviceID, scope string, values map[string]json.RawMessage) error
	AttributeMap(ctx context.Context, deviceID, scope string) (map[string]json.RawMessage, error)
	SharedAttrsChanged(ctx context.Context, deviceIDs []string) (map[string]time.Time, error)
}

// Broker wraps the embedded MQTT server.
type Broker struct {
	srv  *mochi.Server
	stop chan struct{}
}

// Start listens on addr (for example ":1883") and serves until Close.
func Start(addr string, db Store) (*Broker, error) {
	return StartTLS(addr, "", nil, db)
}

// StartTLS listens on addr without encryption, on tlsAddr with it, or on both.
// An empty address leaves that one out.
func StartTLS(addr, tlsAddr string, cfg *tls.Config, db Store) (*Broker, error) {
	srv := mochi.New(&mochi.Options{InlineClient: true, Logger: slog.Default().With("component", "mqtt")})
	h := &hook{db: db, clients: map[*mochi.Client]*session{}, attrSent: map[string]time.Time{}}
	if err := srv.AddHook(h, nil); err != nil {
		return nil, err
	}
	if addr != "" {
		if err := srv.AddListener(listener{listeners.NewTCP(listeners.Config{Type: "tcp", ID: "tcp", Address: addr}), srv}); err != nil {
			return nil, err
		}
	}
	if tlsAddr != "" {
		if cfg == nil {
			return nil, errors.New("mqtt: encryption needs a certificate")
		}
		if err := srv.AddListener(listener{listeners.NewTCP(listeners.Config{Type: "tcp", ID: "tls", Address: tlsAddr, TLSConfig: cfg}), srv}); err != nil {
			_ = srv.Close() // frees the other address
			return nil, err
		}
	}
	go func() {
		if err := srv.Serve(); err != nil {
			slog.Error("mqtt broker stopped", "err", err)
		}
	}()
	b := &Broker{srv: srv, stop: make(chan struct{})}
	go b.deliver(h, time.NewTicker(PollEvery))
	go b.recheck(h, time.NewTicker(RecheckEvery))
	return b, nil
}

// listener closes its clients by itself. The way of the library asks twice for
// the same lock, and waits forever if a client leaves in between.
type listener struct {
	*listeners.TCP
	srv *mochi.Server
}

func (l listener) Close(listeners.CloseFn) {
	l.TCP.Close(func(id string) {
		for _, c := range l.srv.Clients.GetAll() {
			if c.Net.Listener == id && !c.Closed() {
				_ = l.srv.DisconnectClient(c, packets.ErrServerShuttingDown)
			}
		}
	})
}

// Close stops the broker.
func (b *Broker) Close() error {
	close(b.stop)
	return b.srv.Close()
}

// recheck ends the connections of devices whose token no longer holds, and
// notes changes to the others, such as a move to another workspace.
func (b *Broker) recheck(h *hook, t *time.Ticker) {
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
		}
		h.mu.Lock()
		hashes := make([][]byte, 0, len(h.clients))
		clients := make(map[*mochi.Client]string, len(h.clients))
		for cl, s := range h.clients {
			hashes = append(hashes, s.token)
			clients[cl] = string(s.token)
		}
		h.mu.Unlock()
		if len(hashes) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		devices, err := h.db.DevicesByTokenHash(ctx, hashes)
		cancel()
		if err != nil {
			slog.Warn("mqtt token check failed", "err", err)
			continue
		}
		for cl, token := range clients {
			d, ok := devices[token]
			h.mu.Lock()
			s := h.clients[cl]
			if s != nil && ok {
				s.device = d
			} else if s != nil {
				slog.Info("mqtt device disconnected: its token no longer holds", "device", s.device.ID)
				delete(h.clients, cl) // from now on nothing it sends counts
			}
			h.mu.Unlock()
			if s != nil && !ok {
				_ = b.srv.DisconnectClient(cl, packets.ErrNotAuthorized)
			}
		}
	}
}

// deliver publishes pending commands to subscribed devices.
func (b *Broker) deliver(h *hook, t *time.Ticker) {
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
		}
		b.pushAttributes(h)
		ids := h.subscribed(func(s *session) bool { return s.commands })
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

// pushAttributes sends shared attributes to subscribed devices whose
// attributes changed since they were last sent (or were never sent).
func (b *Broker) pushAttributes(h *hook) {
	ids := h.subscribed(func(s *session) bool { return s.attributes })
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	changed, err := h.db.SharedAttrsChanged(ctx, ids)
	if err != nil {
		slog.Warn("mqtt attribute check failed", "err", err)
		return
	}
	for _, id := range ids {
		h.mu.Lock()
		last, sent := h.attrSent[id]
		h.mu.Unlock()
		at := changed[id]
		if sent && !at.After(last) {
			continue
		}
		attrs, err := h.db.AttributeMap(ctx, id, store.ScopeShared)
		if err != nil {
			slog.Warn("mqtt attribute read failed", "device", id, "err", err)
			continue
		}
		payload, _ := json.Marshal(attrs)
		if err := b.srv.Publish(AttributesPrefix+id, payload, false, 1); err != nil {
			slog.Warn("mqtt attribute publish failed", "device", id, "err", err)
			continue
		}
		h.mu.Lock()
		h.attrSent[id] = at
		h.mu.Unlock()
	}
}

// session is what the broker knows about a connected device.
type session struct {
	device               model.Resource
	token                []byte // its hash
	commands, attributes bool   // what it subscribed to
}

type hook struct {
	mochi.HookBase
	db Store
	mu sync.Mutex
	// By connection rather than client ID: a device that comes back before
	// the broker noticed that it was gone has two for a moment.
	clients  map[*mochi.Client]*session
	attrSent map[string]time.Time // device ID -> change time last pushed
}

// subscribed lists the devices with a connection that fits.
func (h *hook) subscribed(fits func(*session) bool) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	for _, s := range h.clients {
		if fits(s) {
			seen[s.device.ID] = true
		}
	}
	return slices.Collect(maps.Keys(seen))
}

// of returns the device of a connection.
func (h *hook) of(cl *mochi.Client) (model.Resource, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.clients[cl]; s != nil {
		return s.device, true
	}
	return model.Resource{}, false
}

func (h *hook) ID() string { return "signalsmesh-devices" }

func (h *hook) Provides(b byte) bool {
	return bytes.Contains([]byte{mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnPublish, mochi.OnDisconnect,
		mochi.OnSubscribed, mochi.OnUnsubscribed, mochi.OnSessionEstablished}, []byte{b})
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
	// Client IDs are only unique for one device. Otherwise two devices that
	// use the same one would end each other's connections, and one would get
	// what waited for the other.
	cl.ID = d.ID + "/" + cl.ID
	h.mu.Lock()
	h.clients[cl] = &session{device: d, token: store.HashToken(token)}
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
		return topic == StreamsTopic || topic == CommandResultTopic || topic == AttributesTopic || topic == ImagesTopic
	}
	dev, ok := h.of(cl)
	return ok && (topic == CommandsPrefix+dev.ID || topic == AttributesPrefix+dev.ID)
}

// OnSessionEstablished takes over the subscriptions of a kept session: such
// a device need not subscribe again.
func (h *hook) OnSessionEstablished(cl *mochi.Client, pk packets.Packet) {
	for filter := range cl.State.Subscriptions.GetAll() {
		h.subscribe(cl, filter, true)
	}
}

func (h *hook) OnSubscribed(cl *mochi.Client, pk packets.Packet, reasonCodes []byte) {
	for i, f := range pk.Filters {
		if i >= len(reasonCodes) || reasonCodes[i] < 0x80 {
			h.subscribe(cl, f.Filter, true)
		}
	}
}

func (h *hook) OnUnsubscribed(cl *mochi.Client, pk packets.Packet) {
	for _, f := range pk.Filters {
		h.subscribe(cl, f.Filter, false)
	}
}

// subscribe notes whether a connection is subscribed to a topic.
func (h *hook) subscribe(cl *mochi.Client, filter string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.clients[cl]
	if s == nil {
		return
	}
	switch filter {
	case CommandsPrefix + s.device.ID:
		s.commands = on
	case AttributesPrefix + s.device.ID:
		if s.attributes = on; on {
			delete(h.attrSent, s.device.ID) // send the current values to the new subscriber
		}
	}
}

func (h *hook) OnDisconnect(cl *mochi.Client, err error, expire bool) {
	h.mu.Lock()
	delete(h.clients, cl)
	h.mu.Unlock()
}

func (h *hook) OnPublish(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	dev, ok := h.of(cl)
	if cl.Net.Inline {
		return pk, nil
	}
	if ok && pk.TopicName == CommandResultTopic {
		return pk, h.commandResult(dev, pk.Payload)
	}
	if ok && pk.TopicName == AttributesTopic {
		return pk, h.clientAttributes(dev, pk.Payload)
	}
	if ok && pk.TopicName == ImagesTopic {
		return pk, h.image(dev, pk.Payload)
	}
	if !ok || pk.TopicName != StreamsTopic {
		return pk, packets.ErrRejectPacket
	}
	samples, err := ingest.ParseMany(pk.Payload, time.Now())
	if err != nil {
		slog.Warn("mqtt payload rejected", "device", dev.ID, "err", err)
		h.db.Refused(dev.ID, err.Error())
		return pk, packets.ErrRejectPacket
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.db.IngestMany(ctx, dev, samples); err != nil {
		slog.Warn("mqtt sample not stored", "device", dev.ID, "err", err)
		return pk, errors.Join(packets.ErrRejectPacket, err)
	}
	h.db.CameBy(ctx, dev.ID, store.ViaMQTT)
	return pk, nil
}

func (h *hook) image(dev model.Resource, payload []byte) error {
	pic, err := images.Parse(payload)
	if err != nil {
		slog.Warn("mqtt picture rejected", "device", dev.ID, "err", err)
		return packets.ErrRejectPacket
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := h.db.AddImage(ctx, dev, time.Now(), pic); err != nil {
		slog.Warn("mqtt picture not stored", "device", dev.ID, "err", err)
		return errors.Join(packets.ErrRejectPacket, err)
	}
	h.db.CameBy(ctx, dev.ID, store.ViaMQTT)
	return nil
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

func (h *hook) clientAttributes(dev model.Resource, payload []byte) error {
	values, err := model.ParseAttributes(payload)
	if err != nil {
		slog.Warn("mqtt attributes rejected", "device", dev.ID, "err", err)
		return packets.ErrRejectPacket
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.db.SetAttributes(ctx, dev.ID, store.ScopeClient, values); err != nil {
		slog.Warn("mqtt attributes not stored", "device", dev.ID, "err", err)
		return packets.ErrRejectPacket
	}
	return nil
}
