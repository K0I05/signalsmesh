-- Phase 5b: the built-in LoRaWAN network server.

-- LoRaWAN settings and session of a device. Keys are sealed with the
-- server key (SIGNALSMESH_SECRET_KEY), bound to the device.
CREATE TABLE lorawan_devices (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    dev_eui      text NOT NULL UNIQUE,            -- 16 hex digits, upper case
    join_eui     text NOT NULL DEFAULT '',
    app_key      text NOT NULL DEFAULT '',        -- sealed; empty for ABP
    dev_addr     text NOT NULL DEFAULT '',        -- 8 hex digits, once joined (or ABP)
    nwk_s_key    text NOT NULL DEFAULT '',        -- sealed
    app_s_key    text NOT NULL DEFAULT '',        -- sealed
    fcnt_up      bigint NOT NULL DEFAULT -1,
    fcnt_down    bigint NOT NULL DEFAULT 0,
    dev_nonces   integer[] NOT NULL DEFAULT '{}',
    relax_fcnt   boolean NOT NULL DEFAULT false,
    codec        jsonb NOT NULL DEFAULT '{}'::jsonb,
    joined_at    timestamptz,
    last_seen    timestamptz,
    last_rssi    real,
    last_snr     real,
    last_gateway text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX lorawan_devices_addr_idx ON lorawan_devices(dev_addr) WHERE dev_addr <> '';

-- Gateways allowed to forward packets. A gateway belongs to a workspace;
-- the devices it hears can belong to anyone on this server.
CREATE TABLE lorawan_gateways (
    eui           text PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    last_seen     timestamptz,
    last_addr     text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX lorawan_gateways_ws_idx ON lorawan_gateways(workspace_id);
