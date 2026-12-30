-- Places to park: assets with the server attribute "parking".
CREATE INDEX device_attributes_parking_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'parking';

CREATE TABLE parkings (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    filled       timestamptz,               -- up to when parking_hours is worked out
    cars         double precision NOT NULL DEFAULT 0, -- there at that time, for gates
    state        jsonb,                     -- now
    spaces       jsonb,                     -- each space with a sensor, by device
    note         text NOT NULL DEFAULT ''   -- what is wrong with its settings
);
CREATE INDEX parkings_due_idx ON parkings(due);

CREATE TABLE parking_hours (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    hour         timestamptz NOT NULL,
    used         real NOT NULL,             -- % taken, on average
    full_min     smallint NOT NULL,
    known_min    smallint NOT NULL,
    came         integer NOT NULL,          -- cars
    PRIMARY KEY (resource_id, hour)
);
