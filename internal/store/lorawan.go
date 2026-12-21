package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// LoRaDevice is a device's LoRaWAN settings and session. Key fields hold
// sealed text; the caller seals and opens them.
type LoRaDevice struct {
	ResourceID  string          `json:"deviceId"`
	DevEUI      string          `json:"devEui"`
	JoinEUI     string          `json:"joinEui"`
	AppKey      string          `json:"-"`
	DevAddr     string          `json:"devAddr"`
	NwkSKey     string          `json:"-"`
	AppSKey     string          `json:"-"`
	FCntUp      int64           `json:"fcntUp"`
	FCntDown    int64           `json:"fcntDown"`
	DevNonces   []int32         `json:"-"`
	RelaxFCnt   bool            `json:"relaxFCnt"`
	Codec       json.RawMessage `json:"codec"`
	JoinedAt    *time.Time      `json:"joinedAt,omitempty"`
	LastSeen    *time.Time      `json:"lastSeen,omitempty"`
	LastRSSI    *float32        `json:"lastRssi,omitempty"`
	LastSNR     *float32        `json:"lastSnr,omitempty"`
	LastGateway string          `json:"lastGateway,omitempty"`
	CreatedAt   time.Time       `json:"createdAt"`
}

const loraCols = `resource_id::text, dev_eui, join_eui, app_key, dev_addr, nwk_s_key, app_s_key, fcnt_up,
	fcnt_down, dev_nonces, relax_fcnt, codec, joined_at, last_seen, last_rssi, last_snr, last_gateway, created_at`

func scanLora(r pgx.Row) (LoRaDevice, error) {
	var d LoRaDevice
	err := r.Scan(&d.ResourceID, &d.DevEUI, &d.JoinEUI, &d.AppKey, &d.DevAddr, &d.NwkSKey, &d.AppSKey,
		&d.FCntUp, &d.FCntDown, &d.DevNonces, &d.RelaxFCnt, &d.Codec, &d.JoinedAt, &d.LastSeen, &d.LastRSSI,
		&d.LastSNR, &d.LastGateway, &d.CreatedAt)
	return d, mapErr(err)
}

// PutLoRaDevice creates or replaces a device's LoRaWAN settings. With
// reset, the session is replaced by d's (ABP) or cleared (OTAA), and the
// counters start over.
func (s *Store) PutLoRaDevice(ctx context.Context, d LoRaDevice, reset bool) (LoRaDevice, error) {
	if len(d.Codec) == 0 {
		d.Codec = json.RawMessage(`{}`)
	}
	return scanLora(s.db.QueryRow(ctx, `
		INSERT INTO lorawan_devices (resource_id, dev_eui, join_eui, app_key, dev_addr, nwk_s_key, app_s_key,
			relax_fcnt, codec, fcnt_up, fcnt_down)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, -1, 0)
		ON CONFLICT (resource_id) DO UPDATE SET
			dev_eui = EXCLUDED.dev_eui, join_eui = EXCLUDED.join_eui, app_key = EXCLUDED.app_key,
			relax_fcnt = EXCLUDED.relax_fcnt, codec = EXCLUDED.codec,
			dev_addr = CASE WHEN $10 THEN EXCLUDED.dev_addr ELSE lorawan_devices.dev_addr END,
			nwk_s_key = CASE WHEN $10 THEN EXCLUDED.nwk_s_key ELSE lorawan_devices.nwk_s_key END,
			app_s_key = CASE WHEN $10 THEN EXCLUDED.app_s_key ELSE lorawan_devices.app_s_key END,
			fcnt_up = CASE WHEN $10 THEN -1 ELSE lorawan_devices.fcnt_up END,
			fcnt_down = CASE WHEN $10 THEN 0 ELSE lorawan_devices.fcnt_down END,
			joined_at = CASE WHEN $10 THEN NULL ELSE lorawan_devices.joined_at END
		RETURNING `+loraCols,
		d.ResourceID, d.DevEUI, d.JoinEUI, d.AppKey, d.DevAddr, d.NwkSKey, d.AppSKey, d.RelaxFCnt, d.Codec, reset))
}

// ResetLoRaSession forgets a joined session, so the device must join again.
func (s *Store) ResetLoRaSession(ctx context.Context, resourceID string) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_devices SET dev_addr = '', nwk_s_key = '', app_s_key = '',
		fcnt_up = -1, fcnt_down = 0, joined_at = NULL WHERE resource_id::text = $1 AND app_key <> ''`, resourceID)
	return err
}

// GetLoRaDevice returns a device's LoRaWAN settings.
func (s *Store) GetLoRaDevice(ctx context.Context, resourceID string) (LoRaDevice, error) {
	return scanLora(s.db.QueryRow(ctx, `SELECT `+loraCols+` FROM lorawan_devices WHERE resource_id::text = $1`, resourceID))
}

// LoRaDeviceByEUI finds a device by its DevEUI.
func (s *Store) LoRaDeviceByEUI(ctx context.Context, devEUI string) (LoRaDevice, error) {
	return scanLora(s.db.QueryRow(ctx, `SELECT `+loraCols+` FROM lorawan_devices WHERE dev_eui = $1`, devEUI))
}

// LoRaDevicesByAddr lists devices with a session on a DevAddr (several
// can share one; the MIC tells them apart).
func (s *Store) LoRaDevicesByAddr(ctx context.Context, devAddr string) ([]LoRaDevice, error) {
	rows, err := s.db.Query(ctx, `SELECT `+loraCols+` FROM lorawan_devices WHERE dev_addr = $1`, devAddr)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LoRaDevice, error) { return scanLora(r) })
}

// SaveLoRaSession stores session state after a join or an uplink.
func (s *Store) SaveLoRaSession(ctx context.Context, d LoRaDevice, joined bool) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_devices SET dev_addr = $2, nwk_s_key = $3, app_s_key = $4,
		fcnt_up = $5, fcnt_down = $6, dev_nonces = $7,
		joined_at = CASE WHEN $8 THEN now() ELSE joined_at END
		WHERE resource_id::text = $1`,
		d.ResourceID, d.DevAddr, d.NwkSKey, d.AppSKey, d.FCntUp, d.FCntDown, d.DevNonces, joined)
	return err
}

// SaveLoRaCounters stores the frame counters after an uplink.
func (s *Store) SaveLoRaCounters(ctx context.Context, resourceID string, fcntUp, fcntDown int64) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_devices SET fcnt_up = $2, fcnt_down = $3 WHERE resource_id::text = $1`,
		resourceID, fcntUp, fcntDown)
	return err
}

// LoRaSeen records the radio details of a device's latest uplink.
func (s *Store) LoRaSeen(ctx context.Context, resourceID string, rssi, snr float64, gateway string) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_devices SET last_seen = now(), last_rssi = $2, last_snr = $3,
		last_gateway = $4 WHERE resource_id::text = $1`, resourceID, rssi, snr, gateway)
	return err
}

// DeleteLoRaDevice removes a device's LoRaWAN settings.
func (s *Store) DeleteLoRaDevice(ctx context.Context, resourceID string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM lorawan_devices WHERE resource_id::text = $1`, resourceID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Gateway is a LoRaWAN gateway allowed to forward packets.
type Gateway struct {
	EUI         string     `json:"eui"`
	WorkspaceID string     `json:"workspaceId"`
	Name        string     `json:"name"`
	LastSeen    *time.Time `json:"lastSeen,omitempty"`
	LastAddr    string     `json:"lastAddr,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

const gatewayCols = `eui, workspace_id::text, name, last_seen, last_addr, created_at`

func scanGateway(r pgx.Row) (Gateway, error) {
	var g Gateway
	err := r.Scan(&g.EUI, &g.WorkspaceID, &g.Name, &g.LastSeen, &g.LastAddr, &g.CreatedAt)
	return g, mapErr(err)
}

// CreateGateway registers a gateway.
func (s *Store) CreateGateway(ctx context.Context, g Gateway) (Gateway, error) {
	return scanGateway(s.db.QueryRow(ctx, `INSERT INTO lorawan_gateways (eui, workspace_id, name)
		VALUES ($1, $2, $3) RETURNING `+gatewayCols, g.EUI, g.WorkspaceID, g.Name))
}

// GetGateway returns one gateway.
func (s *Store) GetGateway(ctx context.Context, eui string) (Gateway, error) {
	return scanGateway(s.db.QueryRow(ctx, `SELECT `+gatewayCols+` FROM lorawan_gateways WHERE eui = $1`, eui))
}

// Gateways lists the gateways of some workspaces.
func (s *Store) Gateways(ctx context.Context, workspaceIDs []string) ([]Gateway, error) {
	rows, err := s.db.Query(ctx, `SELECT `+gatewayCols+` FROM lorawan_gateways
		WHERE workspace_id::text = ANY($1) ORDER BY name`, workspaceIDs)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Gateway, error) { return scanGateway(r) })
}

// DeleteGateway unregisters a gateway.
func (s *Store) DeleteGateway(ctx context.Context, eui string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM lorawan_gateways WHERE eui = $1`, eui)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// GatewaySeen records a gateway's latest contact (at most once a minute,
// to keep writes down).
func (s *Store) GatewaySeen(ctx context.Context, eui, addr string) error {
	_, err := s.db.Exec(ctx, `UPDATE lorawan_gateways SET last_seen = now(), last_addr = $2
		WHERE eui = $1 AND (last_seen IS NULL OR last_seen < now() - interval '1 minute' OR last_addr <> $2)`, eui, addr)
	return err
}

// TakeCommandNamed marks the oldest queued command of a kind as sent and
// returns it, for devices that can take one at a time (LoRaWAN downlinks).
func (s *Store) TakeCommandNamed(ctx context.Context, deviceID, name string) (*Command, error) {
	c, err := scanCommand(s.db.QueryRow(ctx, `
		UPDATE device_commands SET status = 'sent', sent_at = now()
		WHERE id = (
			SELECT id FROM device_commands
			WHERE resource_id::text = $1 AND name = $2 AND status = 'queued' AND expires_at > now()
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+commandCols, deviceID, name))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}
