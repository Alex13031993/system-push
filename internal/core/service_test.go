// SPDX-License-Identifier: AGPL-3.0-only

package core_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"testing"

	"pushservice/internal/core"
	"pushservice/internal/memory"
)

type failingRepository struct{ *memory.Repository }

func (r failingRepository) CreateMessageIdempotently(context.Context, string, string, core.Message) (core.Message, bool, error) {
	return core.Message{}, false, errors.New("storage unavailable")
}

func TestSendIsIdempotentWithinProject(t *testing.T) {
	service := core.NewService(memory.NewRepository())
	installation, err := service.RegisterInstallation(context.Background(), core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: testPublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}

	request := validSend(installation.ID)
	first, duplicate, err := service.Send(context.Background(), request, "request-1")
	if err != nil || duplicate {
		t.Fatalf("first send: duplicate=%v err=%v", duplicate, err)
	}
	second, duplicate, err := service.Send(context.Background(), request, "request-1")
	if err != nil || !duplicate {
		t.Fatalf("second send: duplicate=%v err=%v", duplicate, err)
	}
	if first.ID != second.ID {
		t.Fatalf("idempotent send created different messages: %s != %s", first.ID, second.ID)
	}
}

func TestSendValidatesTTL(t *testing.T) {
	service := core.NewService(memory.NewRepository())
	request := validSend("missing")
	request.TTLSeconds = core.MaxTTLSeconds + 1
	_, _, err := service.Send(context.Background(), request, "request-1")
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("expected invalid argument, got %v", err)
	}
}

func TestRegisterInstallationRejectsInvalidPublicKey(t *testing.T) {
	service := core.NewService(memory.NewRepository())
	_, err := service.RegisterInstallation(context.Background(), core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: "not-a-p256-key",
	})
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("expected invalid argument, got %v", err)
	}
}

func TestSendDoesNotCrossProjectBoundary(t *testing.T) {
	service := core.NewService(memory.NewRepository())
	installation, err := service.RegisterInstallation(context.Background(), core.RegisterInstallation{
		ProjectID: "project-2", ApplicationID: "com.example", PublicKey: testPublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := validSend(installation.ID)
	_, _, err = service.Send(context.Background(), request, "request-1")
	if !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected not found across project boundary, got %v", err)
	}
}

func TestSendDoesNotAcceptWhenStorageFails(t *testing.T) {
	repository := memory.NewRepository()
	service := core.NewService(failingRepository{Repository: repository})
	installation, err := service.RegisterInstallation(context.Background(), core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: testPublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	message, _, err := service.Send(context.Background(), validSend(installation.ID), "request-1")
	if err == nil {
		t.Fatal("expected storage failure")
	}
	if message.Status == "accepted" {
		t.Fatal("message must not be accepted when durable storage fails")
	}
}

func validSend(installationID string) core.SendMessage {
	request := core.SendMessage{ProjectID: "project-1", TTLSeconds: 3600, Priority: "high"}
	request.Target.InstallationID = installationID
	request.Notification = core.Notification{Title: "Ready", Body: "Order 842", ChannelID: "orders"}
	request.Data = map[string]string{"order_id": "842"}
	return request
}

func testPublicKey() string {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}
