// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"pushservice/internal/core"
	"pushservice/internal/delivery"
)

// Run only in a verified, disposable Unix-only cluster. Each case owns a schema.
func TestF28SequenceScopes(t *testing.T) {
	root := os.Getenv("F28_LAB_ROOT")
	if root == "" {
		t.Skip("F28_LAB_ROOT requires a disposable cluster")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(root), "push-f28-") || cfg.ConnConfig.Host != filepath.Join(root, "socket") || cfg.ConnConfig.Password != "" || cfg.ConnConfig.TLSConfig != nil || len(cfg.ConnConfig.Fallbacks) != 0 {
		t.Fatal("not an isolated Unix lab")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var dir, listen string
	var addr *string
	if err := admin.QueryRow(ctx, `SELECT current_setting('data_directory'),current_setting('listen_addresses'),inet_server_addr()::text`).Scan(&dir, &listen, &addr); err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(root, "data") || listen != "" || addr != nil {
		t.Fatal("server isolation mismatch")
	}
	for _, upgrade := range []bool{false, true} {
		t.Run(fmt.Sprintf("upgrade_%v", upgrade), func(t *testing.T) {
			schema := fmt.Sprintf("f28_%d", time.Now().UnixNano())
			if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
					t.Error(err)
				}
			}()
			c := cfg.Copy()
			c.ConnConfig.RuntimeParams["search_path"] = schema
			pool, err := pgxpool.NewWithConfig(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			r := &Repository{pool: pool}
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			apply := func(last int) {
				t.Helper()
				files, err := filepath.Glob("../../migrations/*.sql")
				if err != nil {
					t.Fatal(err)
				}
				for i, p := range files {
					if i >= last {
						break
					}
					b, err := os.ReadFile(p)
					if err != nil {
						t.Fatal(err)
					}
					exec(string(b))
				}
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			notFound := func(err error) {
				t.Helper()
				if !errors.Is(err, core.ErrNotFound) {
					t.Fatalf("expected ErrNotFound, got %v", err)
				}
			}
			terminal := func(err error) {
				t.Helper()
				if !errors.Is(err, delivery.ErrTerminal) {
					t.Fatalf("expected terminal, got %v", err)
				}
			}
			if upgrade {
				apply(10)
			} else {
				apply(11)
			}
			installation := func(id string) {
				t.Helper()
				exec(`INSERT INTO projects(id) VALUES($1)`, id)
				must(r.CreateInstallation(ctx, core.Installation{ID: id, ProjectID: id, ApplicationID: id, PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: time.Now().UTC()}))
			}
			device := func(id string) {
				t.Helper()
				now := time.Now().UTC()
				must(r.CreateDevice(ctx, core.Device{ID: id, PublicKey: integrationPublicKey(t), Status: "pending", CreatedAt: now, UpdatedAt: now}))
				must(r.ActivateDevice(ctx, id, now))
			}
			message := func(id, ins string, ttl time.Duration) {
				t.Helper()
				now := time.Now().UTC()
				_, dup, err := r.CreateMessageIdempotently(ctx, ins, id, core.Message{ID: id, ProjectID: ins, InstallationID: ins, Notification: core.Notification{Title: id}, Data: map[string]string{}, TTLSeconds: int(ttl / time.Second), Priority: "normal", Status: "accepted", CreatedAt: now, ExpiresAt: now.Add(ttl)})
				must(err)
				if dup {
					t.Fatal("duplicate fixture")
				}
			}
			snapshot := func() string {
				t.Helper()
				var s string
				must(pool.QueryRow(ctx, `SELECT jsonb_build_array((SELECT jsonb_agg(to_jsonb(d) ORDER BY message_id) FROM deliveries d),(SELECT jsonb_agg(to_jsonb(m) ORDER BY id) FROM messages m),(SELECT jsonb_agg(to_jsonb(i) ORDER BY id) FROM installations i),(SELECT jsonb_agg(to_jsonb(dv) ORDER BY id) FROM devices dv),(SELECT jsonb_agg(to_jsonb(o) ORDER BY id) FROM outbox o))::text`).Scan(&s))
				return s
			}
			installation("i")
			message("v1", "i", time.Hour)
			p, err := r.Prepare(ctx, "v1")
			must(err)
			if p.Message.Sequence != 1 {
				t.Fatal("v1 first sequence")
			}
			device("d")
			must(r.BindInstallationToDevice(ctx, "i", "d"))
			if upgrade {
				installation("old-v2-i")
				device("old-v2-d")
				must(r.BindInstallationToDevice(ctx, "old-v2-i", "old-v2-d"))
				message("old-v2", "old-v2-i", time.Hour)
				_, err := r.PrepareForDevice(ctx, "old-v2", "old-v2-d")
				must(err)
			}
			before := snapshot()
			b, err := os.ReadFile("../../migrations/000011_delivery_sequence_scopes.sql")
			must(err)
			if upgrade {
				// A reader holds ACCESS SHARE; the migration must wait, then fail atomically
				// at the deliberately short laboratory lock timeout.
				reader, e := pool.Begin(ctx)
				must(e)
				_, e = reader.Exec(ctx, "SELECT 1 FROM deliveries LIMIT 1")
				must(e)
				conn, e := pool.Acquire(ctx)
				must(e)
				_, e = conn.Exec(ctx, "SET lock_timeout='100ms'")
				must(e)
				_, e = conn.Exec(ctx, string(b))
				var pe *pgconn.PgError
				if !errors.As(e, &pe) || pe.Code != "55P03" {
					t.Fatalf("expected lock timeout: %v", e)
				}
				_, e = conn.Exec(ctx, "ROLLBACK")
				must(e)
				must(reader.Rollback(ctx))
				_, e = conn.Exec(ctx, "RESET lock_timeout")
				must(e)
				// Inject a CREATE error after DROP to exercise transactional DDL rollback.
				broken := strings.Replace(string(b), "WHERE device_id IS NULL AND sequence IS NOT NULL", "WHERE nonexistent_f28_column IS NULL", 1)
				_, e = conn.Exec(ctx, broken)
				if !errors.As(e, &pe) || pe.Code != "42703" {
					t.Fatalf("expected injected undefined-column failure, got %v", e)
				}
				_, e = conn.Exec(ctx, "ROLLBACK")
				must(e)
				conn.Release()
				var predicate string
				must(pool.QueryRow(ctx, `SELECT pg_get_expr(indpred,indrelid) FROM pg_index WHERE indexrelid='deliveries_installation_sequence_idx'::regclass`).Scan(&predicate))
				if strings.Contains(predicate, "device_id") {
					t.Fatal("failed migration changed old index")
				}
				if snapshot() != before {
					t.Fatal("failed migration changed data")
				}
				exec(string(b))
				t.Log("migration lock timeout / CREATE failure: old index and data restored")
			}
			if snapshot() != before {
				t.Fatal("R15 migration rewrote data")
			}
			t.Log("R15 PASS existing messages/deliveries/counters/outbox preserved")
			message("v2", "i", time.Hour)
			p, err = r.PrepareForDevice(ctx, "v2", "d")
			must(err)
			if p.Message.Sequence != 1 {
				t.Fatal("R2 v2 sequence")
			}
			p, err = r.PrepareForDevice(ctx, "v2", "d")
			must(err)
			if p.Message.Sequence != 1 {
				t.Fatal("R3 sequence changed")
			}
			t.Log("R1/R2/R3 PASS binding, cross-stream overlap and stable preparation")
			duplicate := func(id, ins, dev, index string) {
				t.Helper()
				message(id, ins, time.Hour)
				_, err := pool.Exec(ctx, `UPDATE deliveries SET sequence=1,device_id=NULLIF($2,'') WHERE message_id=$1`, id, dev)
				var pe *pgconn.PgError
				if !errors.As(err, &pe) || pe.Code != "23505" || pe.ConstraintName != index {
					t.Fatalf("duplicate guard: %v", err)
				}
			}
			duplicate("dup-v1", "i", "", "deliveries_installation_sequence_idx")
			duplicate("dup-v2", "i", "d", "deliveries_device_sequence_idx")
			installation("i2")
			must(r.BindInstallationToDevice(ctx, "i2", "d"))
			duplicate("dup-other-installation", "i2", "d", "deliveries_device_sequence_idx")
			t.Log("R4/R5 PASS same-stream duplicate guards including another installation")
			unchanged := snapshot()
			notFound(r.Acknowledge(ctx, "i", "v2", 1))
			notFound(r.AcknowledgeForDevice(ctx, "d", "i", "v1", 1))
			ok, err := r.ClaimInstallationWrite(ctx, "i", "v2", 1, 0)
			must(err)
			if ok {
				t.Fatal("cross-stream v1 claim")
			}
			ok, err = r.ClaimDeviceWrite(ctx, "d", "i", "v1", 1, 0)
			must(err)
			if ok {
				t.Fatal("cross-stream v2 claim")
			}
			notFound(r.MarkInstallationAttempt(ctx, "i", "v2", 1))
			notFound(r.MarkDeviceAttempt(ctx, "v1", "d", 1))
			if snapshot() != unchanged {
				t.Fatal("cross-stream operations changed rows")
			}
			ok, err = r.ClaimInstallationWrite(ctx, "i", "v1", 1, 0)
			must(err)
			if !ok {
				t.Fatal("v1 claim")
			}
			ok, err = r.ClaimDeviceWrite(ctx, "d", "i", "v2", 1, 0)
			must(err)
			if !ok {
				t.Fatal("v2 claim")
			}
			must(r.MarkInstallationAttempt(ctx, "i", "v1", 1))
			must(r.MarkDeviceAttempt(ctx, "v2", "d", 1))
			var accounted int
			must(pool.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE message_id IN ('v1','v2') AND attempt_count=1`).Scan(&accounted))
			if accounted != 2 {
				t.Fatal("accounting")
			}
			t.Log("R8/R9/R10 PASS cross-stream rejection and own-stream claims/accounting")
			must(r.Acknowledge(ctx, "i", "v1", 1))
			var status string
			must(pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id='v2'`).Scan(&status))
			if status != "sent" {
				t.Fatal("R6 v1 ACK changed v2")
			}
			// Age just the intended retry clock; retain all message/stream identity values.
			exec(`UPDATE deliveries SET retry_clock_at=now()-interval '1 minute' WHERE message_id='v2'`)
			var v1Before string
			must(pool.QueryRow(ctx, `SELECT row_to_json(d)::text FROM deliveries d WHERE message_id='v1'`).Scan(&v1Before))
			result, err := r.RequeueAckTimedOut(ctx, 30*time.Second, 100)
			must(err)
			if result.Requeued != 1 || result.Expired != 0 {
				t.Fatalf("retry result %+v", result)
			}
			p, err = r.PrepareForDevice(ctx, "v2", "d")
			must(err)
			if p.Message.MessageID != "v2" || p.Message.Sequence != 1 || p.DeviceID != "d" || p.InstallationID != "i" {
				t.Fatal("R11 retry identity")
			}
			var v1After string
			must(pool.QueryRow(ctx, `SELECT row_to_json(d)::text FROM deliveries d WHERE message_id='v1'`).Scan(&v1After))
			if v1Before != v1After {
				t.Fatal("R11 changed other delivery")
			}
			must(r.AcknowledgeForDevice(ctx, "d", "i", "v2", 1))
			must(pool.QueryRow(ctx, `SELECT row_to_json(d)::text FROM deliveries d WHERE message_id='v1'`).Scan(&v1After))
			if v1Before != v1After {
				t.Fatal("R7 v2 ACK changed v1")
			}
			_, err = r.Prepare(ctx, "v1")
			terminal(err)
			_, err = r.PrepareForDevice(ctx, "v2", "d")
			terminal(err)
			ok, err = r.ClaimDeviceWrite(ctx, "d", "i", "v2", 1, 0)
			must(err)
			if ok {
				t.Fatal("terminal claim")
			}
			t.Log("R6/R7/R11/R12 PASS ACK isolation, retry identity, terminal protection")
			message("ttl", "i", time.Second)
			time.Sleep(1100 * time.Millisecond)
			_, err = r.PrepareForDevice(ctx, "ttl", "d")
			terminal(err)
			must(pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id='ttl'`).Scan(&status))
			if status != "expired" {
				t.Fatal("R13 expiry")
			}
			installation("control")
			device("control-d")
			must(r.BindInstallationToDevice(ctx, "control", "control-d"))
			message("control-m", "control", time.Hour)
			p, err = r.PrepareForDevice(ctx, "control-m", "control-d")
			must(err)
			if p.Message.Sequence != 1 {
				t.Fatal("R14 control")
			}
			t.Log("R13/R14/R16 PASS expiry, v2-only control, complete migration chain")
		})
	}
}

// The F2.6 experiment source is historical evidence, retained byte-for-byte.
func TestF26HistoricalSourceIntegrity(t *testing.T) {
	b, err := os.ReadFile("testdata/f26_sequence_collision_pre_fix.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != "f2914aed187e1d66487b2eea743e443d811d6b595c5bf02e6da7d79a3a345497" {
		t.Fatal("historical F2.6 source changed")
	}
}
