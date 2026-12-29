-- Edge nodes whose devices are set up in the app. The edge node is a device
-- too, and signs in with that device's token.
CREATE TABLE edge_nodes (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    seen_at      timestamptz,                     -- when it last asked
    report       jsonb,                           -- what it said about itself
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- What each reads: the settings of its configuration file for one device.
CREATE TABLE edge_devices (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    node_id      uuid NOT NULL REFERENCES edge_nodes(resource_id) ON DELETE CASCADE,
    section      text NOT NULL,                   -- modbus, plc, ...
    name         text NOT NULL,                   -- on the edge node; stays when the device is renamed
    spec         jsonb NOT NULL,                  -- passwords are masked here
    sealed       text NOT NULL DEFAULT '',        -- and encrypted here
    enabled      boolean NOT NULL DEFAULT true,
    updated_by   text NOT NULL,
    updated_at   timestamptz NOT NULL,
    UNIQUE (node_id, name)
);

-- What an edge node is asked to do once: try settings, look for devices.
CREATE TABLE edge_jobs (
    id           uuid PRIMARY KEY,
    node_id      uuid NOT NULL REFERENCES edge_nodes(resource_id) ON DELETE CASCADE,
    kind         text NOT NULL,
    section      text NOT NULL DEFAULT '',
    spec         jsonb NOT NULL DEFAULT '{}',
    sealed       text NOT NULL DEFAULT '',        -- gone once it is done
    created_at   timestamptz NOT NULL DEFAULT now(),
    result       jsonb
);
CREATE INDEX edge_jobs_node_idx ON edge_jobs(node_id, created_at);
