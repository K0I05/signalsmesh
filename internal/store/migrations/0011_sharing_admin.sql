-- Public links that open without signing in, and invitations to a workspace.

ALTER TABLE grants ADD COLUMN link_token text UNIQUE;

-- Public shares made before links existed get one too; only admins see it.
UPDATE grants SET link_token = 'sml_' || replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', '')
WHERE grantee_kind = 'public';

-- An invitation for someone without an account. Only the token's hash is kept.
CREATE TABLE invites (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    email         text NOT NULL,
    role          text NOT NULL CHECK (role IN ('owner', 'admin', 'editor', 'viewer')),
    token_hash    bytea NOT NULL UNIQUE,
    invited_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    UNIQUE (workspace_id, email)
);
