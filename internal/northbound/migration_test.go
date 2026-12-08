// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestMigration13UpgradeRollbackAndPreservation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := fmt.Sprintf("upgrade_%d", time.Now().UnixNano())
	if _, e := f.pool.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); e != nil {
		t.Fatal(e)
	}
	cfg := f.pool.Config().Copy()
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		pool.Close()
		f.pool.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{name}.Sanitize()+" CASCADE")
	}()
	files, _ := filepath.Glob("../../migrations/*.sql")
	sort.Strings(files)
	for _, path := range files {
		if strings.Contains(path, "000013_") {
			break
		}
		raw, _ := os.ReadFile(path)
		if _, e = pool.Exec(ctx, string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	_, e = pool.Exec(ctx, `INSERT INTO projects(id) VALUES('upgrade');INSERT INTO devices(id,public_key,status,created_at,updated_at,next_sequence) VALUES('dev_seed','synthetic-public','active',now(),now(),77);INSERT INTO installations(id,project_id,application_id,public_key,status,created_at,device_id,next_sequence) VALUES('ins_seed','upgrade','app','synthetic-public','active',now(),'dev_seed',35);INSERT INTO messages(id,project_id,installation_id,idempotency_key,ttl_seconds,priority,status,created_at,expires_at) VALUES('msg_seed','upgrade','ins_seed','seed',300,'normal','accepted',now(),now()+interval '5 minutes');INSERT INTO deliveries(message_id,installation_id,device_id,sequence,status,attempt_count,acknowledged_at) VALUES('msg_seed','ins_seed','dev_seed',13,'acknowledged',2,now());INSERT INTO outbox(aggregate_type,aggregate_id,event_type,payload) VALUES('message','msg_seed','message.queued','{"message_id":"msg_seed"}');`)
	if e != nil {
		t.Fatal(e)
	}
	snapshot := func() string {
		var v string
		e := pool.QueryRow(ctx, `SELECT md5(jsonb_build_object('devices',(SELECT jsonb_agg(to_jsonb(d)) FROM devices d),'installations',(SELECT jsonb_agg(to_jsonb(i)) FROM installations i),'messages',(SELECT jsonb_agg(to_jsonb(m)) FROM messages m),'deliveries',(SELECT jsonb_agg(to_jsonb(d)) FROM deliveries d),'outbox',(SELECT jsonb_agg(to_jsonb(o)) FROM outbox o))::text)`).Scan(&v)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	before := snapshot()
	var fileBefore uint32
	if e = pool.QueryRow(ctx, `SELECT pg_relation_filenode('devices')`).Scan(&fileBefore); e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile("../../migrations/000013_northbound.sql")
	connection, e := pool.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	broken := strings.Replace(string(raw), "COMMIT;", "SELECT 1/0;\nCOMMIT;", 1)
	if _, e = connection.Exec(ctx, broken); e == nil {
		t.Fatal("faulted migration committed")
	}
	connection.Exec(ctx, "ROLLBACK")
	connection.Release()
	var exists bool
	if e = pool.QueryRow(ctx, `SELECT to_regclass('nb_messages') IS NOT NULL`).Scan(&exists); e != nil || exists {
		t.Fatal("failed DDL not rolled back", exists, e)
	}
	if snapshot() != before {
		t.Fatal("rollback changed M2 state")
	}
	if _, e = pool.Exec(ctx, string(raw)); e != nil {
		t.Fatal(e)
	}
	if snapshot() != before {
		t.Fatal("schema13 changed existing M2 state")
	}
	var fileAfter uint32
	if e = pool.QueryRow(ctx, `SELECT pg_relation_filenode('devices')`).Scan(&fileAfter); e != nil || fileBefore != fileAfter {
		t.Fatal("storage identity changed")
	}
	var invalid int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE connamespace=$1::regnamespace AND NOT convalidated`, name).Scan(&invalid); e != nil || invalid != 0 {
		t.Fatal("unvalidated constraints", e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO nb_projects(project_id,daily_quota) VALUES('upgrade',0)`); e == nil {
		t.Fatal("quota constraint not enforced")
	}
	if _, e = pool.Exec(ctx, `INSERT INTO nb_messages(id,project_id,application_id,installation_id,input,accepted_at,not_before,expires_at,state) VALUES('invalid','upgrade','missing_app','ins_seed','{}',now(),now(),now(),'scheduled')`); e == nil {
		t.Fatal("scope FK not enforced")
	}
	t.Log("schema12→13 and injected transactional DDL rollback PASS; existing device/installation counters, message/delivery/outbox records and device storage filenode preserved")
}
