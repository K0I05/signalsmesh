// Package outbound sends "downlink" commands for devices reached through an
// integration (The Things Stack, ChirpStack, or any webhook) back through
// that system. Every server runs a dispatcher; each command is taken with
// a row lock, so it goes out once however many servers there are.
package outbound

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/convert"
	"github.com/K0I05/signalsmesh/internal/egress"
	"github.com/K0I05/signalsmesh/internal/lns"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Secrets reads workspace secrets.
type Secrets interface {
	Get(ctx context.Context, workspaceID, name string) (string, error)
}

// Dispatcher delivers queued downlinks.
type Dispatcher struct {
	DB      *store.Store
	Secrets Secrets
	HTTP    *http.Client
}

var defaultHTTP = egress.Client(15*time.Second, true)

// Run checks for queued downlinks every interval until ctx ends.
func (d *Dispatcher) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := d.RunOnce(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("integration downlinks", "err", err)
		}
	}
}

// RunOnce sends what is queued now.
func (d *Dispatcher) RunOnce(ctx context.Context) error {
	links, err := d.DB.PendingIntegrationDownlinks(ctx, 200)
	if err != nil {
		return err
	}
	for _, l := range links {
		for {
			cmd, err := d.DB.TakeCommandNamed(ctx, l.DeviceID, lns.DownlinkCommand)
			if err != nil {
				return err
			}
			if cmd == nil {
				break
			}
			result, sendErr := d.send(ctx, l, cmd.Params)
			msg := ""
			if sendErr != nil {
				msg = sendErr.Error()
			}
			if _, err := d.DB.FinishCommand(ctx, l.DeviceID, cmd.ID, sendErr == nil, result, msg); err != nil {
				return err
			}
		}
	}
	return nil
}

// send posts one downlink; result says where it went.
func (d *Dispatcher) send(ctx context.Context, l store.IntegrationLink, params json.RawMessage) (json.RawMessage, error) {
	var sp convert.Spec
	if err := json.Unmarshal(l.Spec, &sp); err != nil || sp.Downlink == nil {
		return nil, errors.New("the integration no longer sends downlinks")
	}
	dl := sp.Downlink
	p, payload, err := lns.ParseDownlink(params)
	if err != nil {
		return nil, err
	}
	key := ""
	if dl.Secret != "" {
		if key, err = d.Secrets.Get(ctx, l.WorkspaceID, dl.Secret); err != nil {
			return nil, fmt.Errorf("secret %s: %w", dl.Secret, err)
		}
	}
	b64 := base64.StdEncoding.EncodeToString(payload)
	base := strings.TrimRight(dl.URL, "/")
	var target string
	var body any
	header := http.Header{"Content-Type": {"application/json"}}
	switch dl.Kind {
	case "ttn":
		if l.AppID == "" {
			return nil, errors.New("no application ID seen for this device yet")
		}
		target = fmt.Sprintf("%s/api/v3/as/applications/%s/webhooks/%s/devices/%s/down/push",
			base, url.PathEscape(l.AppID), url.PathEscape(dl.Webhook), url.PathEscape(l.RemoteID))
		priority := "NORMAL"
		body = map[string]any{"downlinks": []map[string]any{{"f_port": p.FPort, "frm_payload": b64, "confirmed": p.Confirmed, "priority": priority}}}
		header.Set("Authorization", "Bearer "+key)
	case "chirpstack":
		target = fmt.Sprintf("%s/api/devices/%s/queue", base, url.PathEscape(l.RemoteID))
		body = map[string]any{"queueItem": map[string]any{"confirmed": p.Confirmed, "f_port": p.FPort, "data": b64}}
		header.Set("Grpc-Metadata-Authorization", "Bearer "+key)
	case "webhook":
		target = dl.URL
		body = map[string]any{"device": l.DeviceName, "deviceId": l.DeviceID, "remote": l.RemoteID, "app": l.AppID,
			"fPort": p.FPort, "data": b64, "confirmed": p.Confirmed}
		if key != "" {
			header.Set("Authorization", "Bearer "+key)
		}
	default:
		return nil, fmt.Errorf("unknown downlink kind %q", dl.Kind)
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header = header
	client := d.HTTP
	if client == nil {
		client = defaultHTTP
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dl.Kind, err)
	}
	defer res.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s answered %d: %s", dl.Kind, res.StatusCode, strings.TrimSpace(string(reply)))
	}
	out, _ := json.Marshal(map[string]any{"via": dl.Kind, "status": res.StatusCode})
	return out, nil
}
