BEGIN;

-- Block delivery writes until both stream constraints are installed at COMMIT.
-- Existing rows satisfying the former index necessarily satisfy this subset.
LOCK TABLE deliveries IN ACCESS EXCLUSIVE MODE;

DROP INDEX deliveries_installation_sequence_idx;
CREATE UNIQUE INDEX deliveries_installation_sequence_idx
    ON deliveries (installation_id, sequence)
    WHERE device_id IS NULL AND sequence IS NOT NULL;

-- Keep deliveries_device_sequence_idx unchanged. No data/counters are rewritten.
-- No automatic down migration: cross-stream overlaps can make the old index invalid.
COMMIT;
