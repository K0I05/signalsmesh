-- Phase 4: commands to devices, firmware packages and staged rollouts.

-- A command waits here until the device collects it (MQTT or HTTP) and
-- reports back. Commands that are not collected in time expire.
CREATE TABLE device_commands (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    name         text NOT NULL,
    params       jsonb NOT NULL DEFAULT '{}'::jsonb,
    status       text NOT NULL DEFAULT 'queued'
                 CHECK (status IN ('queued', 'sent', 'succeeded', 'failed', 'expired', 'cancelled')),
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    rollout_id   uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    sent_at      timestamptz,
    done_at      timestamptz,
    expires_at   timestamptz NOT NULL,
    result       jsonb,
    error        text NOT NULL DEFAULT ''
);
CREATE INDEX device_commands_pending_idx ON device_commands(resource_id, created_at) WHERE status IN ('queued', 'sent');
CREATE INDEX device_commands_device_idx ON device_commands(resource_id, created_at DESC);

-- A firmware image. Kept in the database so every server can serve it.
CREATE TABLE firmware (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    version       text NOT NULL,
    notes         text NOT NULL DEFAULT '',
    size          bigint NOT NULL,
    sha256        text NOT NULL,
    data          bytea NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name, version)
);

-- A rollout sends a firmware to devices matching labels, in waves, and
-- pauses itself when too many devices in a wave fail.
CREATE TABLE rollouts (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id       uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    firmware_id        uuid NOT NULL REFERENCES firmware(id) ON DELETE RESTRICT,
    name               text NOT NULL,
    labels             jsonb NOT NULL DEFAULT '{}'::jsonb,
    wave_size          int NOT NULL,
    wave_every_s       int NOT NULL,      -- seconds between waves
    max_failure_pct    int NOT NULL,
    status             text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'paused', 'done', 'cancelled')),
    current_wave       int NOT NULL DEFAULT 0,
    accepted_wave      int NOT NULL DEFAULT -1, -- a wave whose failures someone accepted by resuming
    wave_started_at    timestamptz,
    pause_reason       text NOT NULL DEFAULT '',
    created_by         uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE rollout_targets (
    rollout_id   uuid NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    wave         int NOT NULL,
    status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'succeeded', 'failed')),
    command_id   uuid,
    error        text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (rollout_id, resource_id)
);
CREATE INDEX rollout_targets_wave_idx ON rollout_targets(rollout_id, wave);
