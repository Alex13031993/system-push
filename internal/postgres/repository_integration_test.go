// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/delivery"
)

func TestMessageDeliveryAndOutboxAreAtomic(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID := "integration-" + suffix
	installationID := "ins-" + suffix
	messageID := "msg-" + suffix
	if _, err := repository.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, projectID); err != nil {
		t.Fatal(err)
	}

	installation := core.Installation{
		ID: installationID, ProjectID: projectID, ApplicationID: "com.example",
		PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: time.Now().UTC(),
	}
	if err := repository.CreateInstallation(ctx, installation); err != nil {
		t.Fatal(err)
	}

	createdAt := time.Now().UTC()
	message := core.Message{
		ID: messageID, ProjectID: projectID, InstallationID: installationID,
		Notification: core.Notification{Title: "Ready", ChannelID: "orders"},
		Data:         map[string]string{"order_id": "842"}, TTLSeconds: 3600,
		Priority: "high", Status: "accepted", CreatedAt: createdAt,
		ExpiresAt: createdAt.Add(time.Hour),
	}
	stored, duplicate, err := repository.CreateMessageIdempotently(ctx, projectID, "request-1", message)
	if err != nil || duplicate || stored.ID != messageID {
		t.Fatalf("first create: stored=%#v duplicate=%v err=%v", stored, duplicate, err)
	}
	stored, duplicate, err = repository.CreateMessageIdempotently(ctx, projectID, "request-1", message)
	if err != nil || !duplicate || stored.ID != messageID {
		t.Fatalf("duplicate create: stored=%#v duplicate=%v err=%v", stored, duplicate, err)
	}

	var deliveries, events int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE message_id = $1`, messageID).Scan(&deliveries); err != nil {
		t.Fatal(err)
	}
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, messageID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if deliveries != 1 || events != 1 {
		t.Fatalf("expected one delivery and outbox event, got deliveries=%d events=%d", deliveries, events)
	}
	prepared, err := repository.Prepare(ctx, messageID)
	if err != nil {
		t.Fatal(err)
	}
	preparedAgain, err := repository.Prepare(ctx, messageID)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Message.Sequence != 1 || preparedAgain.Message.Sequence != prepared.Message.Sequence {
		t.Fatalf("sequence first=%d repeated=%d", prepared.Message.Sequence, preparedAgain.Message.Sequence)
	}
	if prepared.InstallationID != installationID || prepared.Message.MessageID != messageID {
		t.Fatalf("unexpected prepared delivery %#v", prepared)
	}
	if err := repository.Acknowledge(ctx, installationID, messageID, prepared.Message.Sequence); err != nil {
		t.Fatal(err)
	}
	if err := repository.Acknowledge(ctx, installationID, messageID, prepared.Message.Sequence); err != nil {
		t.Fatalf("idempotent acknowledgement failed: %v", err)
	}
	var deliveryStatus string
	var acknowledgedAt *time.Time
	if err := repository.pool.QueryRow(ctx, `
		SELECT status, acknowledged_at FROM deliveries WHERE message_id = $1`, messageID,
	).Scan(&deliveryStatus, &acknowledgedAt); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus != "acknowledged" || acknowledgedAt == nil {
		t.Fatalf("status=%s acknowledged_at=%v", deliveryStatus, acknowledgedAt)
	}
	if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, messageID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Prepare(ctx, messageID); !errors.Is(err, delivery.ErrTerminal) {
		t.Fatalf("expected acknowledged v1 delivery to remain terminal after TTL, got %v", err)
	}
	if err := repository.pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id = $1`, messageID).Scan(&deliveryStatus); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus != "acknowledged" {
		t.Fatalf("expired TTL overwrote acknowledged v1 delivery: %s", deliveryStatus)
	}

	expiredMessage := message
	expiredMessage.ID = "expired-" + suffix
	expiredMessage.CreatedAt = time.Now().Add(-2 * time.Hour).UTC()
	expiredMessage.ExpiresAt = time.Now().Add(-time.Hour).UTC()
	if _, _, err := repository.CreateMessageIdempotently(ctx, projectID, "expired-request", expiredMessage); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Prepare(ctx, expiredMessage.ID); !errors.Is(err, delivery.ErrTerminal) {
		t.Fatalf("expected terminal expired delivery, got %v", err)
	}
	if err := repository.pool.QueryRow(ctx, `
		SELECT status FROM deliveries WHERE message_id = $1`, expiredMessage.ID,
	).Scan(&deliveryStatus); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus != "expired" {
		t.Fatalf("expired delivery status=%s", deliveryStatus)
	}
}

func integrationPublicKey(t *testing.T) string {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func TestInstallationRetryWriteFence(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID, installationID, otherID, deviceID := "v1-project-"+suffix, "v1-installation-"+suffix, "v1-other-"+suffix, "v1-device-"+suffix
	now := time.Now().UTC()
	if _, err := repository.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, projectID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{installationID, otherID} {
		if err := repository.CreateInstallation(ctx, core.Installation{ID: id, ProjectID: projectID, ApplicationID: "com.example.v1", PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(name string) (string, uint64) {
		t.Helper()
		id := "v1-" + name + "-" + suffix
		message := core.Message{ID: id, ProjectID: projectID, InstallationID: installationID, Notification: core.Notification{Title: name}, TTLSeconds: 3600, Priority: "high", Status: "accepted", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if _, _, err := repository.CreateMessageIdempotently(ctx, projectID, id, message); err != nil {
			t.Fatal(err)
		}
		prepared, err := repository.Prepare(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return id, prepared.Message.Sequence
	}
	claim := func(id string, seq uint64, retryID int64) bool {
		t.Helper()
		ok, err := repository.ClaimInstallationWrite(ctx, installationID, id, seq, retryID)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	reserve := func(id string) int64 {
		t.Helper()
		if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '2 minutes' WHERE message_id = $1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
			t.Fatal(err)
		}
		var retryID int64
		if err := repository.pool.QueryRow(ctx, `SELECT current_retry_outbox_id FROM deliveries WHERE message_id = $1`, id).Scan(&retryID); err != nil {
			t.Fatal(err)
		}
		if retryID == 0 {
			t.Fatal("missing retry identity")
		}
		return retryID
	}
	read := func(id string) (string, int, *time.Time, time.Time) {
		t.Helper()
		var status string
		var count int
		var last *time.Time
		var clock time.Time
		if err := repository.pool.QueryRow(ctx, `SELECT status, attempt_count, last_attempt_at, retry_clock_at FROM deliveries WHERE message_id = $1`, id).Scan(&status, &count, &last, &clock); err != nil {
			t.Fatal(err)
		}
		return status, count, last, clock
	}
	id, seq := create("initial")
	if !claim(id, seq, 0) {
		t.Fatal("initial v1 claim rejected")
	}
	if ok, err := repository.ClaimInstallationWrite(ctx, otherID, id, seq, 0); err != nil || ok {
		t.Fatalf("wrong installation claim=%v err=%v", ok, err)
	}
	if claim(id, seq+1, 0) || claim("wrong-message", seq, 0) {
		t.Fatal("wrong sequence/message claimed")
	}
	if ok, err := repository.ClaimDeviceWrite(ctx, deviceID, installationID, id, seq, 0); err != nil || ok {
		t.Fatalf("v2 claimed v1: %v %v", ok, err)
	}
	if err := repository.MarkInstallationAttempt(ctx, installationID, id, seq); err != nil {
		t.Fatal(err)
	}
	if status, count, last, clock := read(id); status != "sent" || count != 1 || last == nil || !last.Equal(clock) {
		t.Fatalf("initial accounting: %s %d %v %v", status, count, last, clock)
	}
	if err := repository.MarkInstallationAttempt(ctx, otherID, id, seq); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("cross-installation accounting: %v", err)
	}
	if err := repository.CreateDevice(ctx, core.Device{ID: deviceID, PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(ctx, installationID, deviceID); err != nil {
		t.Fatal(err)
	}
	route, err := repository.Route(ctx, id)
	if err != nil || route.DeliveryDeviceID != "" || route.Status != "sent" {
		t.Fatalf("v1 stream changed after binding: %#v %v", route, err)
	}
	if ok, err := repository.ClaimDeviceWrite(ctx, deviceID, installationID, id, seq, 0); err != nil || ok {
		t.Fatalf("bound installation changed v1 delivery: %v %v", ok, err)
	}
	first, second := reserve(id), reserve(id)
	if first == second || claim(id, seq, first) {
		t.Fatal("superseded v1 retry accepted")
	}
	if !claim(id, seq, second) || claim(id, seq, second) {
		t.Fatal("v1 retry was not consumed once")
	}
	if status, count, _, _ := read(id); status != "sent" || count != 1 {
		t.Fatalf("claim counted write: %s %d", status, count)
	}
	third := reserve(id) // Models failed write or crash after consuming the identity.
	if third == second || claim(id, seq, second) {
		t.Fatal("consumed identity did not recover")
	}
	if !claim(id, seq, third) {
		t.Fatal("recovered retry rejected")
	}
	if err := repository.MarkInstallationAttempt(ctx, installationID, id, seq); err != nil {
		t.Fatal(err)
	}
	if status, count, last, clock := read(id); status != "sent" || count != 2 || last == nil || !last.Equal(clock) {
		t.Fatalf("retry accounting: %s %d %v %v", status, count, last, clock)
	}
	acked, ackSeq := create("acked")
	ackRetry := reserve(acked)
	if err := repository.Acknowledge(ctx, installationID, acked, ackSeq); err != nil {
		t.Fatal(err)
	}
	if claim(acked, ackSeq, ackRetry) {
		t.Fatal("ACKed retry claimed")
	}
	if status, _, _, _ := read(acked); status != "acknowledged" {
		t.Fatalf("ACKed status=%s", status)
	}
	expired, expSeq := create("expired")
	expRetry := reserve(expired)
	if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, expired); err != nil {
		t.Fatal(err)
	}
	if claim(expired, expSeq, expRetry) {
		t.Fatal("expired retry claimed")
	}
	if status, _, _, _ := read(expired); status != "expired" {
		t.Fatalf("expired status=%s", status)
	}
	for _, terminal := range []string{"acknowledged", "expired"} {
		terminalID, terminalSeq := create("after-claim-" + terminal)
		retryID := reserve(terminalID)
		if !claim(terminalID, terminalSeq, retryID) {
			t.Fatal("terminal-window claim rejected")
		}
		_, beforeCount, _, beforeClock := read(terminalID)
		if terminal == "acknowledged" {
			if err := repository.Acknowledge(ctx, installationID, terminalID, terminalSeq); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, terminalID); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.Prepare(ctx, terminalID); !errors.Is(err, delivery.ErrTerminal) {
				t.Fatalf("expire after claim: %v", err)
			}
		}
		if err := repository.MarkInstallationAttempt(ctx, installationID, terminalID, terminalSeq); err != nil {
			t.Fatal(err)
		}
		status, count, last, clock := read(terminalID)
		if status != terminal || count != beforeCount+1 || last == nil || !clock.Equal(beforeClock) {
			t.Fatalf("terminal accounting: %s %d %v %v", status, count, last, clock)
		}
		if claim(terminalID, terminalSeq, retryID) {
			t.Fatal("terminal retry resurrected")
		}
	}
}

func TestDeviceLifecycleAndInstallationBinding(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID := "device-project-" + suffix
	if _, err := repository.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, projectID); err != nil {
		t.Fatal(err)
	}
	legacy := core.Installation{
		ID: "legacy-" + suffix, ProjectID: projectID, ApplicationID: "com.example.legacy",
		PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: time.Now().UTC(),
	}
	second := legacy
	second.ID = "second-" + suffix
	second.ApplicationID = "com.example.second"
	if err := repository.CreateInstallation(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateInstallation(ctx, second); err != nil {
		t.Fatal(err)
	}
	storedLegacy, err := repository.Installation(ctx, legacy.ID)
	if err != nil || storedLegacy.DeviceID != "" {
		t.Fatalf("legacy installation=%#v err=%v", storedLegacy, err)
	}

	now := time.Now().UTC()
	device := core.Device{
		ID: "dev-" + suffix, PublicKey: integrationPublicKey(t), Status: "pending",
		CreatedAt: now, UpdatedAt: now,
	}
	other := device
	other.ID = "other-dev-" + suffix
	if err := repository.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateDevice(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := repository.ActivateDevice(ctx, device.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(ctx, legacy.ID, device.ID); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(ctx, second.ID, device.ID); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(ctx, legacy.ID, other.ID); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("expected binding conflict, got %v", err)
	}
	installations, err := repository.ListDeviceInstallations(ctx, device.ID)
	if err != nil || len(installations) != 2 {
		t.Fatalf("device installations=%#v err=%v", installations, err)
	}
	boundDevice, err := repository.DeviceForInstallation(ctx, legacy.ID)
	if err != nil || boundDevice.ID != device.ID || boundDevice.Status != "active" {
		t.Fatalf("bound device=%#v err=%v", boundDevice, err)
	}
	if err := repository.RevokeDevice(ctx, other.ID, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	unbound := legacy
	unbound.ID = "unbound-" + suffix
	if err := repository.CreateInstallation(ctx, unbound); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(ctx, unbound.ID, other.ID); !errors.Is(err, core.ErrInvalidState) {
		t.Fatalf("expected revoked binding rejection, got %v", err)
	}
}

func TestDeviceDeliverySequenceAndAcknowledgement(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID := "device-delivery-project-" + suffix
	deviceID := "device-delivery-" + suffix
	if _, err := repository.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, projectID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := repository.CreateDevice(ctx, core.Device{
		ID: deviceID, PublicKey: integrationPublicKey(t), Status: "active",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	messageIDs := []string{"device-message-a-" + suffix, "device-message-b-" + suffix}
	installationIDs := []string{"device-installation-a-" + suffix, "device-installation-b-" + suffix}
	for index := range installationIDs {
		installation := core.Installation{
			ID: installationIDs[index], ProjectID: projectID,
			ApplicationID: "com.example.device", PublicKey: integrationPublicKey(t),
			DeviceID: deviceID, Status: "active", CreatedAt: now,
		}
		if err := repository.CreateInstallation(ctx, installation); err != nil {
			t.Fatal(err)
		}
		message := core.Message{
			ID: messageIDs[index], ProjectID: projectID, InstallationID: installation.ID,
			Notification: core.Notification{Title: "Device push"},
			Data:         map[string]string{"index": fmt.Sprint(index)}, TTLSeconds: 3600,
			Priority: "high", Status: "accepted", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		}
		if _, _, err := repository.CreateMessageIdempotently(ctx, projectID, "device-request-"+fmt.Sprint(index)+suffix, message); err != nil {
			t.Fatal(err)
		}
	}

	initialRoute, err := repository.Route(ctx, messageIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if initialRoute.Status != "queued" || initialRoute.BoundDeviceID != deviceID || initialRoute.DeliveryDeviceID != "" {
		t.Fatalf("unexpected initial device route %#v", initialRoute)
	}

	first, err := repository.PrepareForDevice(ctx, messageIDs[0], deviceID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := repository.PrepareForDevice(ctx, messageIDs[1], deviceID)
	if err != nil {
		t.Fatal(err)
	}
	firstAgain, err := repository.PrepareForDevice(ctx, messageIDs[0], deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Message.Sequence != 1 || second.Message.Sequence != 2 || firstAgain.Message.Sequence != 1 {
		t.Fatalf("device sequences first=%d second=%d retry=%d", first.Message.Sequence, second.Message.Sequence, firstAgain.Message.Sequence)
	}
	if first.Message.InstallationID != installationIDs[0] || second.Message.InstallationID != installationIDs[1] {
		t.Fatalf("installation routing first=%s second=%s", first.Message.InstallationID, second.Message.InstallationID)
	}
	selectedRoute, err := repository.Route(ctx, messageIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if selectedRoute.Status != "sent" || selectedRoute.DeliveryDeviceID != deviceID {
		t.Fatalf("unexpected selected device route %#v", selectedRoute)
	}
	if allowed, err := repository.ClaimInstallationWrite(ctx, installationIDs[0], messageIDs[0], 1, 0); err != nil || allowed {
		t.Fatalf("v1 claimed device-bound delivery: allowed=%v err=%v", allowed, err)
	}
	if err := repository.MarkInstallationAttempt(ctx, installationIDs[0], messageIDs[0], 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("v1 accounted device-bound delivery: %v", err)
	}
	if err := repository.Acknowledge(ctx, installationIDs[0], messageIDs[0], 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("v1 ACK accepted device-bound delivery: %v", err)
	}
	if err := repository.AcknowledgeForDevice(ctx, deviceID, installationIDs[0], messageIDs[0], 1); err != nil {
		t.Fatal(err)
	}
	// Route observed sent above; ACK commits before stale preparation locks the row.
	if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, messageIDs[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.PrepareForDevice(ctx, messageIDs[0], deviceID); !errors.Is(err, delivery.ErrTerminal) {
		t.Fatalf("expected stale acknowledged preparation to be terminal, got %v", err)
	}
	acknowledgedRoute, err := repository.Route(ctx, messageIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if acknowledgedRoute.Status != "acknowledged" {
		t.Fatalf("expired TTL overwrote acknowledged device delivery: %#v", acknowledgedRoute)
	}
	if err := repository.AcknowledgeForDevice(ctx, deviceID, installationIDs[1], messageIDs[0], 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected cross-installation ACK rejection, got %v", err)
	}
	if _, err := repository.PrepareForDevice(ctx, messageIDs[1], "wrong-device"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected cross-device prepare rejection, got %v", err)
	}

	expiredMessageID := "expired-device-message-" + suffix
	expired := core.Message{
		ID: expiredMessageID, ProjectID: projectID, InstallationID: installationIDs[1],
		Notification: core.Notification{Title: "Expired device push"}, TTLSeconds: 1,
		Priority: "normal", Status: "accepted", CreatedAt: now.Add(-2 * time.Hour),
		ExpiresAt: now.Add(-time.Hour),
	}
	if _, _, err := repository.CreateMessageIdempotently(ctx, projectID, "expired-device-request-"+suffix, expired); err != nil {
		t.Fatal(err)
	}
	var sequenceBefore, sequenceAfter int64
	if err := repository.pool.QueryRow(ctx, `SELECT next_sequence FROM devices WHERE id = $1`, deviceID).Scan(&sequenceBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.PrepareForDevice(ctx, expiredMessageID, deviceID); !errors.Is(err, delivery.ErrTerminal) {
		t.Fatalf("expected expired device delivery to be terminal, got %v", err)
	}
	if err := repository.pool.QueryRow(ctx, `SELECT next_sequence FROM devices WHERE id = $1`, deviceID).Scan(&sequenceAfter); err != nil {
		t.Fatal(err)
	}
	if sequenceAfter != sequenceBefore {
		t.Fatalf("expired queued delivery allocated sequence: before=%d after=%d", sequenceBefore, sequenceAfter)
	}
	if _, err := repository.PrepareForDevice(ctx, expiredMessageID, deviceID); !errors.Is(err, delivery.ErrTerminal) {
		t.Fatalf("expected duplicate expired preparation to remain terminal, got %v", err)
	}
	if err := repository.AcknowledgeForDevice(ctx, deviceID, installationIDs[1], expiredMessageID, uint64(sequenceBefore)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expired delivery accepted ACK: %v", err)
	}
	expiredRoute, err := repository.Route(ctx, expiredMessageID)
	if err != nil {
		t.Fatal(err)
	}
	if expiredRoute.Status != "expired" || expiredRoute.DeliveryDeviceID != "" {
		t.Fatalf("unexpected expired device route %#v", expiredRoute)
	}
}

func TestDeviceRetryWriteFence(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID, deviceID, installationID := "fence-project-"+suffix, "fence-device-"+suffix, "fence-installation-"+suffix
	now := time.Now().UTC()
	if _, err := repository.pool.Exec(ctx, `INSERT INTO projects (id) VALUES ($1)`, projectID); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateDevice(ctx, core.Device{ID: deviceID, PublicKey: integrationPublicKey(t), Status: "active", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateInstallation(ctx, core.Installation{ID: installationID, ProjectID: projectID, ApplicationID: "com.example.fence", PublicKey: integrationPublicKey(t), DeviceID: deviceID, Status: "active", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	createPrepared := func(name string) (string, uint64) {
		t.Helper()
		messageID := "fence-" + name + "-" + suffix
		message := core.Message{ID: messageID, ProjectID: projectID, InstallationID: installationID,
			Notification: core.Notification{Title: name}, TTLSeconds: 3600, Priority: "high",
			Status: "accepted", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if _, _, err := repository.CreateMessageIdempotently(ctx, projectID, messageID, message); err != nil {
			t.Fatal(err)
		}
		prepared, err := repository.PrepareForDevice(ctx, messageID, deviceID)
		if err != nil {
			t.Fatal(err)
		}
		return messageID, prepared.Message.Sequence
	}
	createSent := func(name string) (string, uint64) {
		t.Helper()
		messageID, sequence := createPrepared(name)
		allowed, err := repository.ClaimDeviceWrite(ctx, deviceID, installationID, messageID, sequence, 0)
		if err != nil || !allowed {
			t.Fatalf("initial write claim allowed=%v err=%v", allowed, err)
		}
		if err := repository.MarkDeviceAttempt(ctx, messageID, deviceID, sequence); err != nil {
			t.Fatal(err)
		}
		return messageID, sequence
	}
	reserve := func(messageID string) int64 {
		t.Helper()
		if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '2 minutes' WHERE message_id = $1`, messageID); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
			t.Fatal(err)
		}
		var payload []byte
		if err := repository.pool.QueryRow(ctx, `SELECT payload FROM outbox WHERE aggregate_id = $1 ORDER BY id DESC LIMIT 1`, messageID).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var event struct {
			RetryOutboxID int64 `json:"retry_outbox_id"`
		}
		if err := json.Unmarshal(payload, &event); err != nil || event.RetryOutboxID == 0 {
			t.Fatalf("retry event payload=%s err=%v", payload, err)
		}
		return event.RetryOutboxID
	}
	claim := func(messageID string, sequence uint64, retryID int64) bool {
		t.Helper()
		allowed, err := repository.ClaimDeviceWrite(ctx, deviceID, installationID, messageID, sequence, retryID)
		if err != nil {
			t.Fatal(err)
		}
		return allowed
	}
	count := func(messageID string) int {
		t.Helper()
		var attempts int
		if err := repository.pool.QueryRow(ctx, `SELECT attempt_count FROM deliveries WHERE message_id = $1`, messageID).Scan(&attempts); err != nil {
			t.Fatal(err)
		}
		return attempts
	}
	readClocks := func(messageID string) (*time.Time, time.Time) {
		t.Helper()
		var last *time.Time
		var clock time.Time
		if err := repository.pool.QueryRow(ctx, `SELECT last_attempt_at, retry_clock_at FROM deliveries WHERE message_id = $1`, messageID).Scan(&last, &clock); err != nil {
			t.Fatal(err)
		}
		return last, clock
	}

	neverID, neverSequence := createPrepared("never-written")
	if last, clock := readClocks(neverID); last != nil || clock.IsZero() || count(neverID) != 0 {
		t.Fatalf("prepared, unwritten delivery last=%v clock=%v attempts=%d", last, clock, count(neverID))
	}
	// Before the durable preparation clock reaches the deadline, no retry exists.
	if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '59 seconds' WHERE message_id = $1`, neverID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
		t.Fatal(err)
	}
	var neverEvents int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, neverID).Scan(&neverEvents); err != nil {
		t.Fatal(err)
	}
	if neverEvents != 1 {
		t.Fatalf("early retry events=%d want initial only", neverEvents)
	}
	firstUnwrittenRetry := reserve(neverID)
	if firstUnwrittenRetry == 0 || count(neverID) != 0 {
		t.Fatalf("unwritten first delivery was not reserved: retry=%d attempts=%d", firstUnwrittenRetry, count(neverID))
	}
	if last, _ := readClocks(neverID); last != nil {
		t.Fatalf("reservation falsely recorded physical write: %v", last)
	}
	if !claim(neverID, neverSequence, firstUnwrittenRetry) {
		t.Fatal("retry claim failed")
	}
	// Model a crash or failed write after identity consumption: no MarkDeviceAttempt.
	secondUnwrittenRetry := reserve(neverID)
	if secondUnwrittenRetry == firstUnwrittenRetry || claim(neverID, neverSequence, firstUnwrittenRetry) {
		t.Fatal("consumed retry did not recover with a fresh reservation")
	}
	if count(neverID) != 0 {
		t.Fatalf("failed/unwritten retry recorded %d attempts", count(neverID))
	}
	boundaryID, _ := createPrepared("deadline-boundary")
	if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '1 minute' WHERE message_id = $1`, boundaryID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
		t.Fatal(err)
	}
	var boundaryEvents int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, boundaryID).Scan(&boundaryEvents); err != nil {
		t.Fatal(err)
	}
	if boundaryEvents != 2 {
		t.Fatalf("retry at deadline events=%d want 2", boundaryEvents)
	}

	preRetryExpiredID, _ := createPrepared("expired-before-retry")
	if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, preRetryExpiredID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '2 minutes' WHERE message_id = $1`, preRetryExpiredID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
		t.Fatal(err)
	}
	var preRetryStatus string
	if err := repository.pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id = $1`, preRetryExpiredID).Scan(&preRetryStatus); err != nil {
		t.Fatal(err)
	}
	var preRetryEvents int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, preRetryExpiredID).Scan(&preRetryEvents); err != nil {
		t.Fatal(err)
	}
	if preRetryStatus != "expired" || preRetryEvents != 1 || count(preRetryExpiredID) != 0 {
		t.Fatalf("expired before retry status=%s events=%d attempts=%d", preRetryStatus, preRetryEvents, count(preRetryExpiredID))
	}

	messageID, sequence := createSent("superseded")
	first := reserve(messageID)
	second := reserve(messageID)
	if first == second || claim(messageID, sequence, first) {
		t.Fatalf("superseded retry %d was accepted after %d", first, second)
	}
	if !claim(messageID, sequence, second) || claim(messageID, sequence, second) {
		t.Fatal("current retry was not accepted exactly once")
	}
	if count(messageID) != 1 {
		t.Fatalf("claim incremented attempts: %d", count(messageID))
	}
	if err := repository.MarkDeviceAttempt(ctx, messageID, deviceID, sequence); err != nil {
		t.Fatal(err)
	}
	if count(messageID) != 2 {
		t.Fatalf("successful retry attempts=%d want 2", count(messageID))
	}
	if last, clock := readClocks(messageID); last == nil || !last.Equal(clock) {
		t.Fatalf("successful retry clocks last=%v retry=%v", last, clock)
	}
	if claim(messageID, sequence, second) {
		t.Fatal("consumed retry was accepted")
	}
	if _, err := repository.PrepareForDevice(ctx, messageID, deviceID); err != nil {
		t.Fatal(err)
	}

	ackedID, ackedSequence := createSent("acked")
	ackedRetry := reserve(ackedID)
	if err := repository.AcknowledgeForDevice(ctx, deviceID, installationID, ackedID, ackedSequence); err != nil {
		t.Fatal(err)
	}
	if claim(ackedID, ackedSequence, ackedRetry) {
		t.Fatal("ACKed retry was accepted")
	}
	if count(ackedID) != 1 {
		t.Fatalf("ACKed retry attempts=%d", count(ackedID))
	}

	expiredID, expiredSequence := createSent("expired")
	expiredRetry := reserve(expiredID)
	if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, expiredID); err != nil {
		t.Fatal(err)
	}
	if claim(expiredID, expiredSequence, expiredRetry) {
		t.Fatal("expired queued retry was accepted")
	}
	var status string
	if err := repository.pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id = $1`, expiredID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "expired" || count(expiredID) != 1 {
		t.Fatalf("expired retry status=%s attempts=%d", status, count(expiredID))
	}

	beforeID, beforeSequence := createSent("ack-before-reserve")
	if err := repository.AcknowledgeForDevice(ctx, deviceID, installationID, beforeID, beforeSequence); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.pool.Exec(ctx, `UPDATE deliveries SET retry_clock_at = now() - interval '2 minutes' WHERE message_id = $1`, beforeID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RequeueAckTimedOut(ctx, time.Minute, 100); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, beforeID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("ACKed delivery has %d outbox events, want initial only", events)
	}

	for _, terminal := range []string{"acknowledged", "expired"} {
		terminalID, terminalSequence := createSent("write-after-" + terminal)
		retryID := reserve(terminalID)
		if !claim(terminalID, terminalSequence, retryID) {
			t.Fatalf("%s retry claim failed", terminal)
		}
		_, clockBefore := readClocks(terminalID)
		if terminal == "acknowledged" {
			if err := repository.AcknowledgeForDevice(ctx, deviceID, installationID, terminalID, terminalSequence); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := repository.pool.Exec(ctx, `UPDATE messages SET expires_at = now() - interval '1 second' WHERE id = $1`, terminalID); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.PrepareForDevice(ctx, terminalID, deviceID); !errors.Is(err, delivery.ErrTerminal) {
				t.Fatalf("expected TTL expiry, got %v", err)
			}
		}
		// A successful socket write after the terminal transition is still a
		// physical write, and its accounting must not change logical status.
		if err := repository.MarkDeviceAttempt(ctx, terminalID, deviceID, terminalSequence); err != nil {
			t.Fatal(err)
		}
		var gotStatus string
		if err := repository.pool.QueryRow(ctx, `SELECT status FROM deliveries WHERE message_id = $1`, terminalID).Scan(&gotStatus); err != nil {
			t.Fatal(err)
		}
		last, clockAfter := readClocks(terminalID)
		if gotStatus != terminal || count(terminalID) != 2 || last == nil || !clockBefore.Equal(clockAfter) {
			t.Fatalf("terminal write status=%s attempts=%d last=%v clock before=%v after=%v", gotStatus, count(terminalID), last, clockBefore, clockAfter)
		}
		if claim(terminalID, terminalSequence, retryID) {
			t.Fatalf("%s terminal retry was reauthorized", terminal)
		}
	}
}

func TestMarkDeviceAttemptAfterFastAcknowledgement(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID := "fast-ack-project-" + suffix
	installationID := "fast-ack-installation-" + suffix
	deviceID := "fast-ack-device-" + suffix
	messageID := "fast-ack-message-" + suffix

	if _, err := repository.pool.Exec(
		ctx,
		`INSERT INTO projects (id) VALUES ($1)`,
		projectID,
	); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()

	installation := core.Installation{
		ID:            installationID,
		ProjectID:     projectID,
		ApplicationID: "com.example.fastack",
		PublicKey:     integrationPublicKey(t),
		Status:        "active",
		CreatedAt:     now,
	}
	if err := repository.CreateInstallation(
		ctx,
		installation,
	); err != nil {
		t.Fatal(err)
	}

	device := core.Device{
		ID:        deviceID,
		PublicKey: integrationPublicKey(t),
		Status:    "active",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := repository.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(
		ctx,
		installationID,
		deviceID,
	); err != nil {
		t.Fatal(err)
	}

	message := core.Message{
		ID:             messageID,
		ProjectID:      projectID,
		InstallationID: installationID,
		Notification: core.Notification{
			Title: "Fast ACK race",
		},
		TTLSeconds: 3600,
		Priority:   "high",
		Status:     "accepted",
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
	}

	if _, _, err := repository.CreateMessageIdempotently(
		ctx,
		projectID,
		"fast-ack-request-"+suffix,
		message,
	); err != nil {
		t.Fatal(err)
	}

	prepared, err := repository.PrepareForDevice(
		ctx,
		messageID,
		deviceID,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Model:
	// successful socket write -> immediate DEVICE_ACK ->
	// ACK commits before MarkDeviceAttempt executes.
	if err := repository.AcknowledgeForDevice(
		ctx,
		deviceID,
		installationID,
		messageID,
		prepared.Message.Sequence,
	); err != nil {
		t.Fatal(err)
	}

	if err := repository.MarkDeviceAttempt(
		ctx,
		messageID,
		deviceID,
		prepared.Message.Sequence,
	); err != nil {
		t.Fatalf(
			"MarkDeviceAttempt after fast ACK failed: %v",
			err,
		)
	}

	var (
		status         string
		attemptCount   int
		lastAttemptAt  *time.Time
		acknowledgedAt *time.Time
	)

	if err := repository.pool.QueryRow(ctx, `
		SELECT
			status,
			attempt_count,
			last_attempt_at,
			acknowledged_at
		FROM deliveries
		WHERE message_id = $1`,
		messageID,
	).Scan(
		&status,
		&attemptCount,
		&lastAttemptAt,
		&acknowledgedAt,
	); err != nil {
		t.Fatal(err)
	}

	if status != "acknowledged" {
		t.Fatalf("status=%q want acknowledged", status)
	}
	if attemptCount != 1 {
		t.Fatalf("attempt_count=%d want 1", attemptCount)
	}
	if lastAttemptAt == nil {
		t.Fatal("last_attempt_at was not recorded")
	}
	if acknowledgedAt == nil {
		t.Fatal("acknowledged_at is nil")
	}
}

func TestAckRetryReaper(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	projectID := "ack-retry-project-" + suffix
	installationID := "ack-retry-installation-" + suffix
	deviceID := "ack-retry-device-" + suffix

	if _, err := repository.pool.Exec(
		ctx,
		`INSERT INTO projects (id) VALUES ($1)`,
		projectID,
	); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()

	installation := core.Installation{
		ID:            installationID,
		ProjectID:     projectID,
		ApplicationID: "com.example.ackretry",
		PublicKey:     integrationPublicKey(t),
		Status:        "active",
		CreatedAt:     now,
	}
	if err := repository.CreateInstallation(ctx, installation); err != nil {
		t.Fatal(err)
	}

	device := core.Device{
		ID:        deviceID,
		PublicKey: integrationPublicKey(t),
		Status:    "active",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := repository.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	if err := repository.BindInstallationToDevice(
		ctx, installationID, deviceID,
	); err != nil {
		t.Fatal(err)
	}

	type fixture struct {
		name      string
		messageID string
		expiresAt time.Time
	}

	fixtures := []fixture{
		{
			name:      "overdue",
			messageID: "ack-retry-overdue-" + suffix,
			expiresAt: now.Add(time.Hour),
		},
		{
			name:      "not-due",
			messageID: "ack-retry-not-due-" + suffix,
			expiresAt: now.Add(time.Hour),
		},
		{
			name:      "acknowledged",
			messageID: "ack-retry-acknowledged-" + suffix,
			expiresAt: now.Add(time.Hour),
		},
		{
			name:      "expired",
			messageID: "ack-retry-expired-" + suffix,
			expiresAt: now.Add(-time.Minute),
		},
	}

	prepared := make(map[string]delivery.Prepared)

	for index, item := range fixtures {
		createdAt := now
		if item.name == "expired" {
			createdAt = now.Add(-2 * time.Hour)
		}

		message := core.Message{
			ID:             item.messageID,
			ProjectID:      projectID,
			InstallationID: installationID,
			Notification: core.Notification{
				Title: "ACK retry " + item.name,
			},
			Data: map[string]string{
				"case": item.name,
			},
			TTLSeconds: 3600,
			Priority:   "high",
			Status:     "accepted",
			CreatedAt:  createdAt,
			ExpiresAt:  item.expiresAt,
		}

		_, _, err := repository.CreateMessageIdempotently(
			ctx,
			projectID,
			fmt.Sprintf("ack-retry-%d-%s", index, suffix),
			message,
		)
		if err != nil {
			t.Fatal(err)
		}

		p, err := repository.PrepareForDevice(
			ctx, item.messageID, deviceID,
		)
		if err != nil {
			// Expired messages cannot normally reach sent through
			// PrepareForDevice, so construct that historical state below.
			if item.name != "expired" {
				t.Fatalf("%s prepare: %v", item.name, err)
			}
		} else {
			prepared[item.name] = p
		}
	}

	// The expired fixture represents a delivery that was successfully sent
	// while valid, then crossed its TTL before its ACK deadline was processed.
	//
	// PrepareForDevice correctly rejects an already-expired message, so set
	// this historical sent state explicitly for the reaper integration test.
	expiredSequence := uint64(9001)
	if _, err := repository.pool.Exec(ctx, `
		UPDATE deliveries
		SET device_id = $2,
		    sequence = $3,
		    status = 'sent',
		    sent_at = now() - interval '2 minutes',
		    last_attempt_at = now() - interval '2 minutes',
		    retry_clock_at = now() - interval '2 minutes',
		    attempt_count = 1,
		    updated_at = now()
		WHERE message_id = $1`,
		fixtures[3].messageID,
		deviceID,
		expiredSequence,
	); err != nil {
		t.Fatal(err)
	}

	// Mark all actual successful sends.
	for _, name := range []string{"overdue", "not-due", "acknowledged"} {
		p := prepared[name]
		if err := repository.MarkDeviceAttempt(
			ctx,
			p.Message.MessageID,
			deviceID,
			p.Message.Sequence,
		); err != nil {
			t.Fatalf("%s mark attempt: %v", name, err)
		}
	}

	// Force only overdue and acknowledged beyond the ACK deadline.
	for _, name := range []string{"overdue", "acknowledged"} {
		if _, err := repository.pool.Exec(ctx, `
			UPDATE deliveries
			SET retry_clock_at = now() - interval '2 minutes'
			WHERE message_id = $1`,
			prepared[name].Message.MessageID,
		); err != nil {
			t.Fatal(err)
		}
	}

	// ACKed deliveries must never be requeued even when their old attempt
	// timestamp is beyond the deadline.
	acked := prepared["acknowledged"]
	if err := repository.AcknowledgeForDevice(
		ctx,
		deviceID,
		installationID,
		acked.Message.MessageID,
		acked.Message.Sequence,
	); err != nil {
		t.Fatal(err)
	}

	// Count the initial message.queued events before the retry pass.
	initialEvents := make(map[string]int)
	for _, item := range fixtures {
		var count int
		if err := repository.pool.QueryRow(ctx, `
			SELECT count(*)
			FROM outbox
			WHERE aggregate_id = $1
			  AND event_type = 'message.queued'`,
			item.messageID,
		).Scan(&count); err != nil {
			t.Fatal(err)
		}
		initialEvents[item.name] = count
	}

	const ackTimeout = 30 * time.Second

	result, err := repository.RequeueAckTimedOut(
		ctx, ackTimeout, 100,
	)
	if err != nil {
		t.Fatal(err)
	}

	// RequeueAckTimedOut is intentionally a global worker pass.
	// A shared integration DB may contain unrelated overdue deliveries.
	// Correctness for this test is therefore asserted below using this
	// fixture's own delivery state and per-message outbox-event deltas.
	if result.Requeued < 1 || result.Expired < 1 {
		t.Fatalf(
			"first reaper result=%#v want at least our requeue and expiry",
			result,
		)
	}

	// Overdue delivery gets exactly one new outbox event, while its
	// transport identity and successful-attempt count remain unchanged.
	overdue := prepared["overdue"]

	var (
		status       string
		sequence     uint64
		attemptCount int
	)
	if err := repository.pool.QueryRow(ctx, `
		SELECT status, sequence, attempt_count
		FROM deliveries
		WHERE message_id = $1`,
		overdue.Message.MessageID,
	).Scan(&status, &sequence, &attemptCount); err != nil {
		t.Fatal(err)
	}

	if status != "sent" {
		t.Fatalf("overdue status=%q want sent", status)
	}
	if sequence != overdue.Message.Sequence {
		t.Fatalf(
			"overdue sequence changed from %d to %d",
			overdue.Message.Sequence,
			sequence,
		)
	}
	if attemptCount != 1 {
		t.Fatalf(
			"overdue attempt_count=%d want=1 before actual retry send",
			attemptCount,
		)
	}

	var overdueEvents int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM outbox
		WHERE aggregate_id = $1
		  AND event_type = 'message.queued'`,
		overdue.Message.MessageID,
	).Scan(&overdueEvents); err != nil {
		t.Fatal(err)
	}
	if overdueEvents != initialEvents["overdue"]+1 {
		t.Fatalf(
			"overdue events=%d initial=%d want exactly one retry event",
			overdueEvents,
			initialEvents["overdue"],
		)
	}

	// Immediate second pass must see the reservation timestamp and produce
	// no second retry event.
	secondResult, err := repository.RequeueAckTimedOut(
		ctx, ackTimeout, 100,
	)
	if err != nil {
		t.Fatal(err)
	}
	// Aggregate counters can include unrelated rows in the shared DB.
	// The message-specific outbox count below proves that this fixture
	// did not receive another retry event.
	_ = secondResult

	var overdueEventsAfterSecond int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM outbox
		WHERE aggregate_id = $1
		  AND event_type = 'message.queued'`,
		overdue.Message.MessageID,
	).Scan(&overdueEventsAfterSecond); err != nil {
		t.Fatal(err)
	}
	if overdueEventsAfterSecond != overdueEvents {
		t.Fatalf(
			"retry storm: events changed from %d to %d",
			overdueEvents,
			overdueEventsAfterSecond,
		)
	}

	// Not-due and acknowledged deliveries receive no retry events.
	for _, name := range []string{"not-due", "acknowledged"} {
		item := prepared[name]

		var count int
		if err := repository.pool.QueryRow(ctx, `
			SELECT count(*)
			FROM outbox
			WHERE aggregate_id = $1
			  AND event_type = 'message.queued'`,
			item.Message.MessageID,
		).Scan(&count); err != nil {
			t.Fatal(err)
		}

		if count != initialEvents[name] {
			t.Fatalf(
				"%s events=%d initial=%d want unchanged",
				name,
				count,
				initialEvents[name],
			)
		}
	}

	// Expired sent delivery becomes terminal and gets no retry event.
	var expiredStatus string
	if err := repository.pool.QueryRow(ctx, `
		SELECT status
		FROM deliveries
		WHERE message_id = $1`,
		fixtures[3].messageID,
	).Scan(&expiredStatus); err != nil {
		t.Fatal(err)
	}
	if expiredStatus != "expired" {
		t.Fatalf(
			"expired status=%q want expired",
			expiredStatus,
		)
	}
	if err := repository.AcknowledgeForDevice(
		ctx, deviceID, installationID, fixtures[3].messageID, expiredSequence,
	); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expired sent delivery accepted ACK: %v", err)
	}
	if err := repository.pool.QueryRow(ctx, `
		SELECT status FROM deliveries WHERE message_id = $1`, fixtures[3].messageID,
	).Scan(&expiredStatus); err != nil {
		t.Fatal(err)
	}
	if expiredStatus != "expired" {
		t.Fatalf("ACK changed expired sent delivery to %q", expiredStatus)
	}

	var expiredEvents int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM outbox
		WHERE aggregate_id = $1
		  AND event_type = 'message.queued'`,
		fixtures[3].messageID,
	).Scan(&expiredEvents); err != nil {
		t.Fatal(err)
	}
	if expiredEvents != initialEvents["expired"] {
		t.Fatalf(
			"expired events=%d initial=%d want unchanged",
			expiredEvents,
			initialEvents["expired"],
		)
	}

	// Finally force the overdue delivery beyond the deadline again and race
	// two independent reaper calls. FOR UPDATE SKIP LOCKED plus reservation
	// must create exactly one additional retry event.
	if _, err := repository.pool.Exec(ctx, `
		UPDATE deliveries
		SET retry_clock_at = now() - interval '2 minutes'
		WHERE message_id = $1`,
		overdue.Message.MessageID,
	); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	type concurrentResult struct {
		result AckRetryResult
		err    error
	}
	results := make(chan concurrentResult, 2)

	for i := 0; i < 2; i++ {
		go func() {
			<-start
			r, err := repository.RequeueAckTimedOut(
				ctx, ackTimeout, 100,
			)
			results <- concurrentResult{result: r, err: err}
		}()
	}
	close(start)

	for i := 0; i < 2; i++ {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
	}

	var finalEvents int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM outbox
		WHERE aggregate_id = $1
		  AND event_type = 'message.queued'`,
		overdue.Message.MessageID,
	).Scan(&finalEvents); err != nil {
		t.Fatal(err)
	}

	if finalEvents != overdueEvents+1 {
		t.Fatalf(
			"concurrent retry events=%d before=%d want +1",
			finalEvents,
			overdueEvents,
		)
	}
}

func TestOutboxClaimAndMarkPublished(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repository, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()

	aggregateID := "claim-test-" + time.Now().UTC().Format("20060102150405.000000000")
	var eventID int64
	if err := repository.pool.QueryRow(ctx, `
		INSERT INTO outbox (aggregate_type, aggregate_id, event_type, payload)
		VALUES ('message', $1, 'message.queued', '{}') RETURNING id`, aggregateID,
	).Scan(&eventID); err != nil {
		t.Fatal(err)
	}

	events, err := repository.Claim(ctx, "integration-worker", 10000, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.ID == eventID {
			found = true
			if event.AttemptCount != 1 {
				t.Fatalf("attempt count=%d, want 1", event.AttemptCount)
			}
			if err := repository.MarkPublished(ctx, event.ID, "integration-worker"); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := repository.RetryAt(ctx, event.ID, "integration-worker", time.Now().UTC(), "released by integration test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatalf("event %d was not claimed", eventID)
	}

	var publishedAt *time.Time
	if err := repository.pool.QueryRow(ctx, `SELECT published_at FROM outbox WHERE id = $1`, eventID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("event was not marked published")
	}
}
