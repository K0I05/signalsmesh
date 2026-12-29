-- Advice on winter maintenance.

-- What an agency spreads, for a workspace and those inside it.
CREATE TABLE winter_guides (
    workspace_id  uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    guide         jsonb NOT NULL,
    updated_by    text NOT NULL,
    updated_at    timestamptz NOT NULL
);

-- Routes: assets with the server attribute "winter_route".
CREATE INDEX device_attributes_winter_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'winter_route';

CREATE TABLE winter_routes (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    hour         timestamptz,              -- of the plan
    problem      text NOT NULL DEFAULT '', -- why there is no new one
    note         text NOT NULL DEFAULT '', -- what it had to do without
    soon         boolean NOT NULL DEFAULT false, -- a round is advised within hours
    plan         jsonb,
    state        jsonb                     -- what lies on the route, to go on from
);

-- What was advised when it was due, what a supervisor said to it, and rounds
-- that somebody recorded.
CREATE TABLE winter_log (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('advice', 'done')),
    at           timestamptz NOT NULL,     -- when to begin, or when it began
    again        timestamptz,              -- when the same was advised last
    act          jsonb NOT NULL,
    decision     text NOT NULL DEFAULT '' CHECK (decision IN ('', 'follow', 'change', 'decline')),
    note         text NOT NULL DEFAULT '',
    by_name      text NOT NULL DEFAULT '',
    said_at      timestamptz
);
CREATE INDEX winter_log_time_idx ON winter_log(resource_id, at DESC);
