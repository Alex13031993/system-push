BEGIN;

ALTER TABLE deliveries
    ADD COLUMN last_attempt_at timestamptz;

UPDATE deliveries
SET last_attempt_at = sent_at
WHERE status = 'sent'
  AND last_attempt_at IS NULL;

CREATE INDEX deliveries_ack_deadline_idx
    ON deliveries (last_attempt_at)
    WHERE status = 'sent';

COMMIT;
