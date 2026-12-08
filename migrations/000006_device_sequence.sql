BEGIN;

ALTER TABLE devices
    ADD COLUMN next_sequence bigint NOT NULL DEFAULT 1
    CHECK (next_sequence > 0);

COMMIT;
