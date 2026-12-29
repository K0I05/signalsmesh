-- Warnings of systems. The logic is in the spec of the system or its template;
-- this is what it remembers between two looks at the readings.
CREATE TABLE warning_states (
    system_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    state      jsonb NOT NULL,
    outcome    jsonb NOT NULL DEFAULT '{}', -- what the last look came to, for people
    problem    text NOT NULL DEFAULT '',
    written_at timestamptz,                 -- when the streams were last written
    updated_at timestamptz NOT NULL
);

-- What a warning sends goes out through automations that the engine keeps for
-- it, one for each response, so that approvals, holds and take-downs work alike.
ALTER TABLE automations
    ADD COLUMN system_id uuid REFERENCES resources(id) ON DELETE CASCADE,
    ADD COLUMN response  text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX automations_response_idx ON automations(system_id, response) WHERE system_id IS NOT NULL;
-- Their names come from those of the system and the response, and may be taken.
ALTER TABLE automations DROP CONSTRAINT automations_workspace_id_name_key;
CREATE UNIQUE INDEX automations_name_idx ON automations(workspace_id, name) WHERE system_id IS NULL;
