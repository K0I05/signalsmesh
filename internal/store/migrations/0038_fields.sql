-- Fields: assets with the server attribute "field".
CREATE INDEX device_attributes_field_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'field';

CREATE TABLE fields (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    cell         text NOT NULL DEFAULT '', -- of the public weather
    hour         timestamptz,              -- of the outlook
    problem      text NOT NULL DEFAULT '', -- why there is no new one
    note         text NOT NULL DEFAULT '', -- what it had to do without
    outlook      jsonb,                    -- of frost in the next 24 hours
    now          jsonb,                    -- what the station measured last
    filled       date                      -- up to which day field_days is worked out
);
CREATE INDEX fields_due_idx ON fields(due);

-- Each day of a field in its own time zone. A night belongs to the day on
-- which it ends, and goes from noon to noon.
CREATE TABLE field_days (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    day          date NOT NULL,
    low          double precision,
    high         double precision,
    hours        smallint NOT NULL DEFAULT 0, -- with readings
    night        double precision,         -- the lowest that was measured
    wet          double precision,         -- the lowest wet bulb
    under        double precision,         -- hours at or under the limit
    harm         double precision,         -- the limit of then
    said         double precision,         -- the lowest expected the evening before
    raw          double precision,         -- the same without our corrections
    source       text NOT NULL DEFAULT '', -- whose weather forecast
    PRIMARY KEY (resource_id, day)
);
