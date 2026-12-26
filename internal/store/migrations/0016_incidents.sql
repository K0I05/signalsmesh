-- Incidents: one record for each event that people respond to, what was sent
-- to devices because of it, and who did what when.

-- Prepared responses, suggested for incidents that they fit.
CREATE TABLE response_plans (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

CREATE TABLE incidents (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id    uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    number          int NOT NULL,                       -- counts up within the workspace
    title           text NOT NULL,
    kind            text NOT NULL,                      -- crash, debris, ...
    severity        text NOT NULL CHECK (severity IN ('minor', 'intermediate', 'major')),
    location        text NOT NULL DEFAULT '',
    lanes           text NOT NULL DEFAULT '',           -- which are blocked, in words
    labels          jsonb NOT NULL DEFAULT '{}',        -- where it is, for finding the devices around it
    lat             double precision,
    lon             double precision,
    -- What it is at. That may be deleted; the record stays.
    resource_id     uuid REFERENCES resources(id) ON DELETE SET NULL,
    resource_name   text NOT NULL DEFAULT '',
    alarm_id        uuid REFERENCES alarms(id) ON DELETE SET NULL,
    created_at      timestamptz NOT NULL,
    created_by_name text NOT NULL,
    -- The times that response is measured by.
    started_at      timestamptz NOT NULL,               -- when it was first known
    confirmed_at    timestamptz,
    responded_at    timestamptz,                        -- first responders on scene
    lanes_open_at   timestamptz,                        -- all lanes open again
    cleared_at      timestamptz,                        -- the last responder left
    closed_at       timestamptz,
    closed_by_name  text NOT NULL DEFAULT '',
    outcome         text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'resolved', 'false-alarm', 'duplicate')),
    UNIQUE (workspace_id, number)
);
CREATE INDEX incidents_recent_idx ON incidents(workspace_id, created_at DESC);
-- One open incident for an alarm.
CREATE UNIQUE INDEX incidents_alarm_idx ON incidents(alarm_id) WHERE closed_at IS NULL;

-- What to do and whom to call, from a plan or added by hand.
CREATE TABLE incident_tasks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    incident_id   uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    seq           bigserial,
    plan_name     text NOT NULL DEFAULT '',
    title         text NOT NULL,
    contact       jsonb,                                -- {name, role, phone, email} when it is a call
    done_at       timestamptz,
    done_by_name  text NOT NULL DEFAULT '',
    result        text NOT NULL DEFAULT ''
);
CREATE INDEX incident_tasks_idx ON incident_tasks(incident_id, seq);

-- One command sent to one device because of an incident.
CREATE TABLE incident_actions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    incident_id     uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    seq             bigserial,
    plan_name       text NOT NULL DEFAULT '',
    title           text NOT NULL,
    device_id       uuid REFERENCES resources(id) ON DELETE SET NULL,
    device_name     text NOT NULL,
    command         text NOT NULL,
    params          jsonb NOT NULL,
    undo            jsonb,                              -- params of the command that takes it back, if there is one
    ttl_seconds     int NOT NULL,
    lasts_seconds   int NOT NULL DEFAULT 0,             -- how long the device keeps it by itself; 0 is until told otherwise
    created_at      timestamptz NOT NULL,
    created_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    created_by_name text NOT NULL,
    command_id      uuid,                               -- the newest one, when it was sent again to keep it up
    sent_at         timestamptz NOT NULL,
    renewals        int NOT NULL DEFAULT 0,
    lasts_until     timestamptz,
    ended_at        timestamptz,
    ended_by_name   text NOT NULL DEFAULT '',           -- empty: not by a person
    end_reason      text NOT NULL DEFAULT '',
    end_command_id  uuid
);
CREATE INDEX incident_actions_idx ON incident_actions(incident_id, seq);
CREATE INDEX incident_actions_active_idx ON incident_actions(device_id) WHERE ended_at IS NULL AND undo IS NOT NULL;

-- What happened. Nothing here is ever changed.
CREATE TABLE incident_log (
    id           bigserial PRIMARY KEY,
    incident_id  uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    at           timestamptz NOT NULL,
    by_name      text NOT NULL DEFAULT '',              -- empty: not a person
    kind         text NOT NULL,                         -- note, status, change, action, task
    text         text NOT NULL
);
CREATE INDEX incident_log_idx ON incident_log(incident_id, id);

-- Devices that an incident uses. Automations ask before they send anything there.
CREATE VIEW incident_holds AS
    SELECT DISTINCT ON (a.device_id) a.device_id AS resource_id, COALESCE(a.lasts_until, now() + interval '1 hour') AS until,
        i.id AS incident_id, i.workspace_id, i.number, i.title, a.created_by_name, a.created_at
    FROM incident_actions a JOIN incidents i ON i.id = a.incident_id LEFT JOIN device_commands c ON c.id = a.command_id
    WHERE a.ended_at IS NULL AND a.undo IS NOT NULL AND a.device_id IS NOT NULL
        AND (a.renewals > 0 OR c.status IN ('queued', 'sent', 'succeeded'))
    ORDER BY a.device_id, COALESCE(a.lasts_until, 'infinity') DESC;
