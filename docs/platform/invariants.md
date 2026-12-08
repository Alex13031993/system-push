<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](invariants.en.md) | [Русский](invariants.md)

# Platform Invariants

Traceability chain: Platform charter (internal evidence excluded; see root LIMITATIONS.md) →
Traceability matrix (internal evidence excluded; see root LIMITATIONS.md) →
Conformance candidates (internal evidence excluded; see root LIMITATIONS.md).

Инварианты --- самый долгоживущий слой.

## INV-001 Durable Before ACK

Нельзя подтверждать состояние, которое допустимый отказ может
уничтожить.

**Сейчас:** PostgreSQL message+outbox atomicity; system inbox
commit-before-ACK; storage failure → no ACK.

## INV-002 At-Least-Once

Повторная доставка допустима. Exactly-once не обещается.

**Сейчас:** retry/redelivery + Room/SQLite dedup.

## INV-003 Stable Delivery Identity

Retry не создаёт новую логическую доставку.

**Сейчас:** persistent sequence и strict ACK по
device+installation+message+sequence.

## INV-004 Stale Owner Cannot Act

После takeover старый gateway/session не authoritative.

**Сейчас:** lease + atomic takeover + session fencing.

## INV-005 Application Isolation

App не читает/claim/ACK namespace другой app.

**Implementation evidence, 29.11.2026:** Binder UID, PackageManager, cert digest;
inspected AOSP USE_SYSTEM_PUSH normal / MANAGE_SYSTEM_PUSH signature.
INV-005 не изменён; access-policy conflict [B-001 OPEN](../governance/open-architecture-decisions.md).

## INV-006 Authenticated Device Identity

Session доверяется только после proof of possession.

**Сейчас:** challenge-response + ECDSA P-256 + Android Keystore.

## INV-007 Revocability

Operational credentials должны отзываться.

**Сейчас:** требует усиления device revoke/key rotation и
service-account lifecycle.

## INV-008 Backward-Compatible Evolution

Поддерживаемый старый contract не ломается скрытым изменением.

**Сейчас:** v1 сохранён при появлении v2.

## INV-009 Durable Offline State

Offline device не уничтожает принятую delivery до TTL/terminal policy.

## INV-010 No Permanent Gateway Authority

Gateway --- временный session owner, не source of truth.

## INV-011 Bounded Resource Use

Queues, frames, reconnect и unauthenticated work должны иметь bounds.

**Сейчас:** bounded write queue, Ping/Pong, single-generation reconnect,
jitter.

## INV-012 Evidence Before Validation

Implemented, tested и validated --- разные статусы.

**Qualification evidence, 29.11.2026:** Phase H battery/radio не qualified;
historical P0–P5/M2.1–M2.6 PASS не закрывает автоматически все Phase I criteria
и не является current runtime PASS. После уничтожения прежнего deployment
требуются новая provenance и physical E2E для нового deployment.
Status/evidence (internal evidence excluded; see root LIMITATIONS.md).
