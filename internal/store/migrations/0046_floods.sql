-- Places watched for high water: assets with the server attribute "flood".
CREATE INDEX device_attributes_flood_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'flood';

CREATE TABLE floods (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    filled       timestamptz,               -- up to when flood_events is worked out
    state        jsonb,                     -- after the last reading
    rain         jsonb,                     -- of the last hours
    warned       timestamptz,               -- since when the road is said to be at risk
    note         text NOT NULL DEFAULT ''   -- what is wrong with its settings
);
CREATE INDEX floods_due_idx ON floods(due);

-- Each time of high water. Heights are in metres.
CREATE TABLE flood_events (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    began        timestamptz NOT NULL,
    last         timestamptz NOT NULL,      -- when the water was high last
    ended        boolean NOT NULL,
    peak         double precision NOT NULL,
    peak_at      timestamptz NOT NULL,
    reached      timestamptz,               -- when the water came onto the road
    minutes      integer NOT NULL,          -- on the road
    road         double precision NOT NULL, -- the height of the road then
    warned       timestamptz,               -- when it was first said to be at risk
    PRIMARY KEY (resource_id, began)
);
