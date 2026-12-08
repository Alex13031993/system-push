BEGIN;

ALTER TABLE deliveries
    ADD CONSTRAINT deliveries_status_check
    CHECK (status IN ('queued', 'sent', 'acknowledged', 'displayed', 'opened', 'expired', 'failed'));

CREATE UNIQUE INDEX deliveries_installation_sequence_idx
    ON deliveries (installation_id, sequence)
    WHERE sequence IS NOT NULL;

COMMIT;
