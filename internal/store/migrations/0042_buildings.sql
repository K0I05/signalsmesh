-- Buildings: assets with the server attribute "building".
CREATE INDEX device_attributes_building_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'building';

CREATE TABLE buildings (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    due          timestamptz NOT NULL DEFAULT 'epoch', -- when to look again
    filled       timestamptz,              -- up to when its hours are worked out
    checked      date,                     -- the last day on which late readings were looked for
    said         timestamptz,              -- when its streams were written last
    note         text NOT NULL DEFAULT ''  -- what is wrong with the settings
);
CREATE INDEX buildings_due_idx ON buildings(due);

-- What each piece of equipment and each meter did in an hour. "off" is while
-- the building was closed.
CREATE TABLE building_hours (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    device_id    uuid NOT NULL,
    stream       text NOT NULL,
    meter        boolean NOT NULL,
    hour         timestamptz NOT NULL,
    known        real NOT NULL,            -- hours with readings
    ran          real NOT NULL,            -- hours
    ran_off      real NOT NULL,
    used         double precision NOT NULL, -- kWh
    used_off     double precision NOT NULL,
    PRIMARY KEY (resource_id, meter, device_id, stream, hour)
);

-- Each day of a building in its own time zone.
CREATE TABLE building_days (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    day          date NOT NULL,
    open         boolean NOT NULL,
    known        real NOT NULL,            -- hours for which every meter has readings
    fuels        jsonb NOT NULL,           -- kWh by fuel
    lost         jsonb NOT NULL,           -- by equipment that ran while closed
    outside      double precision,         -- °C on average
    PRIMARY KEY (resource_id, day)
);
