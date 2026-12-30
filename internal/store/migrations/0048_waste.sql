-- Areas with waste bins: assets with the server attribute "waste".
CREATE INDEX device_attributes_waste_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'waste';

CREATE TABLE waste_areas (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    state        jsonb,                     -- now
    bins         jsonb,                     -- each bin, by the device of its sensor
    note         text NOT NULL DEFAULT ''   -- what is wrong with its settings
);
CREATE INDEX waste_areas_due_idx ON waste_areas(due);

-- When bins were emptied, by the readings of their sensors.
CREATE TABLE waste_emptied (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE, -- the area
    device_id    uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    at           timestamptz NOT NULL,
    before       real NOT NULL,             -- % full
    after        real NOT NULL,
    days         real NOT NULL,             -- since the time before, 0 if not known
    PRIMARY KEY (resource_id, device_id, at)
);
CREATE INDEX waste_emptied_at_idx ON waste_emptied(resource_id, at DESC);
CREATE INDEX waste_emptied_device_idx ON waste_emptied(device_id);
