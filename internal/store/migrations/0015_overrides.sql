-- Commands that automations send without asking first, and how people
-- override them.

-- The record of a command also covers those sent automatically, and when what
-- it did was taken back.
ALTER TABLE approvals DROP CONSTRAINT approvals_status_check;
ALTER TABLE approvals ADD CONSTRAINT approvals_status_check
    CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn', 'expired', 'sent'));
ALTER TABLE approvals
    ADD COLUMN undo            jsonb,                       -- params of the command that takes it back, if there is one
    ADD COLUMN end_when        text NOT NULL DEFAULT '',    -- it is taken back when this is true
    ADD COLUMN lasts_until     timestamptz,                 -- when it ends by itself; null is never
    ADD COLUMN ended_at        timestamptz,                 -- when it was taken back or replaced
    ADD COLUMN ended_by_name   text NOT NULL DEFAULT '',    -- empty: not by a person
    ADD COLUMN end_reason      text NOT NULL DEFAULT '',
    ADD COLUMN end_command_ids uuid[] NOT NULL DEFAULT '{}';
CREATE INDEX approvals_live_idx ON approvals(automation_id, resource_id)
    WHERE status IN ('approved', 'sent') AND undo IS NOT NULL AND ended_at IS NULL;

-- From then on the automation fires again, whatever its cooldown says.
ALTER TABLE automation_state ADD COLUMN retry_at timestamptz;

-- Which automations may send without asking, for which source. No row: ask.
CREATE TABLE automation_automatic (
    automation_id  uuid NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    resource_id    uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    set_by_name    text NOT NULL,
    set_at         timestamptz NOT NULL,
    PRIMARY KEY (automation_id, resource_id)
);

-- Devices that a person keeps automatic commands off for a while.
CREATE TABLE device_holds (
    resource_id     uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    until           timestamptz NOT NULL,
    automation_ids  uuid[] NOT NULL DEFAULT '{}', -- whose commands the person took back: these do not even ask
    reason          text NOT NULL DEFAULT '',
    set_by_name     text NOT NULL,
    set_at          timestamptz NOT NULL
);
