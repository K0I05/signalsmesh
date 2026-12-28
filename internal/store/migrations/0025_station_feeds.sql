-- Devices that are stations of others, read from public sources.
CREATE TABLE feed_stations (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    source       text NOT NULL,
    station      text NOT NULL,                      -- its ID within the source
    due          timestamptz NOT NULL DEFAULT now(), -- when to look again
    checked_at   timestamptz,
    problem      text NOT NULL DEFAULT '',
    fails        int NOT NULL DEFAULT 0,             -- looks in a row without a reading
    seen         jsonb NOT NULL DEFAULT '{}'         -- time of the last reading of each part
);
CREATE INDEX feed_stations_due_idx ON feed_stations(due);

-- Integrations that fetch their data themselves.
ALTER TABLE integrations
    ADD COLUMN due   timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN fails int NOT NULL DEFAULT 0,       -- fetches in a row that failed
    ADD COLUMN seen  jsonb NOT NULL DEFAULT '{}';  -- time of the last message of each device
CREATE INDEX integrations_due_idx ON integrations(due) WHERE enabled AND spec ? 'fetch';
