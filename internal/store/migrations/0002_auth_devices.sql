-- Phase 1: sign-in tokens, device credentials and latest values.

ALTER TABLE users ADD COLUMN is_admin boolean NOT NULL DEFAULT false;

-- Personal API tokens. Only a SHA-256 hash of the token is stored.
CREATE TABLE api_tokens (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name          text NOT NULL DEFAULT '',
    token_hash    bytea NOT NULL UNIQUE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz,
    revoked_at    timestamptz
);

-- One access token per device, used by HTTP and MQTT ingest.
CREATE TABLE device_credentials (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    token_hash   bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- Last value of each stream, for dashboards and device lists.
CREATE TABLE stream_latest (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    stream       text NOT NULL,
    ts           timestamptz NOT NULL,
    num          double precision,
    txt          text,
    PRIMARY KEY (resource_id, stream)
);
