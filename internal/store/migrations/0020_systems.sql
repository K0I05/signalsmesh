-- Systems: devices and assets that do one job together, such as a high wind
-- warning with its stations, signs and beacons. They are resources, so they
-- are owned, labelled and shared like devices. A template (kind 'template')
-- holds what systems of one sort have in common; resources.template_id says
-- which one a system follows.
ALTER TABLE resources DROP CONSTRAINT resources_kind_check;
ALTER TABLE resources ADD CONSTRAINT resources_kind_check
    CHECK (kind IN ('device', 'asset', 'dashboard', 'flow', 'alarm_rule', 'template', 'system'));
CREATE INDEX resources_template_idx ON resources(template_id) WHERE template_id IS NOT NULL;

-- Filters and a part of the map that people come back to.
CREATE TABLE map_views (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id       uuid REFERENCES users(id) ON DELETE CASCADE, -- null: for everyone in the workspace
    name          text NOT NULL,
    spec          jsonb NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (workspace_id, user_id, name)
);
