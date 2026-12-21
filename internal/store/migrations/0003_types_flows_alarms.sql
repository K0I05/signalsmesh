-- Phase 1, second slice: re-sharing, device types, flows and alarms.

-- Re-sharing: a grant made by a grantee points at the grant it came from.
-- granted_by_workspace is the workspace that made the grant (the owner, or
-- the grantee passing it on).
ALTER TABLE grants
    ADD COLUMN parent_grant_id uuid REFERENCES grants(id) ON DELETE CASCADE,
    ADD COLUMN granted_by_workspace uuid REFERENCES workspaces(id) ON DELETE CASCADE;
UPDATE grants SET granted_by_workspace = owner_workspace;
ALTER TABLE grants ALTER COLUMN granted_by_workspace SET NOT NULL;
CREATE INDEX grants_granted_by_idx ON grants(granted_by_workspace);
CREATE INDEX grants_parent_idx ON grants(parent_grant_id);

-- Device types declare streams, attributes and commands for many devices.
CREATE TABLE device_types (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    description   text NOT NULL DEFAULT '',
    spec          jsonb NOT NULL, -- {streams:[{name,type,unit}], attributes:[...], commands:[...], strict}
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);
ALTER TABLE resources ADD COLUMN device_type_id uuid REFERENCES device_types(id) ON DELETE RESTRICT;
CREATE INDEX resources_device_type_idx ON resources(device_type_id);

-- Flows: processing pipelines run by the scheduler.
CREATE TABLE flows (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    watermark     timestamptz,          -- end of the last window computed
    last_run_at   timestamptz,
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- Alarm rules and the alarms they raise.
CREATE TABLE alarm_rules (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- When a rule's condition started holding for a resource.
CREATE TABLE alarm_pending (
    rule_id      uuid NOT NULL REFERENCES alarm_rules(id) ON DELETE CASCADE,
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    since        timestamptz NOT NULL,
    PRIMARY KEY (rule_id, resource_id)
);

CREATE TABLE alarms (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_id       uuid NOT NULL REFERENCES alarm_rules(id) ON DELETE CASCADE,
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    resource_id   uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    severity      text NOT NULL,
    raised_at     timestamptz NOT NULL,
    raise_value   double precision,
    cleared_at    timestamptz,
    acked_at      timestamptz,
    acked_by      uuid REFERENCES users(id) ON DELETE SET NULL
);
-- At most one open alarm per rule and resource.
CREATE UNIQUE INDEX alarms_open_idx ON alarms(rule_id, resource_id) WHERE cleared_at IS NULL;
CREATE INDEX alarms_ws_idx ON alarms(workspace_id, raised_at DESC);
