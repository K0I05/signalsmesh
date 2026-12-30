-- How devices and assets hang together: what contains, feeds, measures,
-- controls or serves what, and from when to when.
CREATE TABLE relations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    from_id      uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    to_id        uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('contains', 'feeds', 'measures', 'controls', 'serves')),
    medium       text NOT NULL DEFAULT '', -- what flows, for feeds
    starts_at    timestamptz NOT NULL DEFAULT now(),
    ends_at      timestamptz,              -- not from then on
    note         text NOT NULL DEFAULT '',
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (from_id <> to_id),
    CHECK (ends_at > starts_at)
);
CREATE UNIQUE INDEX relations_open_idx ON relations(from_id, to_id, kind, medium) WHERE ends_at IS NULL;
CREATE INDEX relations_from_idx ON relations(from_id);
CREATE INDEX relations_to_idx ON relations(to_id);

-- Suggestions that someone turned down.
CREATE TABLE relation_refusals (
    from_id      uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    to_id        uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    kind         text NOT NULL,
    refused_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    refused_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (from_id, to_id, kind)
);
CREATE INDEX relation_refusals_to_idx ON relation_refusals(to_id);
