-- Commands that an automation proposes and a person must approve first.
CREATE TABLE approvals (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id     uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, -- of the automation
    -- What proposed it may be deleted; the record of who approved what stays.
    automation_id    uuid REFERENCES automations(id) ON DELETE SET NULL,
    automation_name  text NOT NULL,
    run_id           uuid REFERENCES automation_runs(id) ON DELETE SET NULL,
    step             int NOT NULL,
    resource_id      uuid REFERENCES resources(id) ON DELETE SET NULL,          -- what started the run
    resource_name    text NOT NULL,
    note             text NOT NULL DEFAULT '',
    vals             jsonb NOT NULL DEFAULT '{}',                               -- the readings behind it
    command          text NOT NULL,
    params           jsonb NOT NULL,                                            -- as proposed
    ttl_seconds      int NOT NULL,
    targets          jsonb NOT NULL,                                            -- [{"id", "name"}]
    status           text NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn', 'expired')),
    created_at       timestamptz NOT NULL,
    expires_at       timestamptz NOT NULL,
    decided_at       timestamptz,
    decided_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    decided_by_name  text NOT NULL DEFAULT '',
    reason           text NOT NULL DEFAULT '',                                  -- what the person, or the system, said
    sent_params      jsonb,                                                     -- as approved
    command_ids      uuid[] NOT NULL DEFAULT '{}'
);
-- One open question at a time for the same step and device.
CREATE UNIQUE INDEX approvals_pending_idx ON approvals(automation_id, resource_id, step) WHERE status = 'pending';
CREATE INDEX approvals_recent_idx ON approvals(workspace_id, created_at DESC);
CREATE INDEX approvals_run_idx ON approvals(run_id);
