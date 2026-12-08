// SPDX-License-Identifier: AGPL-3.0-only

package deviceauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/devicekey"
)

var (
	ErrChallengeInvalid = errors.New("challenge invalid or expired")
	ErrSignatureInvalid = errors.New("signature invalid")
)

type Challenge struct {
	Nonce     []byte
	ExpiresAt time.Time
}

type pendingChallenge struct {
	nonce     []byte
	expiresAt time.Time
}

type Authenticator struct {
	repository core.Repository
	ttl        time.Duration
	now        func() time.Time
	mu         sync.Mutex
	pending    map[string]pendingChallenge
}

func New(repository core.Repository, ttl time.Duration) *Authenticator {
	return &Authenticator{
		repository: repository, ttl: ttl, now: time.Now,
		pending: make(map[string]pendingChallenge),
	}
}

func (a *Authenticator) Issue(ctx context.Context, installationID string) (Challenge, error) {
	installation, err := a.repository.Installation(ctx, installationID)
	if err != nil {
		return Challenge{}, err
	}
	if installation.Status != "active" {
		return Challenge{}, core.ErrNotFound
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return Challenge{}, fmt.Errorf("generate challenge: %w", err)
	}
	expiresAt := a.now().Add(a.ttl)
	a.mu.Lock()
	a.pending[installationID] = pendingChallenge{nonce: nonce, expiresAt: expiresAt}
	a.mu.Unlock()
	return Challenge{Nonce: nonce, ExpiresAt: expiresAt}, nil
}

func (a *Authenticator) Verify(ctx context.Context, installationID string, nonce, signature []byte) error {
	challenge, ok := a.consume(installationID)
	if !ok || !a.now().Before(challenge.expiresAt) || subtle.ConstantTimeCompare(challenge.nonce, nonce) != 1 {
		return ErrChallengeInvalid
	}
	installation, err := a.repository.Installation(ctx, installationID)
	if err != nil {
		return err
	}
	publicKey, err := devicekey.ParsePublicKey(installation.PublicKey)
	if err != nil {
		return ErrSignatureInvalid
	}
	if !devicekey.Verify(publicKey, nonce, signature) {
		return ErrSignatureInvalid
	}
	return nil
}

func (a *Authenticator) consume(installationID string) (pendingChallenge, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	challenge, ok := a.pending[installationID]
	delete(a.pending, installationID)
	return challenge, ok
}
