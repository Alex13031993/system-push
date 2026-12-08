// SPDX-License-Identifier: AGPL-3.0-only

package deviceauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/memory"
)

func TestChallengeSignatureAndReplayProtection(t *testing.T) {
	ctx := context.Background()
	repository, installation, privateKey := testInstallation(t)
	authenticator := New(repository, time.Minute)
	challenge, err := authenticator.Issue(ctx, installation.ID)
	if err != nil {
		t.Fatal(err)
	}
	signature := sign(t, privateKey, challenge.Nonce)
	if err := authenticator.Verify(ctx, installation.ID, challenge.Nonce, signature); err != nil {
		t.Fatalf("verify valid signature: %v", err)
	}
	if err := authenticator.Verify(ctx, installation.ID, challenge.Nonce, signature); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("replay should fail with invalid challenge, got %v", err)
	}
}

func TestInvalidSignatureConsumesChallenge(t *testing.T) {
	ctx := context.Background()
	repository, installation, privateKey := testInstallation(t)
	authenticator := New(repository, time.Minute)
	challenge, err := authenticator.Issue(ctx, installation.ID)
	if err != nil {
		t.Fatal(err)
	}
	invalidSignature := sign(t, privateKey, []byte("different nonce"))
	if err := authenticator.Verify(ctx, installation.ID, challenge.Nonce, invalidSignature); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected invalid signature, got %v", err)
	}
	validSignature := sign(t, privateKey, challenge.Nonce)
	if err := authenticator.Verify(ctx, installation.ID, challenge.Nonce, validSignature); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("consumed challenge should not be reusable, got %v", err)
	}
}

func TestExpiredChallenge(t *testing.T) {
	ctx := context.Background()
	repository, installation, privateKey := testInstallation(t)
	now := time.Date(2026, 8, 28, 3, 0, 0, 0, time.UTC)
	authenticator := New(repository, time.Minute)
	authenticator.now = func() time.Time { return now }
	challenge, err := authenticator.Issue(ctx, installation.ID)
	if err != nil {
		t.Fatal(err)
	}
	authenticator.now = func() time.Time { return now.Add(time.Minute) }
	if err := authenticator.Verify(ctx, installation.ID, challenge.Nonce, sign(t, privateKey, challenge.Nonce)); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("expected expired challenge, got %v", err)
	}
}

func testInstallation(t *testing.T) (*memory.Repository, core.Installation, *ecdsa.PrivateKey) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	installation := core.Installation{
		ID: "installation-1", ProjectID: "project-1", ApplicationID: "com.example",
		PublicKey: base64.StdEncoding.EncodeToString(publicKey), Status: "active",
		CreatedAt: time.Now().UTC(),
	}
	repository := memory.NewRepository()
	if err := repository.CreateInstallation(context.Background(), installation); err != nil {
		t.Fatal(err)
	}
	return repository, installation, privateKey
}

func sign(t *testing.T, privateKey *ecdsa.PrivateKey, challenge []byte) []byte {
	t.Helper()
	digest := sha256.Sum256(challenge)
	signature, err := ecdsa.SignASN1(rand.Reader, privateKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signature
}
