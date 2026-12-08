<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](event-interface.en.md) | [Русский](event-interface.md)

# Event Interface

## Цель

Партнёрская инфраструктура не должна polling'ом восстанавливать состояние системы.

Control plane публикует стабильные domain events.

## Минимальные события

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

После появления OTA:

```text
ota.assigned
ota.started
ota.progress
ota.completed
ota.failed
ota.rolled_back
```

## Delivery adapters

Первый уровень:

1. Webhooks.
2. NATS adapter.
3. Kafka adapter.

Adapter MUST преобразовывать внутренние события в один и тот же versioned domain-event contract.

## Event envelope

Рекомендуемая логическая структура:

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

Payload зависит от `event_type`.

## Требования

### REQ-INT-020 — Stable event identity
Каждое событие MUST иметь уникальный `event_id`.

### REQ-INT-021 — At-least-once awareness
Consumer MUST иметь возможность безопасно дедуплицировать повторную доставку события.

### REQ-INT-022 — Ordering scope
Документация MUST явно определять, для какого scope гарантируется или не гарантируется ordering.

### REQ-INT-023 — Signed webhooks
Webhook delivery SHOULD поддерживать подпись сообщения и replay protection.

### REQ-INT-024 — Retry
Временная ошибка endpoint партнёра MUST приводить к bounded retry/backoff согласно документированной политике.
