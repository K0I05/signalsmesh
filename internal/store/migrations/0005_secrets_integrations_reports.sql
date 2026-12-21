-- Phase 3: encrypted workspace secrets, inbound integrations, scheduled reports.

-- Values are sealed with SIGNALSMESH_SECRET_KEY (AES-256-GCM) and never
-- returned by the API. Child workspaces can use their ancestors' secrets.
CREATE TABLE workspace_secrets (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    sealed        text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- An inbound integration receives HTTP posts (TTN, ChirpStack, any webhook)
-- at a secret URL and turns them into device data with a declarative converter.
CREATE TABLE integrations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    token_hash    bytea NOT NULL UNIQUE,
    enabled       boolean NOT NULL DEFAULT true,
    received      bigint NOT NULL DEFAULT 0,
    last_seen_at  timestamptz,
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- A report emails a summary of device data on a schedule.
CREATE TABLE reports (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    next_run_at   timestamptz NOT NULL,
    last_run_at   timestamptz,
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);
CREATE INDEX reports_due_idx ON reports(next_run_at) WHERE enabled;
