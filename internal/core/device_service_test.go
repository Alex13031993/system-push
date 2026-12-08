// SPDX-License-Identifier: AGPL-3.0-only

package core_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"pushservice/internal/core"
	"pushservice/internal/memory"
)

func TestDeviceLifecycleAndBinding(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	deviceService := core.NewDeviceService(repository)
	installationService := core.NewService(repository)

	device, err := deviceService.Register(ctx, core.RegisterDevice{PublicKey: testPublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(device.ID, "dev_") || device.Status != "pending" {
		t.Fatalf("unexpected device %#v", device)
	}
	if err := deviceService.Activate(ctx, device.ID); err != nil {
		t.Fatal(err)
	}
	installation, err := installationService.RegisterInstallation(ctx, core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: testPublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := deviceService.BindInstallation(ctx, device.ID, installation.ID); err != nil {
		t.Fatal(err)
	}
	bound, err := repository.DeviceForInstallation(ctx, installation.ID)
	if err != nil || bound.ID != device.ID {
		t.Fatalf("bound device=%#v err=%v", bound, err)
	}
	if err := deviceService.Revoke(ctx, device.ID); err != nil {
		t.Fatal(err)
	}
	if err := deviceService.Activate(ctx, device.ID); !errors.Is(err, core.ErrInvalidState) {
		t.Fatalf("expected revoked device to stay revoked, got %v", err)
	}
}

func TestDeviceRegistrationRejectsInvalidKey(t *testing.T) {
	service := core.NewDeviceService(memory.NewRepository())
	_, err := service.Register(context.Background(), core.RegisterDevice{PublicKey: "invalid"})
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("expected invalid argument, got %v", err)
	}
}

func TestInstallationCannotMoveBetweenDevices(t *testing.T) {
	ctx := context.Background()
	repository := memory.NewRepository()
	deviceService := core.NewDeviceService(repository)
	installationService := core.NewService(repository)
	first, err := deviceService.Register(ctx, core.RegisterDevice{PublicKey: testPublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := deviceService.Register(ctx, core.RegisterDevice{PublicKey: testPublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	installation, err := installationService.RegisterInstallation(ctx, core.RegisterInstallation{
		ProjectID: "project-1", ApplicationID: "com.example", PublicKey: testPublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := deviceService.BindInstallation(ctx, first.ID, installation.ID); err != nil {
		t.Fatal(err)
	}
	if err := deviceService.BindInstallation(ctx, second.ID, installation.ID); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("expected binding conflict, got %v", err)
	}
}
