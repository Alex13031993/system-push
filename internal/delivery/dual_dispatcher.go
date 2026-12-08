// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"encoding/json"
	"fmt"
)

type Route struct {
	Status           string
	BoundDeviceID    string
	DeliveryDeviceID string
}

type DualStore interface {
	Store
	Route(context.Context, string) (Route, error)
	PrepareForDevice(context.Context, string, string) (Prepared, error)
	MarkDeviceAttempt(context.Context, string, string, uint64) error
}

type Presence interface {
	Connected(string) bool
}

type DualDispatcher struct {
	store          DualStore
	v1Sender       Sender
	devicePresence Presence
	deviceSender   Sender
}

func NewDualDispatcher(store DualStore, v1Sender Sender, devicePresence Presence, deviceSender Sender) *DualDispatcher {
	return &DualDispatcher{
		store: store, v1Sender: v1Sender,
		devicePresence: devicePresence, deviceSender: deviceSender,
	}
}

func (d *DualDispatcher) Handle(ctx context.Context, payload []byte) error {
	messageID, err := queuedMessageID(payload)
	if err != nil {
		return err
	}
	route, err := d.store.Route(ctx, messageID)
	if err != nil {
		return fmt.Errorf("resolve delivery route: %w", err)
	}

	deviceID := route.DeliveryDeviceID
	if deviceID == "" && route.Status == "queued" && route.BoundDeviceID != "" &&
		d.devicePresence.Connected(route.BoundDeviceID) {
		deviceID = route.BoundDeviceID
	}
	if deviceID != "" {
		prepared, err := d.store.PrepareForDevice(ctx, messageID, deviceID)
		if err != nil {
			return fmt.Errorf("prepare device delivery: %w", err)
		}
		if err := d.deviceSender.Deliver(ctx, deviceID, prepared.Message); err != nil {
			return fmt.Errorf("send device delivery: %w", err)
		}
		if err := d.store.MarkDeviceAttempt(
			ctx, messageID, deviceID, prepared.Message.Sequence,
		); err != nil {
			return fmt.Errorf("record device delivery attempt: %w", err)
		}
		return nil
	}

	prepared, err := d.store.Prepare(ctx, messageID)
	if err != nil {
		return fmt.Errorf("prepare v1 delivery: %w", err)
	}
	if err := d.v1Sender.Deliver(ctx, prepared.InstallationID, prepared.Message); err != nil {
		return fmt.Errorf("send v1 delivery: %w", err)
	}
	return nil
}

func queuedMessageID(payload []byte) (string, error) {
	event, err := parseQueuedEvent(payload)
	return event.MessageID, err
}

type queuedEvent struct {
	MessageID     string `json:"message_id"`
	RetryOutboxID int64  `json:"retry_outbox_id"`
}

func parseQueuedEvent(payload []byte) (queuedEvent, error) {
	var event queuedEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return queuedEvent{}, fmt.Errorf("%w: decode message.queued event: %v", ErrInvalidEvent, err)
	}
	if event.MessageID == "" || event.RetryOutboxID < 0 {
		return queuedEvent{}, fmt.Errorf("%w: invalid message.queued event identity", ErrInvalidEvent)
	}
	return event, nil
}
