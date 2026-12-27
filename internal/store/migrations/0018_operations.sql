-- Working with equipment as an operator: setting alarms aside for a while,
-- tags on equipment that must not be operated, why a command was sent, and a
-- log of what people did.

ALTER TABLE alarms ADD COLUMN ack_note text NOT NULL DEFAULT '';
CREATE INDEX alarms_cleared_idx ON alarms(workspace_id, cleared_at) WHERE cleared_at IS NOT NULL;
CREATE INDEX alarms_acked_idx ON alarms(workspace_id, acked_at) WHERE acked_at IS NOT NULL;

-- Why it was sent, in the words of who sent it.
ALTER TABLE device_commands ADD COLUMN reason text NOT NULL DEFAULT '';
CREATE INDEX device_commands_created_idx ON device_commands(created_at);

-- A rule's alarms on one device, set aside until a set time. The row stays
-- until the engine has told people about what is still wrong by then.
CREATE TABLE alarm_shelves (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_id      uuid NOT NULL REFERENCES alarm_rules(id) ON DELETE CASCADE,
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    since        timestamptz NOT NULL,     -- alarms raised from then on were not sent to anyone
    until        timestamptz NOT NULL,
    reason       text NOT NULL,
    set_by_name  text NOT NULL,
    set_at       timestamptz NOT NULL,
    ended_early  boolean NOT NULL DEFAULT false, -- by a person, who is in the log
    UNIQUE (rule_id, resource_id)
);
CREATE INDEX alarm_shelves_until_idx ON alarm_shelves(until);

-- Tags that people hang on equipment. "stop": nothing may be sent to it.
-- "caution": it may, but whoever does should read the note.
CREATE TABLE device_tags (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('stop', 'caution')),
    note         text NOT NULL,
    set_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    set_by_name  text NOT NULL,
    set_at       timestamptz NOT NULL
);
CREATE INDEX device_tags_device_idx ON device_tags(resource_id);

-- What is not kept elsewhere: notes, tags and shelves. Alarms and commands
-- come from their own tables.
CREATE TABLE operator_log (
    id             bigserial PRIMARY KEY,
    workspace_id   uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    resource_id    uuid REFERENCES resources(id) ON DELETE SET NULL,
    resource_name  text NOT NULL DEFAULT '',
    at             timestamptz NOT NULL,
    kind           text NOT NULL CHECK (kind IN ('note', 'handover', 'tag', 'shelf')),
    text           text NOT NULL,
    by_name        text NOT NULL DEFAULT ''   -- empty: not by a person
);
CREATE INDEX operator_log_idx ON operator_log(workspace_id, at DESC);
