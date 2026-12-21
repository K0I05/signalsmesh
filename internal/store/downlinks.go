package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// IntegrationLink ties a device to the integration that reaches it.
type IntegrationLink struct {
	DeviceID      string
	DeviceName    string
	IntegrationID string
	WorkspaceID   string
	Spec          []byte
	RemoteID      string
	AppID         string
}

// LinkIntegrationDevice records which integration reaches a device, and
// under which IDs. Writes only when something changed or an hour passed.
func (s *Store) LinkIntegrationDevice(ctx context.Context, deviceID, integrationID, remoteID, appID string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO integration_devices (resource_id, integration_id, remote_id, app_id)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (resource_id) DO UPDATE SET integration_id = EXCLUDED.integration_id,
			remote_id = EXCLUDED.remote_id, app_id = EXCLUDED.app_id, updated_at = now()
		WHERE integration_devices.integration_id <> EXCLUDED.integration_id
		   OR integration_devices.remote_id <> EXCLUDED.remote_id
		   OR integration_devices.app_id <> EXCLUDED.app_id
		   OR integration_devices.updated_at < now() - interval '1 hour'`,
		deviceID, integrationID, remoteID, appID)
	return mapErr(err)
}

// IntegrationLinkFor returns the link of one device.
func (s *Store) IntegrationLinkFor(ctx context.Context, deviceID string) (IntegrationLink, error) {
	rows, err := s.db.Query(ctx, linkSelect+` AND l.resource_id::text = $1`, deviceID)
	links, err := collectLinks(rows, err)
	if err != nil {
		return IntegrationLink{}, err
	}
	if len(links) == 0 {
		return IntegrationLink{}, ErrNotFound
	}
	return links[0], nil
}

// PendingIntegrationDownlinks lists devices with queued "downlink" commands
// that an enabled integration with downlinks reaches, leaving out devices
// the built-in LoRaWAN server handles.
func (s *Store) PendingIntegrationDownlinks(ctx context.Context, limit int) ([]IntegrationLink, error) {
	rows, err := s.db.Query(ctx, linkSelect+` AND EXISTS (
			SELECT 1 FROM device_commands c WHERE c.resource_id = l.resource_id AND c.name = 'downlink'
			  AND c.status = 'queued' AND c.expires_at > now())
		  AND NOT EXISTS (SELECT 1 FROM lorawan_devices d WHERE d.resource_id = l.resource_id)
		LIMIT $1`, limit)
	return collectLinks(rows, err)
}

const linkSelect = `SELECT l.resource_id::text, r.name, i.id::text, i.workspace_id::text, i.spec, l.remote_id, l.app_id
	FROM integration_devices l
	JOIN integrations i ON i.id = l.integration_id
	JOIN resources r ON r.id = l.resource_id
	WHERE i.enabled AND i.spec ? 'downlink'`

func collectLinks(rows pgx.Rows, err error) ([]IntegrationLink, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (IntegrationLink, error) {
		var l IntegrationLink
		err := r.Scan(&l.DeviceID, &l.DeviceName, &l.IntegrationID, &l.WorkspaceID, &l.Spec, &l.RemoteID, &l.AppID)
		return l, err
	})
}
