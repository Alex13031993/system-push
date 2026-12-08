// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"pushservice/internal/devicekey"
)

const (
	MaxDeviceIDBytes         = 128
	MaxEncodedPublicKeyBytes = 1024
)

type RegisterDevice struct {
	PublicKey string `json:"public_key"`
}

type DeviceService struct {
	repository DeviceRepository
	now        func() time.Time
}

func NewDeviceService(repository DeviceRepository) *DeviceService {
	return &DeviceService{repository: repository, now: time.Now}
}

func (s *DeviceService) Register(ctx context.Context, request RegisterDevice) (Device, error) {
	if strings.TrimSpace(request.PublicKey) == "" {
		return Device{}, fmt.Errorf("%w: public_key is required", ErrInvalidArgument)
	}
	if len(request.PublicKey) > MaxEncodedPublicKeyBytes {
		return Device{}, fmt.Errorf("%w: public_key exceeds %d bytes", ErrInvalidArgument, MaxEncodedPublicKeyBytes)
	}
	if _, err := devicekey.ParsePublicKey(request.PublicKey); err != nil {
		return Device{}, fmt.Errorf("%w: public_key must be a Base64 X.509 ECDSA P-256 public key", ErrInvalidArgument)
	}
	now := s.now().UTC()
	device := Device{
		ID: newID("dev"), PublicKey: request.PublicKey, Status: "pending",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repository.CreateDevice(ctx, device); err != nil {
		return Device{}, err
	}
	return device, nil
}

func (s *DeviceService) Activate(ctx context.Context, deviceID string) error {
	if err := validateDeviceID(deviceID); err != nil {
		return err
	}
	return s.repository.ActivateDevice(ctx, deviceID, s.now().UTC())
}

func (s *DeviceService) Revoke(ctx context.Context, deviceID string) error {
	if err := validateDeviceID(deviceID); err != nil {
		return err
	}
	return s.repository.RevokeDevice(ctx, deviceID, s.now().UTC())
}

func (s *DeviceService) BindInstallation(ctx context.Context, deviceID, installationID string) error {
	if err := validateDeviceID(deviceID); err != nil {
		return err
	}
	if strings.TrimSpace(installationID) == "" {
		return fmt.Errorf("%w: device_id and installation_id are required", ErrInvalidArgument)
	}
	return s.repository.BindInstallationToDevice(ctx, installationID, deviceID)
}

func validateDeviceID(deviceID string) error {
	if strings.TrimSpace(deviceID) == "" {
		return fmt.Errorf("%w: device_id is required", ErrInvalidArgument)
	}
	if len(deviceID) > MaxDeviceIDBytes {
		return fmt.Errorf("%w: device_id exceeds %d bytes", ErrInvalidArgument, MaxDeviceIDBytes)
	}
	return nil
}
