<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](northbound-api.en.md) | [Русский](northbound-api.md)

# Northbound API

## Реализованный baseline — 2026-12-04

Актуальные REST routes/DTO: [Northbound v4](../northbound-v4.md),
[OpenAPI 3.1](../openapi/northbound-v4.json), [Go Backend SDK](../../sdk/backend/api.go).
Приведённые ниже предпочтения gRPC и логические `/v1/devices/*` — архитектурное
направление, не реализованный endpoint catalogue. Не использовать их как Quick Start.
Штатный интеграционный пример — [HTTPS reference backend](../../cmd/reference-backend/main.go).
202 acceptance не означает Device ACK или App ACK; серверный App ACK не заявлен.
Стабилизационная упаковка не меняет API и не разрешает deployment.

## Назначение

Northbound API связывает backend партнёра с control plane/transport service.

Предпочтительная модель:

- REST — простой и широко совместимый интерфейс;
- gRPC + Protobuf — основной типизированный machine-to-machine контракт;
- SDK — тонкая обёртка над публичным API, а не отдельная семантика.

## Базовые операции

Минимальный контракт SHOULD поддерживать:

- отправку сообщения/команды устройству;
- получение состояния сообщения;
- получение состояния устройства;
- получение presence/last-seen;
- batch operations;
- idempotency key;
- TTL;
- correlation ID.

Пример логической поверхности:

```text
POST /v1/devices/{device_id}/messages
GET  /v1/messages/{message_id}
GET  /v1/devices/{device_id}
GET  /v1/devices/{device_id}/presence
POST /v1/devices:batch
```

Фактические endpoint names должны соответствовать основной API-спецификации проекта.

## Authentication

Поддерживаемые enterprise-механизмы SHOULD включать service accounts.

В дальнейшем MAY поддерживаться:
- mTLS;
- OAuth2 client credentials;
- workload identity adapters.

## Семантика

HTTP/gRPC success подтверждает принятие операции control plane, но MUST NOT автоматически означать application-level delivery.

Delivery state должен оставаться отдельной сущностью.

## Требования

### REQ-INT-010 — Idempotent submission
Повтор одного logical request с тем же idempotency key MUST NOT создавать независимые deliveries.

### REQ-INT-011 — Delivery visibility
Партнёр MUST иметь возможность определить terminal/non-terminal delivery state через публичный интерфейс.

### REQ-INT-012 — Correlation
API MUST позволять связать запрос партнёра с созданным message/delivery identifier.

### REQ-INT-013 — Backpressure
API MUST иметь определённое поведение при overload вместо неограниченного накопления работы.
