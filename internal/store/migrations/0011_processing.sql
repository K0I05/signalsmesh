-- Data processing: calculations, automations and the queue that feeds them.

-- Calculations turn new values into further values as they arrive.
CREATE TABLE calculations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    runs          bigint NOT NULL DEFAULT 0,
    last_run_at   timestamptz,
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- Automations run steps (commands, webhooks, AI, ...) when a condition holds.
CREATE TABLE automations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    enabled       boolean NOT NULL DEFAULT true,
    runs          bigint NOT NULL DEFAULT 0,
    last_run_at   timestamptz,
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- Changes waiting to be processed. Rows are written in the same transaction
-- as the data, so nothing is missed when a server stops, and only while
-- some calculation or automation is enabled.
CREATE TABLE data_queue (
    id           bigserial PRIMARY KEY,
    resource_id  uuid NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('data', 'attributes', 'alarm')),
    ts           timestamptz NOT NULL,
    vals         jsonb NOT NULL,
    trail        text[] NOT NULL DEFAULT '{}', -- what already ran in this chain, to stop loops
    backfill     boolean NOT NULL DEFAULT false,
    only_id      uuid,                         -- a backfill is for one calculation
    attempts     int NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX data_queue_next_idx ON data_queue(backfill, id);

-- Group results that must be worked out again, at most once per interval.
CREATE TABLE rollup_state (
    calculation_id  uuid NOT NULL REFERENCES calculations(id) ON DELETE CASCADE,
    target_id       uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    due_at          timestamptz,
    last_run_at     timestamptz,
    trail           text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (calculation_id, target_id)
);
CREATE INDEX rollup_due_idx ON rollup_state(due_at) WHERE due_at IS NOT NULL;

-- Whether an automation's condition currently holds, per device.
CREATE TABLE automation_state (
    automation_id  uuid NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    resource_id    uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    active         boolean NOT NULL DEFAULT false,
    fired_at       timestamptz,
    PRIMARY KEY (automation_id, resource_id)
);

-- One row per time an automation fired: its queue entry and its log.
CREATE TABLE automation_runs (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    automation_id  uuid NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    resource_id    uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    queue_id       bigint NOT NULL,
    ts             timestamptz NOT NULL,
    spec           jsonb NOT NULL,              -- the steps as they were when it fired
    state          jsonb NOT NULL DEFAULT '{}', -- values, and how far the run got
    trail          text[] NOT NULL DEFAULT '{}',
    status         text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'waiting', 'done', 'failed')),
    attempts       int NOT NULL DEFAULT 0,
    next_at        timestamptz NOT NULL DEFAULT now(), -- when to start, or while running when the claim ends
    log            jsonb NOT NULL DEFAULT '[]',
    error          text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    finished_at    timestamptz,
    UNIQUE (automation_id, queue_id)
);
CREATE INDEX automation_runs_next_idx ON automation_runs(next_at) WHERE status IN ('queued', 'running', 'waiting');
CREATE INDEX automation_runs_recent_idx ON automation_runs(automation_id, created_at DESC);
