-- Bounded schema compatibility check, not full schema identity. No data mutation.
DO $$
DECLARE n text; definition text; predicate text; col record;
BEGIN
  FOREACH n IN ARRAY ARRAY['projects','installations','messages','deliveries','outbox','devices','device_presence'] LOOP
    IF to_regclass('public.' || n) IS NULL THEN RAISE EXCEPTION 'missing table'; END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid=to_regclass('public.'||n) AND contype='p')
    THEN RAISE EXCEPTION 'missing primary key'; END IF;
  END LOOP;
  FOREACH n IN ARRAY ARRAY['device_id','sequence','last_attempt_at','current_retry_outbox_id','retry_clock_at'] LOOP
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='deliveries' AND column_name=n)
    THEN RAISE EXCEPTION 'missing delivery column'; END IF;
  END LOOP;
  FOR col IN SELECT * FROM (VALUES
      ('sequence','int8'), ('device_id','text'), ('status','text'), ('attempt_count','int4'),
      ('last_attempt_at','timestamptz'), ('current_retry_outbox_id','int8'), ('retry_clock_at','timestamptz')
      ) AS required(name,kind) LOOP
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public'
        AND table_name='deliveries' AND column_name=col.name AND udt_name=col.kind)
    THEN RAISE EXCEPTION 'incompatible delivery column type'; END IF;
  END LOOP;
  FOREACH n IN ARRAY ARRAY['message_id','installation_id','device_id'] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conrelid='public.deliveries'::regclass
      AND c.contype='f' AND c.convalidated
      AND c.conkey=ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid=c.conrelid AND attname=n)]::smallint[]
      AND c.confrelid=CASE n WHEN 'message_id' THEN 'public.messages'::regclass WHEN 'installation_id' THEN 'public.installations'::regclass ELSE 'public.devices'::regclass END
      AND c.confkey=ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid=c.confrelid AND attname='id')]::smallint[])
    THEN RAISE EXCEPTION 'incompatible delivery reference'; END IF;
  END LOOP;
  FOREACH n IN ARRAY ARRAY['installations','devices'] LOOP
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=n AND column_name='next_sequence' AND data_type='bigint')
    THEN RAISE EXCEPTION 'missing sequence counter'; END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid=to_regclass('public.'||n) AND contype='c' AND pg_get_constraintdef(oid) LIKE '%next_sequence > 0%')
    THEN RAISE EXCEPTION 'missing sequence check'; END IF;
  END LOOP;
  FOREACH n IN ARRAY ARRAY['deliveries_retry_clock_idx','deliveries_ack_deadline_idx','outbox_claimable_idx'] LOOP
    IF to_regclass('public.'||n) IS NULL THEN RAISE EXCEPTION 'missing lifecycle index'; END IF;
  END LOOP;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='public.messages' ::regclass AND contype='u' AND pg_get_constraintdef(oid)='UNIQUE (project_id, idempotency_key)')
  THEN RAISE EXCEPTION 'missing idempotency constraint'; END IF;
  IF (SELECT count(*) FROM pg_constraint WHERE conrelid='public.deliveries'::regclass AND contype='f') <> 3
  THEN RAISE EXCEPTION 'delivery foreign key mismatch'; END IF;
  FOREACH n IN ARRAY ARRAY['deliveries_installation_sequence_idx','deliveries_device_sequence_idx'] LOOP
    SELECT pg_get_indexdef(i.indexrelid), pg_get_expr(i.indpred,i.indrelid)
      INTO definition,predicate FROM pg_index i WHERE i.indexrelid=to_regclass('public.'||n)
      AND i.indrelid='public.deliveries'::regclass AND i.indisunique AND i.indisvalid AND i.indisready AND i.indnkeyatts=2;
    IF definition IS NULL THEN RAISE EXCEPTION 'missing valid unique index'; END IF;
    IF n='deliveries_installation_sequence_idx' THEN
      IF definition NOT LIKE '%(installation_id, sequence)%' OR predicate IS DISTINCT FROM '((device_id IS NULL) AND (sequence IS NOT NULL))'
      THEN RAISE EXCEPTION 'installation scope mismatch'; END IF;
    ELSE
      IF definition NOT LIKE '%(device_id, sequence)%' OR predicate IS DISTINCT FROM '((device_id IS NOT NULL) AND (sequence IS NOT NULL))'
      THEN RAISE EXCEPTION 'device scope mismatch'; END IF;
    END IF;
  END LOOP;
END $$;
SELECT 'SCHEMA_OK';
