BEGIN;

CREATE TABLE devices (
    id            text PRIMARY KEY,
    public_key    text NOT NULL,
    status        text NOT NULL CHECK (status IN ('pending', 'active', 'revoked')),
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    last_seen_at  timestamptz
);

ALTER TABLE installations
    ADD COLUMN device_id text REFERENCES devices(id);

CREATE INDEX installations_device_idx
    ON installations (device_id)
    WHERE device_id IS NOT NULL;

COMMIT;
