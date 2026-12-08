// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"pushservice/internal/devicekey"
)

const MaxTTLSeconds = 28 * 24 * 60 * 60

var (
	ErrNotFound        = errors.New("not found")
	ErrInvalidArgument = errors.New("invalid argument")
	ErrConflict        = errors.New("conflict")
	ErrInvalidState    = errors.New("invalid state")
)

type Repository interface {
	CreateInstallation(context.Context, Installation) error
	Installation(context.Context, string) (Installation, error)
	CreateMessageIdempotently(context.Context, string, string, Message) (Message, bool, error)
	Message(context.Context, string) (Message, error)
}

type DeviceRepository interface {
	CreateDevice(context.Context, Device) error
	Device(context.Context, string) (Device, error)
	ActivateDevice(context.Context, string, time.Time) error
	RevokeDevice(context.Context, string, time.Time) error
	BindInstallationToDevice(context.Context, string, string) error
	DeviceForInstallation(context.Context, string) (Device, error)
	ListDeviceInstallations(context.Context, string) ([]Installation, error)
}

type Service struct {
	repository Repository
	now        func() time.Time
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository, now: time.Now}
}

func (s *Service) RegisterInstallation(ctx context.Context, request RegisterInstallation) (Installation, error) {
	if strings.TrimSpace(request.ProjectID) == "" || strings.TrimSpace(request.ApplicationID) == "" || strings.TrimSpace(request.PublicKey) == "" {
		return Installation{}, fmt.Errorf("%w: project_id, application_id and public_key are required", ErrInvalidArgument)
	}
	if _, err := devicekey.ParsePublicKey(request.PublicKey); err != nil {
		return Installation{}, fmt.Errorf("%w: public_key must be a Base64 X.509 ECDSA P-256 public key", ErrInvalidArgument)
	}
	installation := Installation{
		ID: newID("ins"), ProjectID: request.ProjectID, ApplicationID: request.ApplicationID,
		PublicKey: request.PublicKey, Status: "active", CreatedAt: s.now().UTC(),
	}
	if err := s.repository.CreateInstallation(ctx, installation); err != nil {
		return Installation{}, err
	}
	return installation, nil
}

func (s *Service) Send(ctx context.Context, request SendMessage, idempotencyKey string) (Message, bool, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return Message{}, false, fmt.Errorf("%w: Idempotency-Key header is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(request.ProjectID) == "" || strings.TrimSpace(request.Target.InstallationID) == "" {
		return Message{}, false, fmt.Errorf("%w: project_id and target.installation_id are required", ErrInvalidArgument)
	}
	if request.TTLSeconds < 1 || request.TTLSeconds > MaxTTLSeconds {
		return Message{}, false, fmt.Errorf("%w: ttl_seconds must be between 1 and %d", ErrInvalidArgument, MaxTTLSeconds)
	}
	if request.Priority != "normal" && request.Priority != "high" {
		return Message{}, false, fmt.Errorf("%w: priority must be normal or high", ErrInvalidArgument)
	}
	installation, err := s.repository.Installation(ctx, request.Target.InstallationID)
	if err != nil {
		return Message{}, false, err
	}
	if installation.ProjectID != request.ProjectID || installation.Status != "active" {
		return Message{}, false, ErrNotFound
	}

	now := s.now().UTC()
	message := Message{
		ID: newID("msg"), ProjectID: request.ProjectID, InstallationID: request.Target.InstallationID,
		Notification: request.Notification, Data: request.Data, TTLSeconds: request.TTLSeconds,
		Priority: request.Priority, CollapseKey: request.CollapseKey, Status: "accepted",
		CreatedAt: now, ExpiresAt: now.Add(time.Duration(request.TTLSeconds) * time.Second),
	}
	return s.repository.CreateMessageIdempotently(ctx, request.ProjectID, idempotencyKey, message)
}

func (s *Service) Message(ctx context.Context, id string) (Message, error) {
	return s.repository.Message(ctx, id)
}

func newID(prefix string) string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(value[:])
}
