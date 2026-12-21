-- Phase 6a: device attributes and email verification.

-- Attributes are named values kept per device, outside the time series:
-- server attributes are set by users and flows, shared attributes are set
-- by users and pushed to the device, client attributes are reported by the
-- device itself.
CREATE TABLE device_attributes (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    scope        text NOT NULL CHECK (scope IN ('server', 'shared', 'client')),
    key          text NOT NULL,
    value        jsonb NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (resource_id, scope, key)
);

-- Bumped on every change to a device's shared attributes, including
-- deletes, so any server can tell its connected devices what changed.
ALTER TABLE resources ADD COLUMN shared_attrs_at timestamptz;

-- Self-registered users may have to confirm their email before signing in.
-- Everyone who exists today counts as confirmed.
ALTER TABLE users ADD COLUMN email_verified_at timestamptz DEFAULT now();
UPDATE users SET email_verified_at = created_at;
ALTER TABLE login_challenges DROP CONSTRAINT login_challenges_purpose_check;
ALTER TABLE login_challenges ADD CONSTRAINT login_challenges_purpose_check CHECK (purpose IN ('mfa', 'sso', 'verify'));
