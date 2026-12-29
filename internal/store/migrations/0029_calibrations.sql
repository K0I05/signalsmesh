-- Calibrations of the instruments behind the readings. Each is kept as it was
-- written; the newest of a stream says when the next one is due.
CREATE TABLE calibrations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    stream       text NOT NULL,
    done_on      date NOT NULL,
    due_on       date,                      -- null: no next one planned
    result       text NOT NULL CHECK (result IN ('passed', 'adjusted', 'failed')),
    found_error  double precision,          -- before any adjustment, in the unit of the stream
    left_error   double precision,          -- after it
    done_by      text NOT NULL DEFAULT '',  -- person or laboratory
    certificate  text NOT NULL DEFAULT '',
    note         text NOT NULL DEFAULT '',
    recorded_by  text NOT NULL,
    recorded_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX calibrations_stream_idx ON calibrations(resource_id, stream, done_on DESC, recorded_at DESC);

ALTER TABLE operator_log DROP CONSTRAINT operator_log_kind_check;
ALTER TABLE operator_log ADD CONSTRAINT operator_log_kind_check CHECK (kind IN ('note', 'handover', 'tag', 'shelf', 'quality', 'calibration'));
