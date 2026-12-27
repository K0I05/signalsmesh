-- Logs of traffic signals: when each light and detector changed.

-- A device that has sent such a log.
CREATE TABLE signal_recorders (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    last_at      timestamptz NOT NULL  -- of its newest event
);

-- A busy signal has over 100,000 events a day, so those of a minute are one
-- row (internal/signalperf packs them).
CREATE TABLE signal_events (
    resource_id  uuid NOT NULL REFERENCES signal_recorders(resource_id) ON DELETE CASCADE,
    minute       timestamptz NOT NULL,
    events       bytea NOT NULL,
    PRIMARY KEY (resource_id, minute)
);
CREATE INDEX signal_events_minute_idx ON signal_events(minute);

-- What the log says about each hour. changed_at is set while the hour has
-- to be worked out, for the first time or again.
CREATE TABLE signal_hours (
    resource_id  uuid NOT NULL REFERENCES signal_recorders(resource_id) ON DELETE CASCADE,
    hour         timestamptz NOT NULL,
    changed_at   timestamptz,
    recorded     double precision NOT NULL DEFAULT 0, -- seconds
    phases       jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (resource_id, hour)
);
CREATE INDEX signal_hours_changed_idx ON signal_hours(hour) WHERE changed_at IS NOT NULL;
