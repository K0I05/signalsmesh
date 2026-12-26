-- What a levels calculation remembers per device or asset: which levels are
-- on, and since when each has been about to change.
CREATE TABLE level_state (
    calculation_id  uuid NOT NULL REFERENCES calculations(id) ON DELETE CASCADE,
    resource_id     uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    state           jsonb NOT NULL,
    PRIMARY KEY (calculation_id, resource_id)
);
