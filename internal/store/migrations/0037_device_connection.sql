-- How a device last sent data itself, and when, for its page.
ALTER TABLE device_credentials
    ADD COLUMN via    text,
    ADD COLUMN via_at timestamptz;
