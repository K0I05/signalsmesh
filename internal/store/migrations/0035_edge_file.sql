-- What the configuration file of an edge node has, as the edge node tells it:
-- without passwords and tokens. Devices of it can be taken over in the app.
ALTER TABLE edge_nodes ADD COLUMN file jsonb;
ALTER TABLE edge_nodes ADD COLUMN file_revision text NOT NULL DEFAULT '';

-- The device of the file that this was taken over from: the hash of its token.
ALTER TABLE edge_devices ADD COLUMN file_key text NOT NULL DEFAULT '';
ALTER TABLE edge_jobs ADD COLUMN file_key text NOT NULL DEFAULT '';
