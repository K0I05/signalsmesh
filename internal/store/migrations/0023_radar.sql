-- Places that the weather radar is watched for.
CREATE TABLE radar_watches (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    at           timestamptz,  -- of the radar picture that it was last looked at with
    problem      text NOT NULL DEFAULT '',
    soon         boolean NOT NULL DEFAULT false, -- rain or snow is on its way
    misses       int NOT NULL DEFAULT 0,         -- pictures in a row that no longer say so
    freezing     boolean NOT NULL DEFAULT false,
    outlook      jsonb
);

CREATE TABLE radar_state (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    done        timestamptz, -- the newest picture that all places were looked at with
    checked_at  timestamptz,
    problem     text NOT NULL DEFAULT ''
);
INSERT INTO radar_state DEFAULT VALUES;

CREATE INDEX device_attributes_radar_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'radar_watch';
