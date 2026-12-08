<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](event-interface.en.md) | [Русский](event-interface.md)

# Event Interface

## Goal

Partner infrastructure should not have to reconstruct system state through polling.

The control plane publishes stable domain events.

## Minimum Events

```text
device.online
device.offline

message.queued
message.sent
message.acknowledged
message.expired
message.failed

device.enrolled
device.revoked
```

Once OTA is available:

```text
ota.assigned
ota.started
ota.progress
ota.completed
ota.failed
ota.rolled_back
```

## Delivery adapters

First level:

1. Webhooks.
2. NATS adapter.
3. Kafka adapter.

The adapter MUST map internal events to the same versioned domain-event contract.

## Event envelope

Recommended logical structure:

```json
{
  "event_id": "evt_...",
  "event_type": "message.acknowledged",
  "schema_version": 1,
  "occurred_at": "RFC3339",
  "organization_id": "org_...",
  "device_id": "dev_...",
  "correlation_id": "..."
}
```

The payload depends on `event_type`.

## Requirements

### REQ-INT-020 — Stable event identity
Each event MUST have a unique `event_id`.

### REQ-INT-021 — At-least-once awareness
The consumer MUST be able to safely deduplicate repeated event delivery.

### REQ-INT-022 — Ordering scope
The documentation MUST explicitly define the scope for which ordering is or is not guaranteed.

### REQ-INT-023 — Signed webhooks
Webhook delivery SHOULD support message signing and replay protection.

### REQ-INT-024 — Retry
A transient failure at the partner endpoint MUST result in bounded retry/backoff according to the documented policy.
