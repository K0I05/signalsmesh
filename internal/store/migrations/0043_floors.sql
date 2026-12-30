-- The floors of a building with their rooms, and a drawing of each.
CREATE TABLE building_floors (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    position     int NOT NULL DEFAULT 0,
    name         text NOT NULL,
    rooms        jsonb NOT NULL DEFAULT '[]',
    picture      bytea,
    picture_type text NOT NULL DEFAULT '',
    width        int NOT NULL DEFAULT 0,   -- of the picture
    height       int NOT NULL DEFAULT 0,
    drawn_at     timestamptz               -- when the picture came
);
CREATE INDEX building_floors_idx ON building_floors(resource_id, position);

-- What a person proposes, in place of an automation.
ALTER TABLE approvals
    ADD COLUMN asked_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN asked_by_name  text NOT NULL DEFAULT '',
    ADD COLUMN second         boolean NOT NULL DEFAULT false, -- somebody else has to approve it
    ADD COLUMN back_at        timestamptz;                    -- when it is taken back
CREATE INDEX approvals_back_idx ON approvals(back_at) WHERE back_at IS NOT NULL AND ended_at IS NULL;
CREATE INDEX approvals_asked_idx ON approvals(expires_at) WHERE status = 'pending' AND automation_id IS NULL;
