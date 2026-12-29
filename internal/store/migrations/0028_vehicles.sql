-- Vehicles: devices with the server attribute "vehicle".
CREATE INDEX device_attributes_vehicle_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'vehicle';

-- Trackers that connect to the server itself, by the IMEI they say they have.
CREATE TABLE trackers (
    imei         text PRIMARY KEY,
    resource_id  uuid NOT NULL UNIQUE REFERENCES resources(id) ON DELETE CASCADE,
    seen_at      timestamptz,             -- of its last packet
    vals         jsonb,                   -- the last value of each ID it sends
    problem      text NOT NULL DEFAULT '' -- why its last packet was not stored
);

-- Which times of a vehicle have new positions, for which its passes over
-- roads are to be worked out. n counts the changes, so that one that comes
-- meanwhile is not lost.
CREATE TABLE vehicle_changes (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    from_ts      timestamptz NOT NULL,
    to_ts        timestamptz NOT NULL,
    n            bigint NOT NULL DEFAULT 1,
    looked_at    timestamptz
);

-- Each drive of a vehicle over a road, which is an asset with a path.
CREATE TABLE road_passes (
    road_id     uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    vehicle_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    started_at  timestamptz NOT NULL,
    ended_at    timestamptz NOT NULL,
    back        boolean NOT NULL,           -- against the direction of the path
    metres      double precision NOT NULL,
    plowed      jsonb NOT NULL,             -- [[from, to], ...] in metres from the start of the path
    treated     jsonb NOT NULL,
    kg          double precision,           -- null: the spreader does not say
    litres      double precision,
    material    text NOT NULL DEFAULT '',
    PRIMARY KEY (road_id, vehicle_id, started_at, back)
);
CREATE INDEX road_passes_time_idx ON road_passes(road_id, ended_at DESC);
CREATE INDEX road_passes_vehicle_idx ON road_passes(vehicle_id, ended_at DESC);
