-- Phase 3: passwords, two-factor codes, sign-in sessions, single sign-on
-- links, and quotas with usage metering per top-level workspace.

ALTER TABLE users
    ADD COLUMN password_hash   text,
    ADD COLUMN totp_secret     text,          -- sealed when SIGNALSMESH_SECRET_KEY is set
    ADD COLUMN totp_enabled    boolean NOT NULL DEFAULT false,
    ADD COLUMN totp_last_step  bigint NOT NULL DEFAULT 0,
    ADD COLUMN failed_logins   int NOT NULL DEFAULT 0,
    ADD COLUMN locked_until    timestamptz,
    ADD COLUMN disabled        boolean NOT NULL DEFAULT false;

-- Sessions are short-lived tokens issued by sign-in; API tokens never expire
-- unless revoked.
ALTER TABLE api_tokens
    ADD COLUMN kind        text NOT NULL DEFAULT 'api' CHECK (kind IN ('api', 'session')),
    ADD COLUMN expires_at  timestamptz;

-- One-time recovery codes for two-factor sign-in. Only hashes are stored.
CREATE TABLE recovery_codes (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  bytea NOT NULL,
    used_at    timestamptz,
    PRIMARY KEY (user_id, code_hash)
);

-- A sign-in step in progress: 'mfa' is a right password waiting for its
-- second factor; 'sso' is a finished single sign-on waiting for the web app
-- to collect its session.
CREATE TABLE login_challenges (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose     text NOT NULL CHECK (purpose IN ('mfa', 'sso')),
    token_hash  bytea NOT NULL UNIQUE,
    attempts    int NOT NULL DEFAULT 0,
    expires_at  timestamptz NOT NULL
);

-- Links a user to an identity at an OpenID Connect provider.
CREATE TABLE user_identities (
    provider    text NOT NULL,
    subject     text NOT NULL,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject)
);

-- In-flight OIDC sign-ins (state, nonce and PKCE verifier).
CREATE TABLE oidc_states (
    state       text PRIMARY KEY,
    provider    text NOT NULL,
    nonce       text NOT NULL,
    verifier    text NOT NULL,
    return_to   text NOT NULL DEFAULT '/',
    expires_at  timestamptz NOT NULL
);

-- Limits for a top-level workspace and everything under it. NULL = unlimited.
CREATE TABLE workspace_quotas (
    workspace_id       uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    max_devices        int,
    max_dashboards     int,
    max_flows          int,
    max_points_per_day bigint,
    updated_at         timestamptz NOT NULL DEFAULT now()
);

-- Daily usage counters per top-level workspace.
CREATE TABLE workspace_usage (
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    day           date NOT NULL,
    points_in     bigint NOT NULL DEFAULT 0,
    notifications bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, day)
);

-- Install-wide settings edited by install admins (sign-up, branding).
CREATE TABLE settings (
    key         text PRIMARY KEY,
    value       jsonb NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
