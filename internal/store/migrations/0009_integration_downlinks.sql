-- Phase 6c: downlinks back through integrations.

-- Which integration last heard from a device, and the other system's IDs
-- for it, so "downlink" commands can be sent back the same way.
CREATE TABLE integration_devices (
    resource_id     uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    integration_id  uuid NOT NULL REFERENCES integrations(id) ON DELETE CASCADE,
    remote_id       text NOT NULL,
    app_id          text NOT NULL DEFAULT '',
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX integration_devices_integration_idx ON integration_devices(integration_id);
