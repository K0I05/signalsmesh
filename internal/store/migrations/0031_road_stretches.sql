-- Roads that are forecast stretch by stretch, between the stations.
CREATE TABLE road_lines (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    hour         timestamptz,              -- of the forecast
    problem      text NOT NULL DEFAULT '', -- why there is no new one
    note         text NOT NULL DEFAULT '', -- what it had to do without
    soon         boolean NOT NULL DEFAULT false, -- ice is likely within hours
    cells        text[] NOT NULL DEFAULT '{}',   -- of road_weather that it needs
    terrain      jsonb,                    -- how high its stretches are, and how much sky the land leaves
    memory       jsonb,                    -- how the last forecast left them
    stretches    jsonb                     -- the forecast
);
CREATE INDEX road_lines_due_idx ON road_lines(due);
CREATE INDEX device_attributes_stretches_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'road_stretches';
CREATE INDEX road_lines_soon_idx ON road_lines(resource_id) WHERE soon;
