// SPDX-License-Identifier: AGPL-3.0-only

package deviceauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"sync"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/devicekey"
)

type DeviceStore interface {
	Device(context.Context, string) (core.Device, error)
}

type DeviceAuthenticator struct {
	repository DeviceStore
	ttl        time.Duration
	now        func() time.Time
	mu         sync.Mutex
	pending    map[string]pendingChallenge
}

func NewDeviceAuthenticator(repository DeviceStore, ttl time.Duration) *DeviceAuthenticator {
	return &DeviceAuthenticator{
		repository: repository, ttl: ttl, now: time.Now,
		pending: make(map[string]pendingChallenge),
	}
}

func (a *DeviceAuthenticator) Issue(ctx context.Context, deviceID string) (Challenge, error) {
	device, err := a.repository.Device(ctx, deviceID)
	if err != nil {
		return Challenge{}, err
	}
	if device.Status != "active" {
		return Challenge{}, core.ErrNotFound
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return Challenge{}, fmt.Errorf("generate device challenge: %w", err)
	}
	expiresAt := a.now().Add(a.ttl)
	a.mu.Lock()
	a.pending[deviceID] = pendingChallenge{nonce: nonce, expiresAt: expiresAt}
	a.mu.Unlock()
	return Challenge{Nonce: nonce, ExpiresAt: expiresAt}, nil
}

func (a *DeviceAuthenticator) Verify(ctx context.Context, deviceID string, nonce, signature []byte) error {
	challenge, ok := a.consume(deviceID)
	if !ok || !a.now().Before(challenge.expiresAt) || subtle.ConstantTimeCompare(challenge.nonce, nonce) != 1 {
		return ErrChallengeInvalid
	}
	device, err := a.repository.Device(ctx, deviceID)
	if err != nil || device.Status != "active" {
		return ErrSignatureInvalid
	}
	publicKey, err := devicekey.ParsePublicKey(device.PublicKey)
	if err != nil || !devicekey.Verify(publicKey, nonce, signature) {
		return ErrSignatureInvalid
	}
	return nil
}

func (a *DeviceAuthenticator) consume(deviceID string) (pendingChallenge, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	challenge, ok := a.pending[deviceID]
	delete(a.pending, deviceID)
	return challenge, ok
}
