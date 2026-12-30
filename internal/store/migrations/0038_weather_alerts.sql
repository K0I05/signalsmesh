-- What workspaces chose about official weather alerts and the radar. A
-- workspace without a row goes by the one above it.
CREATE TABLE weather_settings (
    workspace_id  uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    spec          jsonb NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    mail_problem  text NOT NULL DEFAULT ''
);

-- The services that issue alerts, and how reading them went. The row "match"
-- is when the alerts were last held against the places.
CREATE TABLE weather_sources (
    source      text PRIMARY KEY,
    checked_at  timestamptz,
    read_at     timestamptz, -- last time that it worked
    mark        text NOT NULL DEFAULT '',
    problem     text NOT NULL DEFAULT ''
);

CREATE TABLE weather_alerts (
    source   text NOT NULL,
    id       text NOT NULL,
    body     jsonb NOT NULL,
    shape    jsonb,
    gone_at  timestamptz, -- no longer issued; kept for a while, as alarms point to it
    PRIMARY KEY (source, id)
);
CREATE INDEX weather_alerts_gone_idx ON weather_alerts(gone_at);

-- Areas that alerts of the US service name instead of drawing them.
CREATE TABLE weather_zones (
    name     text PRIMARY KEY,
    shape    jsonb, -- null: the service has none
    read_at  timestamptz NOT NULL
);

-- Which alerts touch which devices and assets now.
CREATE TABLE weather_alert_places (
    resource_id   uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    source        text NOT NULL,
    alert_id      text NOT NULL,
    acts          boolean NOT NULL, -- the place is one that gets streams, alarms and emails
    PRIMARY KEY (resource_id, source, alert_id)
);
CREATE INDEX weather_alert_places_alert_idx ON weather_alert_places(source, alert_id);

-- What the streams of a place last said.
CREATE TABLE weather_alert_streams (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    vals         jsonb NOT NULL,
    ts           timestamptz NOT NULL
);

-- Alerts that people were told about by email.
CREATE TABLE weather_alert_mails (
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    key           text NOT NULL,
    level         int NOT NULL,
    places        text[] NOT NULL,
    name          text NOT NULL,
    gone_since    timestamptz,
    PRIMARY KEY (workspace_id, key)
);

-- Alarms of official alerts hang on rules that the engine keeps: one for each
-- name and level. They are switched off, so nothing else works them out.
ALTER TABLE alarm_rules ADD COLUMN managed text NOT NULL DEFAULT '';
ALTER TABLE alarm_rules DROP CONSTRAINT alarm_rules_workspace_id_name_key;
CREATE UNIQUE INDEX alarm_rules_name_idx ON alarm_rules(workspace_id, name) WHERE managed = '';
CREATE UNIQUE INDEX alarm_rules_managed_idx ON alarm_rules(workspace_id, managed) WHERE managed <> '';
ALTER TABLE alarms ADD COLUMN about jsonb; -- the official words behind it
