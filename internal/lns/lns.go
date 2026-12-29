// Package lns connects the LoRaWAN network server to SignalsMesh: devices,
// keys and counters live in Postgres (keys sealed with the server key),
// uplinks become stream values through each device's payload format, and
// "downlink" commands go out in the device's next receive window.
package lns

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/lorawan"
	"github.com/K0I05/signalsmesh/internal/store"
)

// DownlinkCommand is the command name that sends bytes to a LoRaWAN
// device. Params: {"fPort": 10, "data": "0102ff"} (hex, or base64 with
// "encoding": "base64"), optionally "confirmed": true.
const DownlinkCommand = "downlink"

// Backend implements lorawan.Backend on the store.
type Backend struct {
	DB     *store.Store
	Sealer *auth.Sealer
	Log    *slog.Logger
}

func aad(resourceID, field string) string { return "lorawan:" + resourceID + ":" + field }

// SealKey seals a key for a device's row.
func SealKey(s *auth.Sealer, resourceID, field string, k lorawan.Key) (string, error) {
	return s.Seal(k.String(), aad(resourceID, field))
}

func (b *Backend) open(resourceID, field, sealed string) (lorawan.Key, error) {
	if sealed == "" {
		return lorawan.Key{}, errors.New("no key")
	}
	plain, err := b.Sealer.Open(sealed, aad(resourceID, field))
	if err != nil {
		return lorawan.Key{}, err
	}
	return lorawan.ParseKey(plain)
}

func (b *Backend) session(d store.LoRaDevice) (*lorawan.Session, error) {
	s := &lorawan.Session{Ref: d.ResourceID, FCntUp: d.FCntUp, FCntDown: uint32(d.FCntDown),
		RelaxFCnt: d.RelaxFCnt, Class: d.Class, JoinNonce: uint32(d.JoinNonce)}
	dd := d
	s.Data = &dd
	if len(d.MACState) > 0 {
		json.Unmarshal(d.MACState, &s.ADR)
	}
	if d.LastGateway != "" {
		s.LastGateway, _ = lorawan.ParseEUI(d.LastGateway)
	}
	var err error
	if s.DevEUI, err = lorawan.ParseEUI(d.DevEUI); err != nil {
		return nil, err
	}
	if d.JoinEUI != "" {
		if s.JoinEUI, err = lorawan.ParseEUI(d.JoinEUI); err != nil {
			return nil, err
		}
	}
	if d.AppKey != "" {
		k, err := b.open(d.ResourceID, "app_key", d.AppKey)
		if err != nil {
			return nil, fmt.Errorf("device %s: %w", d.DevEUI, err)
		}
		s.AppKey = &k
	}
	for _, n := range d.DevNonces {
		s.DevNonces = append(s.DevNonces, uint16(n))
	}
	if d.DevAddr != "" && d.NwkSKey != "" {
		if s.DevAddr, err = lorawan.ParseDevAddr(d.DevAddr); err != nil {
			return nil, err
		}
		if s.NwkSKey, err = b.open(d.ResourceID, "nwk_s_key", d.NwkSKey); err != nil {
			return nil, err
		}
		if s.AppSKey, err = b.open(d.ResourceID, "app_s_key", d.AppSKey); err != nil {
			return nil, err
		}
		s.Active = true
	}
	return s, nil
}

func (b *Backend) ByDevEUI(ctx context.Context, eui lorawan.EUI) (*lorawan.Session, error) {
	d, err := b.DB.LoRaDeviceByEUI(ctx, eui.String())
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return b.session(d)
}

func (b *Backend) ByDevAddr(ctx context.Context, addr lorawan.DevAddr) ([]*lorawan.Session, error) {
	ds, err := b.DB.LoRaDevicesByAddr(ctx, addr.String())
	if err != nil {
		return nil, err
	}
	var out []*lorawan.Session
	for _, d := range ds {
		s, err := b.session(d)
		if err != nil {
			b.Log.Warn("lorawan: unreadable device keys", "devEUI", d.DevEUI, "err", err)
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (b *Backend) Save(ctx context.Context, s *lorawan.Session) error {
	mac, err := json.Marshal(s.ADR)
	if err != nil {
		return err
	}
	joined := s.AppKey != nil && s.FCntUp < 0
	if !joined {
		return b.DB.SaveLoRaCounters(ctx, s.Ref, s.FCntUp, int64(s.FCntDown), mac)
	}
	d := store.LoRaDevice{ResourceID: s.Ref, DevAddr: s.DevAddr.String(), FCntUp: s.FCntUp,
		FCntDown: int64(s.FCntDown), JoinNonce: int32(s.JoinNonce), MACState: mac}
	if d.NwkSKey, err = SealKey(b.Sealer, s.Ref, "nwk_s_key", s.NwkSKey); err != nil {
		return err
	}
	if d.AppSKey, err = SealKey(b.Sealer, s.Ref, "app_s_key", s.AppSKey); err != nil {
		return err
	}
	for _, n := range s.DevNonces {
		d.DevNonces = append(d.DevNonces, int32(n))
	}
	return b.DB.SaveLoRaSession(ctx, d, true)
}

func (b *Backend) GatewayKnown(ctx context.Context, eui lorawan.EUI) (bool, error) {
	_, err := b.DB.GetGateway(ctx, eui.String())
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (b *Backend) GatewaySeen(ctx context.Context, eui lorawan.EUI, addr string) {
	if err := b.DB.GatewaySeen(ctx, eui.String(), addr); err != nil {
		b.Log.Warn("lorawan: could not record a gateway", "gateway", eui.String(), "err", err)
	}
}

func (b *Backend) Joined(ctx context.Context, s *lorawan.Session) {}

// Claim lets one server handle a frame heard by several.
func (b *Backend) Claim(ctx context.Context, hash [32]byte) (bool, error) {
	return b.DB.ClaimFrame(ctx, hash[:])
}

// ClassCPending lists Class C devices with a downlink waiting.
func (b *Backend) ClassCPending(ctx context.Context) ([]lorawan.EUI, error) {
	ids, err := b.DB.ClassCPending(ctx, DownlinkCommand)
	if err != nil {
		return nil, err
	}
	var out []lorawan.EUI
	for _, id := range ids {
		if e, err := lorawan.ParseEUI(id); err == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// Uplink decodes the payload with the device's format and stores it with
// the radio details (lora.rssi, lora.snr).
func (b *Backend) Uplink(ctx context.Context, s *lorawan.Session, u *lorawan.Uplink) {
	d, _ := s.Data.(*store.LoRaDevice)
	res, err := b.DB.GetResource(ctx, s.Ref)
	if err != nil {
		b.Log.Warn("lorawan: uplink for a missing device", "devEUI", s.DevEUI.String(), "err", err)
		return
	}
	values := map[string]any{"lora.rssi": u.RSSI, "lora.snr": u.SNR}
	if u.FPort > 0 {
		var c lorawan.Codec
		if d != nil && len(d.Codec) > 0 {
			json.Unmarshal(d.Codec, &c)
		}
		decoded, err := c.Decode(u.FPort, u.Payload)
		if decoded == nil {
			decoded = map[string]any{}
		}
		if err != nil {
			b.Log.Warn("lorawan: payload did not decode", "device", res.Name, "port", u.FPort, "err", err)
			decoded["payload"] = hex.EncodeToString(u.Payload)
			if err := b.DB.AddFailures(ctx, res.ID, []store.Failure{{TS: u.Time, Reason: "The payload did not decode: " + err.Error()}}); err != nil {
				b.Log.Warn("lorawan: could not note the failure", "device", res.Name, "err", err)
			}
		}
		for k, v := range decoded {
			if ingest.ValidStream(k) {
				values[k] = v
			}
		}
	}
	err = b.DB.IngestMany(ctx, res, []ingest.Sample{{TS: u.Time, Values: values}})
	if err != nil {
		b.Log.Warn("lorawan: uplink not stored", "device", res.Name, "err", err)
	}
	if err := b.DB.LoRaSeen(ctx, s.Ref, u.RSSI, u.SNR, u.Gateway.String()); err != nil {
		b.Log.Warn("lorawan: could not record the uplink", "device", res.Name, "err", err)
	}
}

// DownlinkParams is what a downlink command carries.
type DownlinkParams struct {
	FPort     int    `json:"fPort"`
	Data      string `json:"data"`
	Encoding  string `json:"encoding"` // hex (default) or base64
	Confirmed bool   `json:"confirmed"`
}

// ParseDownlink checks a downlink command's params and returns the bytes.
func ParseDownlink(raw json.RawMessage) (DownlinkParams, []byte, error) {
	var p DownlinkParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, nil, errors.New(`params must be {"fPort": 1-223, "data": "<hex>"}`)
	}
	if p.FPort < 1 || p.FPort > 223 {
		return p, nil, errors.New("fPort must be 1 to 223")
	}
	var b []byte
	var err error
	enc := strings.ToLower(p.Encoding)
	switch enc {
	case "", "hex":
		b, err = hex.DecodeString(strings.ReplaceAll(p.Data, " ", ""))
	case "base64":
		b, err = base64.StdEncoding.DecodeString(p.Data)
	default:
		return p, nil, errors.New("encoding is hex or base64")
	}
	if err != nil {
		if enc == "" {
			enc = "hex"
		}
		return p, nil, fmt.Errorf("data is not valid %s", enc)
	}
	if len(b) > 242 {
		return p, nil, errors.New("a downlink carries at most 242 bytes")
	}
	return p, b, nil
}

func (b *Backend) NextDownlink(ctx context.Context, s *lorawan.Session) (*lorawan.Queued, error) {
	for i := 0; i < 5; i++ {
		c, err := b.DB.TakeCommandNamed(ctx, s.Ref, DownlinkCommand)
		if err != nil || c == nil {
			return nil, err
		}
		p, data, err := ParseDownlink(c.Params)
		if err != nil {
			b.DB.FinishCommand(ctx, s.Ref, c.ID, false, nil, err.Error())
			continue
		}
		return &lorawan.Queued{ID: c.ID, FPort: p.FPort, Payload: data, Confirmed: p.Confirmed}, nil
	}
	return nil, nil
}

func (b *Backend) DownlinkDone(ctx context.Context, s *lorawan.Session, id string, err error) {
	msg := ""
	var result json.RawMessage
	if err != nil {
		msg = err.Error()
	} else {
		result = json.RawMessage(`{"sent":true}`)
	}
	if _, ferr := b.DB.FinishCommand(ctx, s.Ref, id, err == nil, result, msg); ferr != nil {
		b.Log.Warn("lorawan: could not record a downlink result", "command", id, "err", ferr)
	}
}
