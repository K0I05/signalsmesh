-- Incidents that other workspaces follow live, and work zones.

-- Workspaces that editors may share incidents with, as an admin decided.
CREATE TABLE incident_partners (
    workspace_id   uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    partner_id     uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    added_at       timestamptz NOT NULL DEFAULT now(),
    added_by_name  text NOT NULL,
    PRIMARY KEY (workspace_id, partner_id),
    CHECK (workspace_id <> partner_id)
);

CREATE TABLE incident_shares (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    incident_id      uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    workspace_id     uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, -- who follows it
    response         boolean NOT NULL,   -- they see what was sent to devices
    notes            boolean NOT NULL,   -- they may write notes
    expires_at       timestamptz,
    created_at       timestamptz NOT NULL,
    created_by_name  text NOT NULL,
    ended_at         timestamptz,
    ended_by_name    text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX incident_shares_one_idx ON incident_shares(incident_id, workspace_id) WHERE ended_at IS NULL;
CREATE INDEX incident_shares_with_idx ON incident_shares(workspace_id) WHERE ended_at IS NULL;

-- Whether those it is shared with see a line. Lines from before this are not
-- shown to them, because who wrote those did not know.
ALTER TABLE incident_log ADD COLUMN shared boolean NOT NULL DEFAULT false;
-- Whom a note is from, when that is someone it is shared with.
ALTER TABLE incident_log ADD COLUMN from_workspace uuid;
ALTER TABLE incident_log ADD COLUMN from_name text NOT NULL DEFAULT '';

-- Work zones are resources, so they are owned, labelled and shared like devices.
ALTER TABLE resources DROP CONSTRAINT resources_kind_check;
ALTER TABLE resources ADD CONSTRAINT resources_kind_check
    CHECK (kind IN ('device', 'asset', 'dashboard', 'flow', 'alarm_rule', 'template', 'system', 'work_zone'));

-- The address where anyone who has it reads a workspace's published work zones.
CREATE TABLE work_zone_outputs (
    workspace_id   uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    token          text NOT NULL UNIQUE,
    publisher      text NOT NULL,
    contact_name   text NOT NULL DEFAULT '',
    contact_email  text NOT NULL DEFAULT '',
    public_domain  boolean NOT NULL DEFAULT false, -- it says that anyone may use it for anything (CC0)
    read_at        timestamptz                     -- when someone last asked for it
);

-- Feeds of others that are read.
CREATE TABLE work_zone_feeds (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    url           text NOT NULL,
    area          double precision[],              -- south, west, north, east; null keeps all
    enabled       boolean NOT NULL DEFAULT true,
    checked_at    timestamptz,
    read_at       timestamptz,                     -- when that last worked
    problem       text NOT NULL DEFAULT '',
    publisher     text NOT NULL DEFAULT '',
    version       text NOT NULL DEFAULT '',
    skipped       int NOT NULL DEFAULT 0,          -- entries that could not be read
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

CREATE TABLE outside_work_zones (
    feed_id  uuid NOT NULL REFERENCES work_zone_feeds(id) ON DELETE CASCADE,
    ref      text NOT NULL,                        -- its ID in the feed
    name     text NOT NULL,
    spec     jsonb NOT NULL,
    south    double precision NOT NULL,
    west     double precision NOT NULL,
    north    double precision NOT NULL,
    east     double precision NOT NULL,
    PRIMARY KEY (feed_id, ref)
);
