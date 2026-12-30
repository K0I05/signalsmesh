-- The service that sends a workspace's text messages and calls. Those below
-- it use it too. Its token is a secret of the workspace.
CREATE TABLE phone_services (
    workspace_id  uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    spec          jsonb NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- Whom to text and call about an alarm, one after the other.
CREATE TABLE call_lists (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

-- One time that a list is gone through, for one or more alarms at once, or to
-- test one person.
CREATE TABLE call_runs (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    list_id       uuid NOT NULL REFERENCES call_lists(id) ON DELETE CASCADE,
    test          text NOT NULL DEFAULT '',  -- the phone number that a test is for
    started_at    timestamptz NOT NULL,
    state         text NOT NULL DEFAULT 'calling' CHECK (state IN ('calling', 'taken', 'nobody', 'over')),
    turn          int NOT NULL DEFAULT 0,    -- how many people had their turn, over all rounds
    next_at       timestamptz NOT NULL,      -- when the next one has theirs
    look_at       timestamptz NOT NULL,      -- when a server looks at it again
    taken_by      text NOT NULL DEFAULT '',
    taken_at      timestamptz,
    note          text NOT NULL DEFAULT '',  -- why it does not go on
    ended_at      timestamptz                -- nothing is left to do
);
CREATE UNIQUE INDEX call_runs_open_idx ON call_runs(list_id) WHERE state = 'calling' AND test = '';
CREATE INDEX call_runs_look_idx ON call_runs(look_at) WHERE ended_at IS NULL;
CREATE INDEX call_runs_list_idx ON call_runs(list_id, started_at DESC);

CREATE TABLE call_run_alarms (
    run_id    uuid NOT NULL REFERENCES call_runs(id) ON DELETE CASCADE,
    alarm_id  uuid NOT NULL REFERENCES alarms(id) ON DELETE CASCADE,
    told      boolean NOT NULL DEFAULT false, -- it was in a message
    PRIMARY KEY (run_id, alarm_id)
);
CREATE INDEX call_run_alarms_alarm_idx ON call_run_alarms(alarm_id);

CREATE TABLE call_messages (
    id         bigserial PRIMARY KEY,
    list_id    uuid NOT NULL REFERENCES call_lists(id) ON DELETE CASCADE,
    run_id     uuid NOT NULL REFERENCES call_runs(id) ON DELETE CASCADE,
    person     text NOT NULL,
    phone      text NOT NULL,
    way        text NOT NULL CHECK (way IN ('text', 'call')),
    kind       text NOT NULL, -- alarm, more, taken, over or test
    turn       int NOT NULL,  -- of the run
    body       text NOT NULL,
    key        text NOT NULL UNIQUE, -- in the address that a pressed key is sent to
    sid        text NOT NULL DEFAULT '', -- of the service
    status     text NOT NULL DEFAULT '',
    error      text NOT NULL DEFAULT '',
    done       boolean NOT NULL DEFAULT false, -- the status is the last one
    sent_at    timestamptz NOT NULL,  -- until it is sent: when it was written
    their_at   timestamptz, -- the same by the clock of the service
    answered   timestamptz
);
CREATE INDEX call_messages_run_idx ON call_messages(run_id, id);
CREATE INDEX call_messages_list_idx ON call_messages(list_id, sent_at);

ALTER TABLE alarms ADD COLUMN acked_name text NOT NULL DEFAULT ''; -- of a person without an account, who answered by phone
