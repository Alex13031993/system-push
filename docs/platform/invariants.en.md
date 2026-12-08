<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](invariants.en.md) | [Русский](invariants.md)

# Platform Invariants

Traceability chain: Platform charter (internal evidence excluded; see root LIMITATIONS.md) →
Traceability matrix (internal evidence excluded; see root LIMITATIONS.md) →
Conformance candidates (internal evidence excluded; see root LIMITATIONS.md).

Invariants are the longest-lived layer.

## INV-001 Durable Before ACK

State must not be acknowledged if a failure permitted by the model can
destroy it.

**Current:** PostgreSQL message+outbox atomicity; system inbox
commit-before-ACK; storage failure → no ACK.

## INV-002 At-Least-Once

Repeated delivery is permitted. Exactly-once is not promised.

**Current:** retry/redelivery + Room/SQLite dedup.

## INV-003 Stable Delivery Identity

A retry does not create a new logical delivery.

**Current:** persistent sequence and strict ACK matching
device+installation+message+sequence.

## INV-004 Stale Owner Cannot Act

After takeover, the old gateway/session is no longer authoritative.

**Current:** lease + atomic takeover + session fencing.

## INV-005 Application Isolation

An app cannot read/claim/ACK another app's namespace.

**Implementation evidence, 29.11.2026:** Binder UID, PackageManager, cert digest;
inspected AOSP USE_SYSTEM_PUSH normal / MANAGE_SYSTEM_PUSH signature.
INV-005 is unchanged; access-policy conflict [B-001 OPEN](../governance/open-architecture-decisions.en.md).

## INV-006 Authenticated Device Identity

A session is trusted only after proof of possession.

**Current:** challenge-response + ECDSA P-256 + Android Keystore.

## INV-007 Revocability

Operational credentials must be revocable.

**Current:** strengthening is needed for device revocation/key rotation and
service-account lifecycle.

## INV-008 Backward-Compatible Evolution

A supported older contract must not be broken by a hidden change.

**Current:** v1 was retained when v2 was introduced.

## INV-009 Durable Offline State

An offline device does not destroy an accepted delivery before the TTL/terminal policy permits it.

## INV-010 No Permanent Gateway Authority

A gateway is a temporary session owner, not the source of truth.

## INV-011 Bounded Resource Use

Queues, frames, reconnect, and unauthenticated work must be bounded.

**Current:** bounded write queue, Ping/Pong, single-generation reconnect,
jitter.

## INV-012 Evidence Before Validation

Implemented, tested, and validated are distinct statuses.

**Qualification evidence, 29.11.2026:** Phase H battery/radio is not qualified;
historical P0–P5/M2.1–M2.6 PASS does not automatically close all Phase I criteria
and is not a current runtime PASS. After destruction of the previous deployment,
new provenance and physical E2E are required for a new deployment.
Status/evidence (internal evidence excluded; see root LIMITATIONS.md).
