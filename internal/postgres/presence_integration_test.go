// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/presence"
)

func TestDevicePresenceLeaseTakeoverAndExpiry(t *testing.T) {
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

	now := time.Now().UTC()
	deviceID := "presence-device-" + now.Format("20060102150405.000000000")
	if err := repository.CreateDevice(ctx, core.Device{
		ID: deviceID, PublicKey: integrationPublicKey(t), Status: "active",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	first, err := repository.Acquire(ctx, deviceID, "gateway-a", "session-a", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.GatewayID != "gateway-a" || !withinMicrosecond(first.LeaseExpiresAt, now.Add(time.Minute)) {
		t.Fatalf("unexpected first presence %#v", first)
	}
	second, err := repository.Acquire(ctx, deviceID, "gateway-b", "session-b", now.Add(time.Second), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second.GatewayID != "gateway-b" || second.SessionID != "session-b" {
		t.Fatalf("takeover failed %#v", second)
	}
	if _, err := repository.Renew(ctx, deviceID, "gateway-a", "session-a", now.Add(2*time.Second), time.Minute); !errors.Is(err, presence.ErrLeaseLost) {
		t.Fatalf("stale owner renewed lease: %v", err)
	}
	if err := repository.Release(ctx, deviceID, "gateway-a", "session-a"); !errors.Is(err, presence.ErrLeaseLost) {
		t.Fatalf("stale owner released new lease: %v", err)
	}

	renewed, err := repository.Renew(ctx, deviceID, "gateway-b", "session-b", now.Add(3*time.Second), 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !withinMicrosecond(renewed.LeaseExpiresAt, now.Add(2*time.Minute+3*time.Second)) {
		t.Fatalf("unexpected renewed expiry %s", renewed.LeaseExpiresAt)
	}
	active, err := repository.Active(ctx, deviceID, now.Add(time.Minute))
	if err != nil || active.GatewayID != "gateway-b" {
		t.Fatalf("unexpected active presence %#v err=%v", active, err)
	}
	if _, err := repository.Active(ctx, deviceID, renewed.LeaseExpiresAt); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expired presence remained active: %v", err)
	}
	if _, err := repository.Renew(ctx, deviceID, "gateway-b", "session-b", renewed.LeaseExpiresAt, time.Minute); !errors.Is(err, presence.ErrLeaseLost) {
		t.Fatalf("expired owner renewed lease: %v", err)
	}

	third, err := repository.Acquire(ctx, deviceID, "gateway-a", "session-c", renewed.LeaseExpiresAt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if third.SessionID != "session-c" {
		t.Fatalf("unexpected post-expiry owner %#v", third)
	}
	if err := repository.Release(ctx, deviceID, "gateway-a", "session-c"); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Active(ctx, deviceID, renewed.LeaseExpiresAt); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("released presence remained active: %v", err)
	}
}

func withinMicrosecond(left, right time.Time) bool {
	difference := left.Sub(right)
	return difference >= -time.Microsecond && difference <= time.Microsecond
}
