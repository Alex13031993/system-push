BEGIN;

ALTER TABLE deliveries
    ADD COLUMN device_id text REFERENCES devices(id);

CREATE UNIQUE INDEX deliveries_device_sequence_idx
    ON deliveries (device_id, sequence)
    WHERE device_id IS NOT NULL AND sequence IS NOT NULL;

COMMIT;
