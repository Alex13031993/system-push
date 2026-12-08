<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](public-contracts.en.md) | [Русский](public-contracts.md)

# Public Integration Contracts

## Цель

Зафиксировать границу между стабильными контрактами продукта и внутренними деталями реализации.

## Публичные стабильные контракты

Следующие интерфейсы считаются интеграционными границами:

1. Device Protocol.
2. Northbound REST API.
3. Northbound gRPC API.
4. Event Schema.
5. Android public API / SDK.
6. OEM Platform Adapter API.
7. Compatibility Profile.

Изменение публичного контракта требует:
- явного versioning;
- compatibility assessment;
- обновления документации;
- автоматического regression/contract test.

## Внутренние детали

Партнёрский код MUST NOT зависеть от:

- PostgreSQL schema;
- NATS subjects/streams, если они не объявлены отдельным публичным adapter contract;
- gateway topology;
- repository implementation;
- worker implementation;
- internal presence representation;
- internal retry scheduler.

Эти компоненты могут изменяться без изменения публичного API.

## Требования

### REQ-INT-001 — Stable boundary
Каждая внешняя интеграционная точка MUST иметь документированный versioned contract.

### REQ-INT-002 — No storage coupling
Партнёр MUST NOT нуждаться в прямом доступе к внутренней БД для штатной интеграции.

### REQ-INT-003 — Contract tests
Каждый публичный machine-readable contract MUST иметь автоматический compatibility test.

### REQ-INT-004 — Independent evolution
Внутренняя реализация MAY изменяться без миграции партнёра, пока сохраняется семантика поддерживаемой версии публичного контракта.
