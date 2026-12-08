// SPDX-License-Identifier: AGPL-3.0-only

package admincli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/deviceauth"
	"pushservice/internal/memory"
)

func TestRegisterActivateProducesAuthenticatableDevice(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	service := core.NewDeviceService(repository)
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "public-key.txt")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(der)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var registered bytes.Buffer
	if err := Run(ctx, []string{"register", "--public-key-file", keyPath}, &registered, service); err != nil {
		t.Fatal(err)
	}
	var registration output
	if err := json.Unmarshal(registered.Bytes(), &registration); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(registration.DeviceID, "dev_") || registration.Status != "pending" || len(registration.PublicKeySHA256) != 64 {
		t.Fatalf("unexpected registration %#v", registration)
	}
	if _, err := deviceauth.NewDeviceAuthenticator(repository, time.Minute).Issue(ctx, registration.DeviceID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("pending device authenticated: %v", err)
	}

	var activated bytes.Buffer
	if err := Run(ctx, []string{"activate", "--device-id", registration.DeviceID}, &activated, service); err != nil {
		t.Fatal(err)
	}
	authenticator := deviceauth.NewDeviceAuthenticator(repository, time.Minute)
	challenge, err := authenticator.Issue(ctx, registration.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(challenge.Nonce)
	signature, err := ecdsa.SignASN1(rand.Reader, privateKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := authenticator.Verify(ctx, registration.DeviceID, challenge.Nonce, signature); err != nil {
		t.Fatal(err)
	}
}

func TestBindInstallation(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	deviceService := core.NewDeviceService(repository)
	installationService := core.NewService(repository)

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := base64.StdEncoding.EncodeToString(der)

	device, err := deviceService.Register(ctx, core.RegisterDevice{PublicKey: publicKey})
	if err != nil {
		t.Fatal(err)
	}
	installation, err := installationService.RegisterInstallation(ctx, core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: publicKey,
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Run(ctx, []string{"bind", "--device-id", device.ID, "--installation-id", installation.ID}, &out, deviceService); err != nil {
		t.Fatal(err)
	}
	bound, err := repository.DeviceForInstallation(ctx, installation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bound.ID != device.ID {
		t.Fatalf("bound device=%q want=%q", bound.ID, device.ID)
	}
}

func TestRunRejectsInvalidAndOversizedInputs(t *testing.T) {
	service := core.NewDeviceService(memory.NewRepository())
	for name, content := range map[string]string{"invalid": "not-a-key", "oversized": strings.Repeat("A", core.MaxEncodedPublicKeyBytes+1)} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "key")
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := Run(context.Background(), []string{"register", "--public-key-file", path}, &bytes.Buffer{}, service); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	if err := Run(context.Background(), []string{"activate", "--device-id", strings.Repeat("x", core.MaxDeviceIDBytes+1)}, &bytes.Buffer{}, service); err == nil {
		t.Fatal("expected oversized device ID rejection")
	}
}
