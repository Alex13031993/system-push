// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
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

// This characterization test must only run against a newly initialized F2.6 lab.
// A PASS that observes the expected constraint violation is evidence of a defect,
// not evidence that mixed v1/v2 delivery works.
func TestF26InstallationDeviceSequenceCollision(t *testing.T) {
	if os.Getenv("F26_PRE_FIX_CHARACTERIZATION") != "1" {
		t.Skip("historical pre-fix characterization requires explicit opt-in and schema 000001–000010")
	}
	root := os.Getenv("F26_LAB_ROOT")
	if root == "" {
		t.Skip("F26_LAB_ROOT is unset; a dedicated disposable cluster is required")
	}
	if filepath.Dir(root) != "/tmp" || !strings.HasPrefix(filepath.Base(root), "push-f26-") {
		t.Fatal("refusing a non-lab root")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("lab root must be a private directory, not a symlink")
	}
	marker, err := os.ReadFile(filepath.Join(root, ".f26-disposable"))
	if err != nil || string(marker) != filepath.Base(root)+"\n" {
		t.Fatal("missing disposable-lab marker")
	}
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal("invalid disposable database configuration")
	}
	if cfg.ConnConfig.Host != filepath.Join(root, "socket") || cfg.ConnConfig.Port != 6543 ||
		cfg.ConnConfig.Database != "push_f26_isolated" || cfg.ConnConfig.User != "push_f26_lab" ||
		cfg.ConnConfig.Password != "" || cfg.ConnConfig.TLSConfig != nil || len(cfg.ConnConfig.Fallbacks) != 0 {
		t.Fatal("refusing an endpoint outside the dedicated local Unix-socket lab")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	r, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var dataDir, database, user, listen, sockets, version string
	var serverAddress *string
	if err := r.pool.QueryRow(ctx, `SELECT current_setting('data_directory'), current_database(),
		current_user, current_setting('listen_addresses'), current_setting('unix_socket_directories'),
		inet_server_addr()::text, version()`).Scan(&dataDir, &database, &user, &listen, &sockets, &serverAddress, &version); err != nil {
		t.Fatal(err)
	}
	if dataDir != filepath.Join(root, "data") || database != "push_f26_isolated" || user != "push_f26_lab" ||
		listen != "" || sockets != filepath.Join(root, "socket") || serverAddress != nil {
		t.Fatal("server identity does not match the disposable Unix-only cluster")
	}
	t.Logf("ISOLATION data_directory=%s database=%s role=%s TCP=false version=%s", dataDir, database, user, version)
	for _, name := range []string{"deliveries_installation_sequence_idx", "deliveries_device_sequence_idx"} {
		var definition string
		if err := r.pool.QueryRow(ctx, `SELECT pg_get_indexdef($1::regclass)`, name).Scan(&definition); err != nil {
			t.Fatal(err)
		}
		if name == "deliveries_installation_sequence_idx" && strings.Contains(definition, "device_id") {
			t.Fatal("pre-fix characterization requires schema 000001–000010")
		}
		t.Logf("INDEX %s", definition)
	}

	newInstallation := func(t *testing.T, label string) string {
		t.Helper()
		project, installation := "f26-project-"+label, "f26-installation-"+label
		if _, err := r.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, project); err != nil {
			t.Fatal(err)
		}
		if err := r.CreateInstallation(ctx, core.Installation{ID: installation, ProjectID: project,
			ApplicationID: "com.example.f26." + label, PublicKey: integrationPublicKey(t),
			Status: "active", CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		return installation
	}
	newDevice := func(t *testing.T, label string) string {
		t.Helper()
		id := "f26-device-" + label
		now := time.Now().UTC()
		if err := r.CreateDevice(ctx, core.Device{ID: id, PublicKey: integrationPublicKey(t), Status: "pending",
			CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	newMessage := func(t *testing.T, label, installation string, ttl time.Duration) core.Message {
		t.Helper()
		var now time.Time
		if err := r.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			t.Fatal(err)
		}
		var project string
		if err := r.pool.QueryRow(ctx, `SELECT project_id FROM installations WHERE id=$1`, installation).Scan(&project); err != nil {
			t.Fatal(err)
		}
		m := core.Message{ID: "f26-message-" + label, ProjectID: project, InstallationID: installation,
			Notification: core.Notification{Title: label}, Data: map[string]string{"fixture": label},
			TTLSeconds: int(ttl / time.Second), Priority: "normal", Status: "accepted", CreatedAt: now, ExpiresAt: now.Add(ttl)}
		stored, duplicate, err := r.CreateMessageIdempotently(ctx, project, m.ID, m)
		if err != nil || duplicate || stored.ID != m.ID {
			t.Fatalf("fixture message creation: duplicate=%v err=%v", duplicate, err)
		}
		return m
	}
	deviceSequence := func(t *testing.T, device string) int64 {
		t.Helper()
		var next int64
		if err := r.pool.QueryRow(ctx, `SELECT next_sequence FROM devices WHERE id=$1`, device).Scan(&next); err != nil {
			t.Fatal(err)
		}
		return next
	}
	type snapshot struct {
		Status       string
		Sequence     *int64
		Device       *string
		Installation string
		Attempts     int
	}
	readDelivery := func(t *testing.T, message string) snapshot {
		t.Helper()
		var v snapshot
		if err := r.pool.QueryRow(ctx, `SELECT status, sequence, device_id, installation_id, attempt_count
			FROM deliveries WHERE message_id=$1`, message).Scan(&v.Status, &v.Sequence, &v.Device, &v.Installation, &v.Attempts); err != nil {
			t.Fatal(err)
		}
		return v
	}
	assertQueued := func(t *testing.T, message string) {
		t.Helper()
		v := readDelivery(t, message)
		if v.Status != "queued" || v.Sequence != nil || v.Device != nil {
			t.Fatalf("A9 rollback state: status=%s sequence_null=%v device_null=%v", v.Status, v.Sequence == nil, v.Device == nil)
		}
		t.Log("A9 PASS M2 status=queued sequence=NULL device_id=NULL")
	}

	t.Run("v1_history_then_v2", func(t *testing.T) {
		installation := newInstallation(t, "collision")
		m1 := newMessage(t, "v1", installation, time.Hour)
		prepared, err := r.Prepare(ctx, m1.ID)
		if err != nil || prepared.Message.Sequence != 1 {
			t.Fatalf("A1/A2 v1 preparation: sequence=%d err=%v", prepared.Message.Sequence, err)
		}
		beforeM1 := readDelivery(t, m1.ID)
		var beforeM1Record string
		if err := r.pool.QueryRow(ctx, `SELECT row_to_json(d)::text || row_to_json(m)::text FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.id=$1`, m1.ID).Scan(&beforeM1Record); err != nil {
			t.Fatal(err)
		}
		if beforeM1.Installation != installation || beforeM1.Sequence == nil || *beforeM1.Sequence != 1 || beforeM1.Device != nil || beforeM1.Status != "sent" {
			t.Fatal("A2 unexpected persisted v1 state")
		}
		t.Log("A1/A2 PASS M1 status=sent sequence=1 device_id=NULL")
		device := newDevice(t, "collision")
		if err := r.BindInstallationToDevice(ctx, installation, device); err != nil {
			t.Fatal(err)
		}
		bound, err := r.Installation(ctx, installation)
		if err != nil || bound.DeviceID != device {
			t.Fatal("A3 binding verification failed")
		}
		if err := r.ActivateDevice(ctx, device, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		t.Log("A3 PASS repository binding and activation succeeded")
		next := deviceSequence(t, device)
		if next != 1 {
			t.Fatalf("A4 initial device next_sequence=%d", next)
		}
		t.Logf("A4 PASS device.next_sequence before=%d", next)
		m2 := newMessage(t, "v2-collision", installation, 30*time.Second)
		route, err := r.Route(ctx, m2.ID)
		if err != nil || route.Status != "queued" || route.BoundDeviceID != device || route.DeliveryDeviceID != "" {
			t.Fatalf("A5 route=%+v err=%v", route, err)
		}
		t.Logf("A5 PASS Route status=%s bound_device=%s delivery_device=%q", route.Status, route.BoundDeviceID, route.DeliveryDeviceID)
		var installationNext int64
		if err := r.pool.QueryRow(ctx, `SELECT next_sequence FROM installations WHERE id=$1`, installation).Scan(&installationNext); err != nil {
			t.Fatal(err)
		}
		if installationNext != 2 {
			t.Fatalf("installation next_sequence=%d after v1", installationNext)
		}
		t.Logf("COUNTERS before v2: installation.next_sequence=%d device.next_sequence=%d TTL_seconds=%d", installationNext, next, m2.TTLSeconds)
		collision := false
		firstErrored := false
		for attempt := 1; attempt <= 2; attempt++ {
			result, err := r.PrepareForDevice(ctx, m2.ID, device)
			if attempt == 1 {
				firstErrored = err != nil
			} else if (err != nil) != firstErrored {
				t.Fatalf("A10 outcome changed on repeat: %v", err)
			}
			if err == nil {
				if attempt == 1 {
					t.Logf("A6 SUCCESS sequence=%d; F2 NOT REPRODUCED", result.Message.Sequence)
				} else if result.Message.Sequence != 1 {
					t.Fatal("A10 successful retry changed sequence")
				}
				continue
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("A7 not a PostgreSQL error: %v", err)
			}
			t.Logf("A6/A7 attempt=%d SQLSTATE=%s ConstraintName=%s", attempt, pgErr.Code, pgErr.ConstraintName)
			if pgErr.Code != "23505" || pgErr.ConstraintName != "deliveries_installation_sequence_idx" {
				t.Fatalf("A7 unexpected error: SQLSTATE=%s constraint=%s", pgErr.Code, pgErr.ConstraintName)
			}
			collision = true
			if after := deviceSequence(t, device); after != next {
				t.Fatalf("A8 device counter changed from %d to %d", next, after)
			}
			t.Logf("A8 PASS attempt=%d device.next_sequence after=%d", attempt, deviceSequence(t, device))
			assertQueued(t, m2.ID)
		}
		t.Log("A10 PASS repeated PrepareForDevice completed with the observed outcome")
		afterM1 := readDelivery(t, m1.ID)
		var afterM1Record string
		if err := r.pool.QueryRow(ctx, `SELECT row_to_json(d)::text || row_to_json(m)::text FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.id=$1`, m1.ID).Scan(&afterM1Record); err != nil {
			t.Fatal(err)
		}
		if beforeM1Record != afterM1Record {
			t.Fatal("A11 full message/delivery row snapshot changed")
		}
		if afterM1.Status != beforeM1.Status || afterM1.Sequence == nil || *afterM1.Sequence != *beforeM1.Sequence ||
			afterM1.Device != nil || afterM1.Installation != beforeM1.Installation || afterM1.Attempts != beforeM1.Attempts {
			t.Fatal("A11 v1 delivery was changed")
		}
		t.Log("A11 PASS M1 remains sent sequence=1 device_id=NULL attempts=0")
		if !collision {
			t.Log("A7/A8/A9 conflict-only assertions NOT APPLICABLE; no runtime collision observed")
			return
		}
		t.Log("F2 REPRODUCED; awaiting real fixture TTL for A12 (no UPDATE of counters, sequence or expiry)")
		for {
			var expired bool
			if err := r.pool.QueryRow(ctx, `SELECT clock_timestamp() >= expires_at FROM messages WHERE id=$1`, m2.ID).Scan(&expired); err != nil {
				t.Fatal(err)
			}
			if expired {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(200 * time.Millisecond):
			}
		}
		if _, err := r.PrepareForDevice(ctx, m2.ID, device); !errors.Is(err, delivery.ErrTerminal) {
			t.Fatalf("A12 after actual TTL: %v", err)
		}
		v := readDelivery(t, m2.ID)
		if v.Status != "expired" || v.Sequence != nil || v.Device != nil || deviceSequence(t, device) != next {
			t.Fatal("A12 unexpected persisted terminal state/counter")
		}
		t.Log("A12 PASS ErrTerminal; M2 status=expired sequence=NULL device_id=NULL; device.next_sequence=1")
	})
	t.Run("v2_without_v1_history_control", func(t *testing.T) {
		installation := newInstallation(t, "control")
		device := newDevice(t, "control")
		if err := r.BindInstallationToDevice(ctx, installation, device); err != nil {
			t.Fatal(err)
		}
		if err := r.ActivateDevice(ctx, device, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		m := newMessage(t, "v2-control", installation, time.Hour)
		result, err := r.PrepareForDevice(ctx, m.ID, device)
		if err != nil || result.Message.Sequence != 1 || result.DeviceID != device {
			t.Fatalf("CONTROL preparation: %+v err=%v", result, err)
		}
		v := readDelivery(t, m.ID)
		if v.Status != "sent" || v.Sequence == nil || *v.Sequence != 1 || v.Device == nil || *v.Device != device || deviceSequence(t, device) != 2 {
			t.Fatal("CONTROL persisted state mismatch")
		}
		t.Log("CONTROL PASS fresh installation/device: sequence=1 status=sent device.next_sequence=2")
	})
}
