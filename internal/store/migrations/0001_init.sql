-- SignalsMesh core schema, Phase 0.
-- Every resource has one owner workspace; grants share it with others.

CREATE TABLE workspaces (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id   uuid REFERENCES workspaces(id) ON DELETE RESTRICT,
    name        text NOT NULL,
    slug        text NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX workspaces_parent_idx ON workspaces(parent_id);

CREATE TABLE users (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email       text NOT NULL UNIQUE,
    name        text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE teams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    UNIQUE (workspace_id, name)
);

CREATE TABLE memberships (
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role          text NOT NULL CHECK (role IN ('owner', 'admin', 'editor', 'viewer')),
    PRIMARY KEY (workspace_id, user_id)
);

CREATE TABLE team_members (
    team_id  uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (team_id, user_id)
);

CREATE TABLE resources (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind             text NOT NULL CHECK (kind IN ('device', 'asset', 'dashboard', 'flow', 'alarm_rule', 'template')),
    owner_workspace  uuid NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    name             text NOT NULL,
    labels           jsonb NOT NULL DEFAULT '{}'::jsonb,
    spec             jsonb NOT NULL DEFAULT '{}'::jsonb, -- the YAML form, stored as JSON
    template_id      uuid REFERENCES resources(id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_workspace, kind, name)
);
CREATE INDEX resources_owner_kind_idx ON resources(owner_workspace, kind);
CREATE INDEX resources_labels_idx ON resources USING gin (labels jsonb_path_ops);

-- Named, typed series on a device or asset; the unit of sharing.
CREATE TABLE streams (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    name         text NOT NULL,
    value_type   text NOT NULL CHECK (value_type IN ('number', 'bool', 'string', 'json')),
    unit         text NOT NULL DEFAULT '',
    PRIMARY KEY (resource_id, name)
);

-- A saved label query; membership is computed, never stored.
CREATE TABLE smart_groups (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    selector      jsonb NOT NULL,
    UNIQUE (workspace_id, name)
);

CREATE TABLE grants (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_workspace  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    resource_id      uuid REFERENCES resources(id) ON DELETE CASCADE,
    selector         jsonb,
    grantee_kind     text NOT NULL CHECK (grantee_kind IN ('workspace', 'team', 'user', 'public')),
    grantee_id       uuid,
    permissions      text[] NOT NULL,
    streams          text[] NOT NULL DEFAULT '{}',
    data_from        timestamptz,
    expires_at       timestamptz,
    revoked_at       timestamptz,
    reshare          boolean NOT NULL DEFAULT false,
    created_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((resource_id IS NULL) <> (selector IS NULL)),
    CHECK ((grantee_kind = 'public') = (grantee_id IS NULL))
);
CREATE INDEX grants_grantee_idx ON grants(grantee_kind, grantee_id) WHERE revoked_at IS NULL;
CREATE INDEX grants_owner_idx ON grants(owner_workspace) WHERE revoked_at IS NULL;

CREATE TABLE audit_log (
    id            bigserial PRIMARY KEY,
    at            timestamptz NOT NULL DEFAULT now(),
    workspace_id  uuid,
    actor_id      uuid,
    action        text NOT NULL,
    target        text NOT NULL,
    grant_id      uuid,
    detail        jsonb NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX audit_log_ws_at_idx ON audit_log(workspace_id, at DESC);

-- Stream data. Becomes a TimescaleDB hypertable when the extension exists;
-- plain Postgres works for small installs and tests.
CREATE TABLE stream_points (
    resource_id  uuid NOT NULL,
    stream       text NOT NULL,
    ts           timestamptz NOT NULL,
    num          double precision,
    txt          text,
    PRIMARY KEY (resource_id, stream, ts)
);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb') THEN
        CREATE EXTENSION IF NOT EXISTS timescaledb;
        PERFORM create_hypertable('stream_points', 'ts', chunk_time_interval => interval '1 day');
    END IF;
END $$;
