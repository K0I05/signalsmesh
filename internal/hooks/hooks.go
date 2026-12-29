// Package hooks saves what integrations receive or fetch: it finds the device
// of each message, adds new devices where that is allowed, and stores the
// readings.
package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strings"

	"github.com/K0I05/signalsmesh/internal/convert"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

// DeviceError is that a message has no device it can go to.
type DeviceError struct{ Msg string }

func (e *DeviceError) Error() string { return e.Msg }

// Done is what became of some messages.
type Done struct {
	Messages int // stored
	Values   int
	Unknown  int // left out, because there is no such device
}

// Deliver stores the messages of an integration. leave is for lists of more
// than one's own devices: messages for others are then left out, and not a
// mistake.
func Deliver(ctx context.Context, db *store.Store, x store.Integration, sp convert.Spec, msgs []convert.Message, leave bool) (Done, error) {
	var done Done
	if len(msgs) == 0 {
		return done, nil
	}
	tree, err := db.Descendants(ctx, x.WorkspaceID)
	if err != nil {
		return done, err
	}
	devs := map[string]*model.Resource{} // message key -> device, nil for none
	byID := map[string]model.Resource{}
	var order []string // device IDs
	samples := map[string][]ingest.Sample{}
	for _, m := range msgs {
		d, known := devs[m.Device]
		if !known {
			got, err := device(ctx, db, x, sp, tree, m.Device)
			if errors.Is(err, errUnknown) && leave {
				devs[m.Device] = nil
				done.Unknown++
				continue
			} else if errors.Is(err, errUnknown) {
				return done, &DeviceError{"no device " + m.Device + " in this workspace (turn on createDevices to add new ones)"}
			} else if err != nil {
				return done, err
			}
			d = &got
			devs[m.Device] = d
			if _, ok := byID[d.ID]; !ok {
				byID[d.ID] = got
				order = append(order, d.ID)
			}
			if sp.Downlink != nil && m.Remote != "" {
				if err := db.LinkIntegrationDevice(ctx, d.ID, x.ID, m.Remote, m.App); err != nil {
					return done, err
				}
			}
		} else if d == nil {
			done.Unknown++
			continue
		}
		samples[d.ID] = append(samples[d.ID], ingest.Sample{TS: m.TS, Values: m.Values})
		done.Messages++
		done.Values += len(m.Values)
	}
	for _, id := range order {
		if err := db.IngestMany(ctx, byID[id], samples[id]); err != nil {
			return done, err
		}
		db.CameBy(ctx, id, store.ViaIntegration)
	}
	return done, nil
}

var errUnknown = errors.New("no such device")

// device finds the device a message is for, creating it if allowed.
func device(ctx context.Context, db *store.Store, x store.Integration, sp convert.Spec, tree []string, key string) (model.Resource, error) {
	var d model.Resource
	var err error
	labelKey, byLabel := strings.CutPrefix(sp.Match, "label:")
	if byLabel {
		d, err = db.DeviceByLabel(ctx, tree, labelKey, key)
		if errors.Is(err, store.ErrConflict) {
			return d, &DeviceError{"more than one device has " + labelKey + "=" + key}
		}
	} else {
		d, err = db.DeviceByName(ctx, x.WorkspaceID, key)
	}
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return d, err
	}
	if !sp.CreateDevices {
		return d, errUnknown
	}
	if err := db.CheckCapacity(ctx, x.WorkspaceID, string(model.KindDevice), 1); err != nil {
		var full *store.QuotaError
		if errors.As(err, &full) {
			return d, &DeviceError{full.Msg}
		}
		return d, err
	}
	labels := map[string]string{}
	vehicles := sp.Preset == "traccar" // all it has are vehicles, which may stand for a night or a weekend
	if vehicles {
		labels["kind"], labels["quiet_after"] = "vehicle", "2d"
	}
	maps.Copy(labels, sp.Labels)
	if byLabel {
		labels[labelKey] = key
	}
	labels["integration"] = x.Name
	if msg := ingest.CheckLabels(labels); msg != "" {
		return d, &DeviceError{msg}
	}
	var typeID *string
	if sp.DeviceType != "" {
		typeID = &sp.DeviceType
	}
	d, _, err = db.CreateDevice(ctx, model.Resource{OwnerWorkspace: x.WorkspaceID, Name: key, Labels: labels, DeviceTypeID: typeID})
	if errors.Is(err, store.ErrConflict) { // created by a concurrent post, or a name clash with a label match
		return db.DeviceByName(ctx, x.WorkspaceID, key)
	}
	if err != nil {
		return d, err
	}
	if vehicles {
		if err := db.SetAttributes(ctx, d.ID, store.ScopeServer, map[string]json.RawMessage{vehicle.SetupKey: json.RawMessage("{}")}); err != nil {
			return d, err
		}
	}
	if err := db.Audit(ctx, x.WorkspaceID, "", "device.create", "device:"+d.ID, nil, map[string]any{"integration": x.ID}); err != nil {
		slog.Error("audit write failed", "action", "device.create", "err", err)
	}
	return d, nil
}
