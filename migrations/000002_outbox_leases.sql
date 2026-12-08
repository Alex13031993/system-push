BEGIN;

ALTER TABLE outbox
    ADD COLUMN attempt_count integer NOT NULL DEFAULT 0,
    ADD COLUMN available_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN locked_by text,
    ADD COLUMN locked_until timestamptz,
    ADD COLUMN last_error text;

DROP INDEX outbox_unpublished_idx;
CREATE INDEX outbox_claimable_idx
    ON outbox (available_at, id)
    WHERE published_at IS NULL;

COMMIT;
