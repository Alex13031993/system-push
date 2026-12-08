BEGIN;

ALTER TABLE deliveries
    ADD COLUMN current_retry_outbox_id bigint,
    ADD COLUMN retry_clock_at timestamptz;

-- Preserve the previous scanner's deadline for deliveries already sent.
UPDATE deliveries
SET retry_clock_at = COALESCE(last_attempt_at, sent_at)
WHERE status = 'sent';

-- No safe deadline can be inferred for a malformed historical sent row.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM deliveries WHERE status = 'sent' AND retry_clock_at IS NULL) THEN
        RAISE EXCEPTION 'sent delivery has no retry scheduling timestamp';
    END IF;
END
$$;

CREATE INDEX deliveries_retry_clock_idx
    ON deliveries (retry_clock_at)
    WHERE status = 'sent';

COMMIT;
