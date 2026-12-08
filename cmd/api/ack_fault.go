// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"log"
	"sync"

	"pushservice/internal/devicegateway"
)

// dropFirstDeviceAckEvents is an explicitly targeted M2 reliability-test
// decorator. It simulates loss of the first matching DEVICE_ACK while keeping
// the WebSocket session healthy.
//
// It is disabled unless all target fields are configured.
type dropFirstDeviceAckEvents struct {
	next devicegateway.DeviceDeliveryEvents

	gatewayID      string
	targetGateway  string
	installationID string
	messageID      string

	mu      sync.Mutex
	dropped bool
}

func newDropFirstDeviceAckEvents(
	next devicegateway.DeviceDeliveryEvents,
	gatewayID string,
	targetGateway string,
	installationID string,
	messageID string,
) devicegateway.DeviceDeliveryEvents {
	if next == nil ||
		gatewayID == "" ||
		targetGateway == "" ||
		installationID == "" ||
		messageID == "" ||
		gatewayID != targetGateway {
		return next
	}

	log.Printf(
		"M2_ACK_FAULT_ARMED gateway_id=%q installation_id=%q message_id=%q",
		gatewayID,
		installationID,
		messageID,
	)

	return &dropFirstDeviceAckEvents{
		next:           next,
		gatewayID:      gatewayID,
		targetGateway:  targetGateway,
		installationID: installationID,
		messageID:      messageID,
	}
}

func (d *dropFirstDeviceAckEvents) AcknowledgeForDevice(
	ctx context.Context,
	deviceID string,
	installationID string,
	messageID string,
	sequence uint64,
) error {
	d.mu.Lock()

	if !d.dropped &&
		installationID == d.installationID &&
		messageID == d.messageID {
		d.dropped = true
		d.mu.Unlock()

		log.Printf(
			"M2_ACK_FAULT_DROP gateway_id=%q device_id=%q installation_id=%q message_id=%q sequence=%d",
			d.gatewayID,
			deviceID,
			installationID,
			messageID,
			sequence,
		)
		return nil
	}

	d.mu.Unlock()

	return d.next.AcknowledgeForDevice(
		ctx,
		deviceID,
		installationID,
		messageID,
		sequence,
	)
}
