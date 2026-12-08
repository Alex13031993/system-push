BEGIN;

CREATE TABLE device_presence (
    device_id text PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    gateway_id text NOT NULL,
    session_id text NOT NULL,
    lease_expires_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX device_presence_lease_expires_idx
    ON device_presence (lease_expires_at);

COMMIT;
