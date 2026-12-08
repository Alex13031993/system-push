// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"errors"
	"log"
	"sync"

	"pushservice/internal/delivery"
)

var (
	ErrDeviceOffline = errors.New("device offline")
	ErrBackpressure  = errors.New("device session backpressure")
	ErrStaleSession  = errors.New("stale device session")
)

type PushMessage = delivery.Message

type session struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	send   chan serverFrame
}

type Registry struct {
	mu       sync.RWMutex
	sessions map[string]*session
}

func NewRegistry() *Registry {
	return &Registry{sessions: make(map[string]*session)}
}

func (r *Registry) register(installationID string, current *session) func() {
	return r.registerSession(installationID, current, false)
}

func (r *Registry) registerDevice(deviceID string, current *session) func() {
	return r.registerSession(deviceID, current, true)
}

func (r *Registry) registerSession(identityID string, current *session, logReplacement bool) func() {
	r.mu.Lock()
	previous := r.sessions[identityID]
	r.sessions[identityID] = current
	r.mu.Unlock()
	if previous != nil {
		if logReplacement {
			log.Printf("protocol_v2_session_replaced device_id=%q previous_session_id=%q replacement_session_id=%q",
				identityID, previous.id, current.id)
		}
		previous.cancel()
	}
	return func() {
		r.mu.Lock()
		if r.sessions[identityID] == current {
			delete(r.sessions, identityID)
		}
		r.mu.Unlock()
	}
}

func (r *Registry) Deliver(ctx context.Context, installationID string, message delivery.Message) error {
	return r.deliver(ctx, installationID, "", message)
}

func (r *Registry) DeliverSession(
	ctx context.Context, identityID, sessionID string, message delivery.Message,
) error {
	return r.deliver(ctx, identityID, sessionID, message)
}

func (r *Registry) deliver(ctx context.Context, identityID, sessionID string, message delivery.Message) error {
	r.mu.RLock()
	current := r.sessions[identityID]
	r.mu.RUnlock()
	if current == nil {
		return ErrDeviceOffline
	}
	if sessionID != "" && current.id != sessionID {
		return ErrStaleSession
	}
	frame := serverFrame{PushMessage: &message}
	select {
	case current.send <- frame:
		return nil
	case <-current.ctx.Done():
		return ErrDeviceOffline
	case <-ctx.Done():
		return ctx.Err()
	default:
		return ErrBackpressure
	}
}

func (r *Registry) Connected(installationID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessions[installationID] != nil
}
