// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"errors"
	"fmt"
)

var (
	ErrTerminal     = errors.New("delivery already terminal")
	ErrInvalidEvent = errors.New("invalid delivery event")
)

type Message struct {
	RetryOutboxID  int64             `json:"-"`
	MessageID      string            `json:"message_id"`
	Sequence       uint64            `json:"sequence"`
	InstallationID string            `json:"installation_id,omitempty"`
	ExpiresAtMS    int64             `json:"expires_at_ms"`
	Priority       string            `json:"priority,omitempty"`
	CollapseKey    string            `json:"collapse_key,omitempty"`
	Notification   map[string]any    `json:"notification,omitempty"`
	Data           map[string]string `json:"data,omitempty"`
}

type Prepared struct {
	InstallationID string
	DeviceID       string
	Message        Message
}

type Store interface {
	Prepare(context.Context, string) (Prepared, error)
}

type Sender interface {
	Deliver(context.Context, string, Message) error
}

type Dispatcher struct {
	store  Store
	sender Sender
}

func NewDispatcher(store Store, sender Sender) *Dispatcher {
	return &Dispatcher{store: store, sender: sender}
}

func (d *Dispatcher) Handle(ctx context.Context, payload []byte) error {
	messageID, err := queuedMessageID(payload)
	if err != nil {
		return err
	}
	prepared, err := d.store.Prepare(ctx, messageID)
	if err != nil {
		return fmt.Errorf("prepare delivery: %w", err)
	}
	if err := d.sender.Deliver(ctx, prepared.InstallationID, prepared.Message); err != nil {
		return fmt.Errorf("send delivery: %w", err)
	}
	return nil
}
