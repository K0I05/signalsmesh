-- Water in the soil of fields, and orders to water them.
ALTER TABLE fields ADD COLUMN water jsonb; -- the advice as last worked out
ALTER TABLE field_days
    ADD COLUMN seen  jsonb,            -- what else the station measured
    ADD COLUMN ahead jsonb,            -- the last forecast that had the whole day
    ADD COLUMN hand  double precision, -- rain that somebody read, mm
    ADD COLUMN given double precision; -- water that somebody says was given, mm

-- Each order comes from a person. The server sends it to the valve when it is
-- time, with how long the valve is to stay open.
CREATE TABLE waterings (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    valve        text NOT NULL,
    pump         text NOT NULL DEFAULT '', -- fields with the same one wait for each other
    status       text NOT NULL DEFAULT 'planned'
                 CHECK (status IN ('planned', 'sent', 'running', 'done', 'failed', 'missed', 'skipped', 'cancelled')),
    starts_at    timestamptz NOT NULL,
    seconds      int NOT NULL CHECK (seconds > 0),
    mm           double precision NOT NULL, -- that it is meant to give
    got          double precision,          -- that it gave, by the meter or by the clock
    metered      boolean NOT NULL DEFAULT false,
    meter_from   double precision,          -- the counter before it
    command_id   uuid,
    began_at     timestamptz,
    ended_at     timestamptz,
    advice       jsonb,                     -- of when it was ordered
    note         text NOT NULL DEFAULT '',
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_name text NOT NULL DEFAULT '',
    stopped_name text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX waterings_field_idx ON waterings(resource_id, created_at DESC);
CREATE INDEX waterings_open_idx ON waterings(starts_at) WHERE status IN ('planned', 'sent', 'running');
