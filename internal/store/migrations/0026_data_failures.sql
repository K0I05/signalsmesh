-- Data that failed and why: refused by the server, or not read from the
-- device by its edge node. There is one row for each time that has none.
CREATE TABLE data_failures (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    ts           timestamptz NOT NULL, -- of the data, or when it was refused if that is not known
    reason       text NOT NULL,
    PRIMARY KEY (resource_id, ts)
);
