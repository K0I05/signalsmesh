-- Sharing the engine's work between servers.

-- Servers that take part now. Each also holds a session lock on its id (see
-- store.Join), so that the others notice at once when its process ends.
CREATE TABLE engine_servers (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL,
    version     text NOT NULL,
    clock_ahead double precision NOT NULL DEFAULT 0, -- seconds, against the database
    started_at  timestamptz NOT NULL DEFAULT now(),
    seen_at     timestamptz NOT NULL DEFAULT now()
);

-- One row for each piece of work that one server at a time may do: a flow,
-- an alarm rule, a part of the queue or a job of the install. A server takes
-- it by writing its id and a new epoch. Whatever it then writes checks that
-- the epoch is still there, so a server that was given up cannot do harm.
CREATE SEQUENCE engine_epoch;
CREATE TABLE engine_work (
    kind        text NOT NULL CHECK (kind IN ('flow', 'rule', 'queue', 'job')),
    id          text NOT NULL,
    due_at      timestamptz NOT NULL,
    epoch       bigint NOT NULL DEFAULT 0,
    server      bigint,      -- who has it now; free when null or no longer in engine_servers
    settled_at  timestamptz, -- flows: all that was due by then is written
    partial_at  timestamptz, -- flows: when the window in progress was last refreshed
    PRIMARY KEY (kind, id)
);
CREATE INDEX engine_work_due_idx ON engine_work(kind, due_at);
INSERT INTO engine_work (kind, id, due_at) SELECT 'queue', n::text, now() FROM generate_series(0, 63) n;

-- The changes of one device or asset are always in the same bucket, and a
-- bucket is worked through by one server at a time, in order.
ALTER TABLE data_queue ADD COLUMN bucket smallint GENERATED ALWAYS AS (get_byte(uuid_send(resource_id), 15) & 63) STORED;
CREATE INDEX data_queue_bucket_idx ON data_queue(bucket, backfill, id);
DROP INDEX data_queue_next_idx;

-- A group result that is being worked out: due again at this time, in case
-- the server stops before it is written.
ALTER TABLE rollup_state ADD COLUMN taken_until timestamptz;
CREATE INDEX rollup_taken_idx ON rollup_state(taken_until) WHERE taken_until IS NOT NULL;

-- Who carries out an automation run. The epoch works as in engine_work.
ALTER TABLE automation_runs ADD COLUMN server bigint, ADD COLUMN epoch bigint NOT NULL DEFAULT 0;
CREATE INDEX automation_runs_server_idx ON automation_runs(server) WHERE status = 'running';

-- Alarm notifications still to be sent, written together with the alarm.
CREATE TABLE alarm_notices (
    id         bigserial PRIMARY KEY,
    alarm_id   uuid NOT NULL REFERENCES alarms(id) ON DELETE CASCADE,
    channel    text NOT NULL CHECK (channel IN ('webhook', 'email')),
    target     jsonb NOT NULL, -- secrets are still references
    event      jsonb NOT NULL,
    attempts   int NOT NULL DEFAULT 0,
    next_at    timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX alarm_notices_next_idx ON alarm_notices(next_at);
CREATE INDEX alarm_notices_order_idx ON alarm_notices(alarm_id, channel, id);

-- Which flows write a stream, and which rules read it.
CREATE INDEX flows_output_idx ON flows((spec->'output'->>'stream'));
CREATE INDEX alarm_rules_stream_idx ON alarm_rules((spec->'source'->>'stream'));

-- TimescaleDB adds an index on time alone. Nothing reads samples without
-- naming their device, and Postgres sometimes chose it to look up one sample:
-- slow when many devices have samples of the same time, as flow results do.
DROP INDEX IF EXISTS stream_points_ts_idx;
