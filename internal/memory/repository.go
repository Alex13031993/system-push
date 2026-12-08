// SPDX-License-Identifier: AGPL-3.0-only

package memory

import (
	"context"
	"sync"
	"time"

	"pushservice/internal/core"
)

type Repository struct {
	mu            sync.RWMutex
	installations map[string]core.Installation
	devices       map[string]core.Device
	messages      map[string]core.Message
	idempotency   map[string]string
}

func NewRepository() *Repository {
	return &Repository{
		installations: make(map[string]core.Installation),
		devices:       make(map[string]core.Device),
		messages:      make(map[string]core.Message),
		idempotency:   make(map[string]string),
	}
}

func (r *Repository) CreateDevice(_ context.Context, device core.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.devices[device.ID]; exists {
		return core.ErrConflict
	}
	r.devices[device.ID] = device
	return nil
}

func (r *Repository) Device(_ context.Context, id string) (core.Device, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	device, ok := r.devices[id]
	if !ok {
		return core.Device{}, core.ErrNotFound
	}
	return device, nil
}

func (r *Repository) ActivateDevice(_ context.Context, id string, updatedAt time.Time) error {
	return r.transitionDevice(id, "active", updatedAt, map[string]bool{"pending": true, "active": true})
}

func (r *Repository) RevokeDevice(_ context.Context, id string, updatedAt time.Time) error {
	return r.transitionDevice(id, "revoked", updatedAt, map[string]bool{"pending": true, "active": true, "revoked": true})
}

func (r *Repository) transitionDevice(id, target string, updatedAt time.Time, allowed map[string]bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	device, ok := r.devices[id]
	if !ok {
		return core.ErrNotFound
	}
	if !allowed[device.Status] {
		return core.ErrInvalidState
	}
	device.Status = target
	device.UpdatedAt = updatedAt
	r.devices[id] = device
	return nil
}

func (r *Repository) BindInstallationToDevice(_ context.Context, installationID, deviceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	device, ok := r.devices[deviceID]
	if !ok {
		return core.ErrNotFound
	}
	if device.Status == "revoked" {
		return core.ErrInvalidState
	}
	installation, ok := r.installations[installationID]
	if !ok {
		return core.ErrNotFound
	}
	if installation.DeviceID != "" && installation.DeviceID != deviceID {
		return core.ErrConflict
	}
	installation.DeviceID = deviceID
	r.installations[installationID] = installation
	return nil
}

func (r *Repository) DeviceForInstallation(_ context.Context, installationID string) (core.Device, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	installation, ok := r.installations[installationID]
	if !ok || installation.DeviceID == "" {
		return core.Device{}, core.ErrNotFound
	}
	device, ok := r.devices[installation.DeviceID]
	if !ok {
		return core.Device{}, core.ErrNotFound
	}
	return device, nil
}

func (r *Repository) ListDeviceInstallations(_ context.Context, deviceID string) ([]core.Installation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.devices[deviceID]; !ok {
		return nil, core.ErrNotFound
	}
	installations := make([]core.Installation, 0)
	for _, installation := range r.installations {
		if installation.DeviceID == deviceID {
			installations = append(installations, installation)
		}
	}
	return installations, nil
}

func (r *Repository) CreateInstallation(_ context.Context, installation core.Installation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.installations[installation.ID] = installation
	return nil
}

func (r *Repository) Installation(_ context.Context, id string) (core.Installation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	installation, ok := r.installations[id]
	if !ok {
		return core.Installation{}, core.ErrNotFound
	}
	return installation, nil
}

func (r *Repository) CreateMessageIdempotently(_ context.Context, projectID, key string, message core.Message) (core.Message, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	compoundKey := projectID + "\x00" + key
	if id, ok := r.idempotency[compoundKey]; ok {
		return r.messages[id], true, nil
	}
	r.messages[message.ID] = message
	r.idempotency[compoundKey] = message.ID
	return message, false, nil
}

func (r *Repository) Message(_ context.Context, id string) (core.Message, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	message, ok := r.messages[id]
	if !ok {
		return core.Message{}, core.ErrNotFound
	}
	return message, nil
}
