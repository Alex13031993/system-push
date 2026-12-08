// SPDX-License-Identifier: AGPL-3.0-only

package deviceauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/memory"
)

func TestDeviceChallengeSignatureReplayAndRevocation(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	device := core.Device{
		ID: "device-1", PublicKey: base64.StdEncoding.EncodeToString(encoded),
		Status: "active", CreatedAt: now, UpdatedAt: now,
	}
	if err := repository.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	authenticator := NewDeviceAuthenticator(repository, time.Minute)
	challenge, err := authenticator.Issue(ctx, device.ID)
	if err != nil {
		t.Fatal(err)
	}
	signature := sign(t, privateKey, challenge.Nonce)
	if err := authenticator.Verify(ctx, device.ID, challenge.Nonce, signature); err != nil {
		t.Fatal(err)
	}
	if err := authenticator.Verify(ctx, device.ID, challenge.Nonce, signature); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("expected replay rejection, got %v", err)
	}
	if err := repository.RevokeDevice(ctx, device.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := authenticator.Issue(ctx, device.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected revoked device rejection, got %v", err)
	}
}

func TestDeviceChallengeExpiry(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	if err := repository.CreateDevice(ctx, core.Device{
		ID: "device-expiry", PublicKey: base64.StdEncoding.EncodeToString(encoded),
		Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	authenticator := NewDeviceAuthenticator(repository, time.Minute)
	authenticator.now = func() time.Time { return now }
	challenge, err := authenticator.Issue(ctx, "device-expiry")
	if err != nil {
		t.Fatal(err)
	}
	authenticator.now = func() time.Time { return now.Add(time.Minute) }
	if err := authenticator.Verify(ctx, "device-expiry", challenge.Nonce, sign(t, privateKey, challenge.Nonce)); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("expected expired challenge, got %v", err)
	}
}
