-- Pictures sent by cameras.

-- A device that has sent a picture. keep_days NULL follows the server's
-- default, 0 keeps pictures for good.
CREATE TABLE cameras (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    keep_days    int CHECK (keep_days >= 0)
);

CREATE TABLE images (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id   uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    ts            timestamptz NOT NULL,
    content_type  text NOT NULL,
    size          bigint NOT NULL,
    width         int NOT NULL,
    height        int NOT NULL,
    sha256        text NOT NULL,
    kept          boolean NOT NULL DEFAULT false,  -- never deleted for its age
    note          text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (resource_id, ts, sha256)               -- sent twice is stored once
);
CREATE INDEX images_device_idx ON images(resource_id, ts DESC, id DESC) INCLUDE (size, kept);

-- The bytes are apart from the descriptions, so lists stay quick. They are
-- compressed already.
CREATE TABLE image_data (
    image_id  uuid PRIMARY KEY REFERENCES images(id) ON DELETE CASCADE,
    data      bytea NOT NULL,
    thumb     bytea NOT NULL
);
ALTER TABLE image_data ALTER COLUMN data SET STORAGE EXTERNAL, ALTER COLUMN thumb SET STORAGE EXTERNAL;

ALTER TABLE workspace_quotas ADD COLUMN max_image_mb bigint;
