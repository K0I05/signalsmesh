-- Quality checks on readings as they arrive.

-- What the checks made of a reading: 0 good, 1 suspect, 2 bad, and null when
-- nothing checked it. checks names those that it failed.
ALTER TABLE stream_points ADD COLUMN mark smallint, ADD COLUMN checks text[];

-- quality is what is remembered between readings, such as since when the
-- value has been the same.
ALTER TABLE stream_latest ADD COLUMN mark smallint, ADD COLUMN checks text[], ADD COLUMN quality jsonb;

-- What people decided about a stream, which goes before the checks.
CREATE TABLE quality_holds (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    stream       text NOT NULL,
    mark         smallint NOT NULL CHECK (mark IN (0, 2)), -- trust it, or leave it out
    note         text NOT NULL,
    since        timestamptz NOT NULL,
    until        timestamptz, -- null: until someone ends it
    set_by_name  text NOT NULL,
    set_at       timestamptz NOT NULL,
    PRIMARY KEY (resource_id, stream)
);

-- Raised by a reading that is suspect.
ALTER TABLE alarms ADD COLUMN suspect boolean NOT NULL DEFAULT false;

-- The streams among vals that are suspect. Bad ones are not in the queue.
ALTER TABLE data_queue ADD COLUMN suspect text[];

ALTER TABLE operator_log DROP CONSTRAINT operator_log_kind_check;
ALTER TABLE operator_log ADD CONSTRAINT operator_log_kind_check CHECK (kind IN ('note', 'handover', 'tag', 'shelf', 'quality'));
