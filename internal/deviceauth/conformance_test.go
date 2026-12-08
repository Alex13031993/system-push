// SPDX-License-Identifier: AGPL-3.0-only

package deviceauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/devicekey"
	"pushservice/internal/memory"
)

type authFixture struct {
	ProtocolVersion int    `json:"protocol_version"`
	DeviceID        string `json:"device_id"`
	PublicKey       string `json:"public_key_base64"`
	PrivateKey      string `json:"private_key_pkcs8_base64"`
	Challenge       string `json:"challenge_base64"`
	Signature       string `json:"signature_base64"`
	WrongSignature  string `json:"wrong_key_signature_base64"`
}

func TestProtocolV2AuthenticationConformance(t *testing.T) {
	fixtureBytes, err := os.ReadFile("testdata/protocol-v2-auth.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture authFixture
	if err := json.Unmarshal(fixtureBytes, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.ProtocolVersion != 2 {
		t.Fatalf("protocol version %d", fixture.ProtocolVersion)
	}
	nonce := decodeFixture(t, fixture.Challenge)
	signature := decodeFixture(t, fixture.Signature)
	privateDER := decodeFixture(t, fixture.PrivateKey)
	parsed, err := x509.ParsePKCS8PrivateKey(privateDER)
	if err != nil {
		t.Fatal(err)
	}
	privateKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatal("fixture private key is not ECDSA")
	}
	publicKey, err := devicekey.ParsePublicKey(fixture.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if !publicKey.Equal(&privateKey.PublicKey) || !devicekey.Verify(publicKey, nonce, signature) {
		t.Fatal("fixture key/signature mismatch")
	}

	t.Run("valid_and_replay", func(t *testing.T) {
		auth := fixtureAuthenticator(t, fixture, nonce)
		if err := auth.Verify(context.Background(), fixture.DeviceID, nonce, signature); err != nil {
			t.Fatal(err)
		}
		if err := auth.Verify(context.Background(), fixture.DeviceID, nonce, signature); !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("replay: %v", err)
		}
	})
	t.Run("wrong_device_id", func(t *testing.T) {
		auth := fixtureAuthenticator(t, fixture, nonce)
		if err := auth.Verify(context.Background(), "dev_conformance_other", nonce, signature); !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("wrong ID: %v", err)
		}
	})
	t.Run("wrong_public_key_signature", func(t *testing.T) {
		auth := fixtureAuthenticator(t, fixture, nonce)
		wrongSignature := decodeFixture(t, fixture.WrongSignature)
		if err := auth.Verify(context.Background(), fixture.DeviceID, nonce, wrongSignature); !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("wrong signature: %v", err)
		}
	})
	t.Run("modified_challenge", func(t *testing.T) {
		auth := fixtureAuthenticator(t, fixture, nonce)
		modified := append(append([]byte{}, nonce...), 0)
		if err := auth.Verify(context.Background(), fixture.DeviceID, modified, signature); !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("modified challenge: %v", err)
		}
	})
	t.Run("malformed_signature", func(t *testing.T) {
		auth := fixtureAuthenticator(t, fixture, nonce)
		if err := auth.Verify(context.Background(), fixture.DeviceID, nonce, []byte{0, 1, 2}); !errors.Is(err, ErrSignatureInvalid) {
			t.Fatalf("malformed signature: %v", err)
		}
	})
}

func fixtureAuthenticator(t *testing.T, fixture authFixture, nonce []byte) *DeviceAuthenticator {
	t.Helper()
	repository := memory.NewRepository()
	now := time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC)
	if err := repository.CreateDevice(context.Background(), core.Device{ID: fixture.DeviceID, PublicKey: fixture.PublicKey, Status: "active", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	auth := NewDeviceAuthenticator(repository, time.Minute)
	auth.now = func() time.Time { return now }
	auth.pending[fixture.DeviceID] = pendingChallenge{nonce: append([]byte{}, nonce...), expiresAt: now.Add(time.Minute)}
	return auth
}

func decodeFixture(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
