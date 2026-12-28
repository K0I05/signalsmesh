-- What reports on data delivery and uptime need to know about device data
-- besides the readings themselves.

-- The streams that a device sends itself. Others on the same device are
-- worked out by the server, also while the device is silent.
CREATE TABLE sent_streams (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    stream       text NOT NULL,
    PRIMARY KEY (resource_id, stream)
);

-- When a sample arrived, for those that came more than a minute late, such as
-- what an edge node kept while its link was down.
CREATE TABLE late_samples (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    ts           timestamptz NOT NULL,
    arrived_at   timestamptz NOT NULL,
    PRIMARY KEY (resource_id, ts)
);
