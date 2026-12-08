// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/presence"
)

var (
	ErrNoActiveGateway   = errors.New("no active gateway")
	ErrAwaitingDeviceACK = errors.New("awaiting device acknowledgement")
)

type SessionSender interface {
	DeliverSession(context.Context, string, string, Message) error
}

type GatewayDelivery struct {
	MessageID     string
	DeviceID      string
	SessionID     string
	RetryOutboxID int64
}

type GatewayForwarder interface {
	Forward(context.Context, string, GatewayDelivery) error
}

type DistributedDispatcher struct {
	gatewayID    string
	store        DualStore
	presence     presence.Store
	v1Sender     Sender
	deviceSender SessionSender
	forwarder    GatewayForwarder
	now          func() time.Time
}

func NewDistributedDispatcher(
	gatewayID string,
	store DualStore,
	presenceStore presence.Store,
	v1Sender Sender,
	deviceSender SessionSender,
	forwarder GatewayForwarder,
) *DistributedDispatcher {
	return &DistributedDispatcher{
		gatewayID: gatewayID, store: store, presence: presenceStore,
		v1Sender: v1Sender, deviceSender: deviceSender, forwarder: forwarder,
		now: time.Now,
	}
}

func (d *DistributedDispatcher) Handle(ctx context.Context, payload []byte) error {
	event, err := parseQueuedEvent(payload)
	if err != nil {
		return err
	}
	messageID := event.MessageID
	route, err := d.store.Route(ctx, messageID)
	if err != nil {
		return fmt.Errorf("resolve distributed delivery route: %w", err)
	}
	if route.Status != "queued" && route.Status != "sent" {
		return ErrTerminal
	}

	deviceID := route.DeliveryDeviceID
	if deviceID == "" && route.Status == "queued" {
		deviceID = route.BoundDeviceID
	}
	if deviceID == "" {
		return d.deliverV1(ctx, messageID, event.RetryOutboxID)
	}

	owner, err := d.presence.Active(ctx, deviceID, d.now())
	if errors.Is(err, core.ErrNotFound) {
		return ErrNoActiveGateway
	}
	if err != nil {
		return fmt.Errorf("resolve active gateway: %w", err)
	}
	request := GatewayDelivery{MessageID: messageID, DeviceID: deviceID, SessionID: owner.SessionID, RetryOutboxID: event.RetryOutboxID}
	if owner.GatewayID == d.gatewayID {
		if err := d.DeliverRouted(ctx, request); err != nil {
			return err
		}
		return nil
	}
	if d.forwarder == nil {
		return ErrNoActiveGateway
	}
	if err := d.forwarder.Forward(ctx, owner.GatewayID, request); err != nil {
		return fmt.Errorf("forward to gateway %s: %w", owner.GatewayID, err)
	}
	return nil
}

func (d *DistributedDispatcher) DeliverRouted(ctx context.Context, request GatewayDelivery) error {
	owner, err := d.presence.Active(ctx, request.DeviceID, d.now())
	if errors.Is(err, core.ErrNotFound) {
		return ErrNoActiveGateway
	}
	if err != nil {
		return fmt.Errorf("validate routed gateway: %w", err)
	}
	if owner.GatewayID != d.gatewayID || owner.SessionID != request.SessionID {
		return presence.ErrLeaseLost
	}
	prepared, err := d.store.PrepareForDevice(ctx, request.MessageID, request.DeviceID)
	if err != nil {
		return fmt.Errorf("prepare routed device delivery: %w", err)
	}
	owner, err = d.presence.Active(ctx, request.DeviceID, d.now())
	if errors.Is(err, core.ErrNotFound) {
		return ErrNoActiveGateway
	}
	if err != nil {
		return fmt.Errorf("revalidate routed gateway: %w", err)
	}
	if owner.GatewayID != d.gatewayID || owner.SessionID != request.SessionID {
		return presence.ErrLeaseLost
	}
	prepared.Message.RetryOutboxID = request.RetryOutboxID
	if err := d.deviceSender.DeliverSession(
		ctx, request.DeviceID, request.SessionID, prepared.Message,
	); err != nil {
		return fmt.Errorf("send routed device delivery: %w", err)
	}
	return nil
}

func (d *DistributedDispatcher) deliverV1(ctx context.Context, messageID string, retryOutboxID int64) error {
	prepared, err := d.store.Prepare(ctx, messageID)
	if err != nil {
		return fmt.Errorf("prepare distributed v1 delivery: %w", err)
	}
	prepared.Message.InstallationID = prepared.InstallationID
	prepared.Message.RetryOutboxID = retryOutboxID
	if err := d.v1Sender.Deliver(ctx, prepared.InstallationID, prepared.Message); err != nil {
		return fmt.Errorf("send distributed v1 delivery: %w", err)
	}
	return nil
}
