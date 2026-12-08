// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"testing"

	"pushservice/internal/devicegateway"
)

type recordingDeviceAckEvents struct {
	calls []recordedDeviceAck
}

type recordedDeviceAck struct {
	deviceID       string
	installationID string
	messageID      string
	sequence       uint64
}

func (r *recordingDeviceAckEvents) AcknowledgeForDevice(
	_ context.Context,
	deviceID string,
	installationID string,
	messageID string,
	sequence uint64,
) error {
	r.calls = append(r.calls, recordedDeviceAck{
		deviceID:       deviceID,
		installationID: installationID,
		messageID:      messageID,
		sequence:       sequence,
	})
	return nil
}

func TestDropFirstDeviceAckEventsDropsExactlyFirstMatchingAck(t *testing.T) {
	next := &recordingDeviceAckEvents{}

	events := newDropFirstDeviceAckEvents(
		next,
		"gateway-01",
		"gateway-01",
		"ins-target",
		"msg-target",
	)

	ctx := context.Background()

	// Unrelated ACK must pass through.
	if err := events.AcknowledgeForDevice(
		ctx, "device-1", "ins-other", "msg-other", 7,
	); err != nil {
		t.Fatal(err)
	}

	// First exact target ACK is intentionally swallowed.
	if err := events.AcknowledgeForDevice(
		ctx, "device-1", "ins-target", "msg-target", 42,
	); err != nil {
		t.Fatal(err)
	}

	// Same logical delivery ACKed again after redelivery must pass through.
	if err := events.AcknowledgeForDevice(
		ctx, "device-1", "ins-target", "msg-target", 42,
	); err != nil {
		t.Fatal(err)
	}

	if len(next.calls) != 2 {
		t.Fatalf("downstream calls=%d want 2", len(next.calls))
	}

	if next.calls[0].messageID != "msg-other" {
		t.Fatalf("first downstream ACK=%#v want unrelated ACK", next.calls[0])
	}

	if next.calls[1].installationID != "ins-target" ||
		next.calls[1].messageID != "msg-target" ||
		next.calls[1].sequence != 42 {
		t.Fatalf("second downstream ACK=%#v want target retry ACK", next.calls[1])
	}
}

func TestDropFirstDeviceAckEventsDisabledUnlessFullyTargeted(t *testing.T) {
	next := &recordingDeviceAckEvents{}

	tests := []struct {
		name           string
		gatewayID      string
		targetGateway  string
		installationID string
		messageID      string
	}{
		{"no target gateway", "gateway-01", "", "ins", "msg"},
		{"wrong gateway", "gateway-02", "gateway-01", "ins", "msg"},
		{"no installation", "gateway-01", "gateway-01", "", "msg"},
		{"no message", "gateway-01", "gateway-01", "ins", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := newDropFirstDeviceAckEvents(
				next,
				tc.gatewayID,
				tc.targetGateway,
				tc.installationID,
				tc.messageID,
			)

			if got != devicegateway.DeviceDeliveryEvents(next) {
				t.Fatalf("fault decorator unexpectedly enabled")
			}
		})
	}
}
