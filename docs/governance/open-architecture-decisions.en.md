<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](open-architecture-decisions.en.md) | [Русский](open-architecture-decisions.md)

# Open Architecture Decisions — Package B

Date: 29.11.2026. B-001–B-013: **OPEN**. F2: **CLOSED** within the accepted scope.
Package A permits recording conflicts, but not making Package B decisions.
The user's separate acceptance of F2 in F2.10 does not close B-001–B-013.
The authority map (internal evidence excluded; see root LIMITATIONS.md) defines authority.
Sources: reconciliation (internal evidence excluded; see root LIMITATIONS.md),
server audit (internal evidence excluded; see root LIMITATIONS.md),
Android audit (internal evidence excluded; see root LIMITATIONS.md).

Server source observations refer to local HEAD `094a9b174e7a`;
Android observations to `frameworks/base ba00643cc518`. The audits have their own baselines.
Previous deployment DESTROYED, USER REPORTED. Source observation does not describe
the current runtime. Incident review/recovery have not been performed. The incident record
is not evidence of a System Push vulnerability.

## B-001 — Delivery Permission and Public Access Policy

- Status: **OPEN**.
- Current contract: REQ-044 (internal evidence excluded; see root LIMITATIONS.md), [architecture](../architecture.en.md): signature/privileged delivery permission; INV-005 isolation.
- Observed implementation: AOSP USE_SYSTEM_PUSH normal; MANAGE_SYSTEM_PUSH signature; UID/package/cert checks exist.
- Evidence: `$AOSP_ROOT/frameworks/base/core/res/AndroidManifest.xml:8868`, `AndroidCallerIdentityResolver.java:25`; Android audit §5/10.
- Possible consequences: Broader API access; compatibility and threat-model impact.
- Required decision: Approve delivery/provisioning access policy and a requirement change if needed.

## B-002 — Versioned Wire, JSON/Protobuf, and Envelope Validation

- Status: **OPEN**.
- Current contract: [ADR-001](../adr/001-native-android-transport.en.md): protobuf frames; [device protocol](../device-protocol.en.md) describes the JSON transition.
- Observed implementation: JSON text push.v1.json/push.v2.json; notification/data instead of payload; no exactly-one-envelope/EOF validation.
- Evidence: `internal/delivery/delivery.go:14`, `internal/devicegateway/handler.go:284`, `protocol/device.proto:57`; server audit §7/8/F4.
- Possible consequences: Incompatible decoder/SDK; ambiguous conformance schema; inconsistent request/frame limits.
- Required decision: Approve the exact versioned wire schema, bounds, and validation; record supersession if the ADR changes.

## B-003 — Offline Bound-Device Fallback

- Status: **OPEN**.
- Current contract: [device protocol](../device-protocol.en.md): queued offline v2 may use v1; REQ-037.
- Observed implementation: Production-wired DistributedDispatcher returns ErrNoActiveGateway for a bound device without an owner; DualDispatcher is a different path.
- Evidence: `cmd/api/main.go:151`, `internal/delivery/distributed_dispatcher.go:72`; reconciliation C7.
- Possible consequences: Changed route/availability semantics; the stream cannot change after preparation.
- Required decision: Define permitted fallback and compatibility policy; do not change the contract based on code.

## B-004 — Resume Cursor and ACK Semantics

- Status: **OPEN**.
- Current contract: [device protocol](../device-protocol.en.md): last_acked_sequence; AOSP reference (internal evidence excluded; see root LIMITATIONS.md) describes cursor restore.
- Observed implementation: AOSP sends 0; the server accepts the field without resume replay; commit != server-observed ACK.
- Evidence: `$AOSP_ROOT/frameworks/base/services/core/java/com/android/server/push/PushTransportCore.java:60`, `internal/devicegateway/handler_v2.go:71`; server audit §7.
- Possible consequences: Replay/cursor recovery cannot be promised merely because the field exists.
- Required decision: Define normative semantics, compatibility, and the relationship to DB retry.

## B-005 — Message Acceptance and Delivery Lookup

- Status: **OPEN**.
- Current contract: [API](../api.en.md): GET current status; [REQ-INT-011](../integration/northbound-api.en.md): delivery visibility.
- Observed implementation: GET reads messages.status, not deliveries.status.
- Evidence: `internal/httpapi/api.go:59`, `internal/postgres/repository.go:147`; server audit F3.
- Possible consequences: The SDK may incorrectly present acceptance as delivery confirmation.
- Required decision: Approve public lookup/status semantics and the evolution path.

## B-006 — Idempotency Mismatch/Replay Guarantee

- Status: **OPEN**.
- Current contract: [API](../api.en.md): repeating key/project returns the original message.
- Observed implementation: Validation and installation check precede lookup; the body fingerprint is not compared.
- Evidence: `internal/core/service.go:67`; server audit §10; reconciliation C12.
- Possible consequences: After an installation change, replay may return an error; a different body receives the old result.
- Required decision: Approve mismatch policy and replay guarantee limits.

## B-007 — TTL and Physical-Write Residual Windows

- Status: **OPEN**.
- Current contract: [Architecture invariant 4](../architecture.en.md): an expired message is not sent.
- Observed implementation: M2.5 permits claim→terminal→write (G3) and write→crash→accounting (G4).
- Evidence: [M2.5](../m2-5-delivery-reliability.en.md), server audit §11; historical Design D.
- Possible consequences: Neither zero writes after expiry/ACK nor exact accounting on crash can be promised.
- Required decision: Agree on the TTL validation point and normative limits; do not weaken the invariant automatically.

## B-008 — Provisioning, Revoke, Rotation, and Lifecycle Vocabulary

- Status: **OPEN**.
- Current contract: Device identity (internal evidence excluded; see root LIMITATIONS.md): quarantined; rotation (internal evidence excluded; see root LIMITATIONS.md): SUSPENDED/ROTATING; trusted enrollment.
- Observed implementation: Android ingress/key/DE persistence exist; server register/activate/bind CLI and revoke primitive exist; end-to-end rotation/recovery are incomplete.
- Evidence: Android audit §3/10; server audit §4; reconciliation C18.
- Possible consequences: Untrusted enrollment, stranded credentials; revocation of an active session is not established.
- Required decision: Approve owner, lifecycle, rotation/revoke/reset/re-enrollment, and incident credential handling.

## B-009 — Application Identity Lifecycle

- Status: **OPEN**.
- Current contract: [INV-005](../platform/invariants.en.md), [SDK caller identity](../integration/android-sdk.en.md).
- Observed implementation: UID/package/first current signer; bindings by package name; multi-user/shared UID/reinstall/signing rotation are not qualified.
- Evidence: Android audit §10; `AndroidCallerIdentityResolver.java:25`; `PushManagerCore.java:15` in the AOSP push package.
- Possible consequences: Cross-user ambiguity, loss of binding on reinstall/rotation, isolation regressions.
- Required decision: Approve the identity model and qualification matrix without changing the isolation intent.

## B-010 — Canonical Android Source and SDK/API Distribution

- Status: **OPEN**.
- Current contract: [Public integration contracts](../integration/public-contracts.en.md), [SDK](../integration/android-sdk.en.md), backward compatibility.
- Observed implementation: Public flagged manager/signatures exist; released stubs/effective flag have not been verified; the overlay differs from AOSP.
- Evidence: Android audit §2/3/5/6; reconciliation source baseline/C5/C6.
- Possible consequences: Incorrect overlay/SDK distribution, incompatible apps/OEM integration.
- Required decision: Select canonical source and the supported API/version/capability/distribution policy.

## B-011 — APEX Packaging and Process Isolation

- Status: **OPEN**.
- Current contract: Replaceable boundaries (internal evidence excluded; see root LIMITATIONS.md), INV-001/004/005; no accepted APEX/IPC contracts.
- Observed implementation: Target transport/inbox/identity client in system_server; target static monitor inversion CONFIRMED, runtime deadlock NOT VERIFIED.
- Evidence: AT-2–AT-3.3 record (internal evidence excluded; see root LIMITATIONS.md), Android audit §6–11; their own named baselines are retained.
- Proposed decision: [ADR-004](../adr/004-android-transport-security-boundary.en.md) **PROPOSED** C2+, dedicated package/UID/domain, S-owned keys/inbox/ownership, T outer carrier, S↔Server independently authenticated channel; malicious T in proposed scope.
- Possible consequences: Fault/privilege boundary and new crypto/IPC/recovery surface; a local ACK permit does not constrain a malicious socket owner. Trusted crypto/critical decoding remain in S TCB.
- Required decision: Approve/reject architecture, authority/fencing/resource/compatibility requirements; final crypto is not selected. Nested TLS is a candidate; SSLEngine/Conscrypt NOT VERIFIED; outer TLS OPEN; APEX DEFERRED; no mandatory C1.
- Next proposed investigation: AT-4.1 (internal evidence excluded; see root LIMITATIONS.md), **NOT RUN**, only after separate authorization. Architecture qualification NOT VERIFIED; this record does not close Package B.

## B-012 — Data Schema Upgrade/Rollback

- Status: **OPEN**.
- Current contract: Evolution policy (internal evidence excluded; see root LIMITATIONS.md), durable state and compatibility requirements.
- Observed implementation: SQLite schema v1; onUpgrade throws; new module/UID ownership is not qualified.
- Evidence: Android audit §6/10; AOSP `SQLiteSystemInbox.java:12` and `:41`.
- Possible consequences: Loss of inbox/key access, incompatible rollback/data migration.
- Required decision: Approve storage ownership and the versioned upgrade/downgrade/rollback contract.

## B-013 — Completeness of the Approved Specification Baseline

- Status: **OPEN**.
- Current contract: Context invariant reference (internal evidence excluded; see root LIMITATIONS.md) mentioned specification v0.2.
- Observed implementation: File SYSTEM_PUSH_SPECIFICATION_v0.2_2026-09-20.md was not found in the inventory; approval/content are unconfirmed.
- Evidence: Reconciliation C17; the historical roadmap contains the filename.
- Possible consequences: A reconstructed norm may be mistaken for an approved requirement.
- Required decision: Establish availability and approval of the specification or approve an explicit canonical baseline.

## Correctness Finding F2 — CLOSED

- Status: **CLOSED — technical correction and target database qualification**.
- Architecture decision / implementation / technical closure: **ACCEPTED** by the user in F2.10.
- Current contract: [ADR-003](../adr/003-delivery-sequence-scopes.en.md), separate v1 installation / v2 device sequence scopes.
- Implementation: [000011](../../migrations/000011_delivery_sequence_scopes.sql); production Go predicates and allocation were unchanged.
- Evidence: F2 record (internal evidence excluded; see root LIMITATIONS.md): F2.6 REPRODUCED on 16.15, F2.8 regression PASS on 16.15, F2.9 qualification PASS on 17.11; reported runs, raw logs NOT AVAILABLE.
- Private F2 commit: **COMPLETE**, `34c4fd49d07b23de4a068c0b6c8b7f19155c2bb0` (Git verified AT-3.4). Deployment: **NOT VERIFIED**.
- Production-scale locking / Android E2E / NATS runtime regression: **NOT VERIFIED**.

Historical Package A record: static finding CONFIRMED, reproduction NOT VERIFIED,
architecture decision OPEN. These statuses were correct for that audit; the original
historical reports are retained. Later, F2.6 reproduced rejection of v2 preparation
by the old installation index when independently allocated sequence values matched.
Closure applies to the correction and target DB qualification, not to an active deployment.

## F2 Follow-Ups

### F2-FU-01 — Managed Migration Lifecycle

- Status: **OPEN**.
- Current contract: [ADR-003](../adr/003-delivery-sequence-scopes.en.md), evolution policy (internal evidence excluded; see root LIMITATIONS.md).
- Observed implementation / evidence: [list-migrations.sh](../../deployment/server/scripts/list-migrations.sh) warns that init scripts run on fresh volumes; existing volumes are not upgraded automatically.
- Possible consequences: An existing database may retain the old index; blindly replaying scripts is unsafe.
- Required decision: Release-specific baseline, controlled application, timeout/window, verification, and rollback compatibility. This record does not authorize implementation/deployment.

### F2-FU-02 — Inter-Gateway Forwarding Error Classification

- Status: **OPEN**.
- Evidence: F2.7 accepted with limitations according to the user-provided baseline; separate impact report NOT AVAILABLE. F2.8/F2.9 did not include NATS runtime experiments.
- Current contract: Terminal/retry semantics and [M2.5](../m2-5-delivery-reliability.en.md); the F2 index correction does not change them.
- Observed implementation: Possible loss of terminal/error classification during forwarding is recorded as a question; no repeat source/runtime verification was performed in F2.10.
- Possible consequences: Incorrect retry/handoff outcome between gateways is a hypothesis, not a defect reproduced here.
- Required decision: Bounded source-path verification and a separate authorized runtime experiment before selecting a correction. Runtime reproduction: **NOT VERIFIED**.

### F2-FU-03 — Android Inbox Sequence Uniqueness / Device Identity Change

- Status: **OPEN**.
- Current contract: Durable inbox and identity lifecycle; [ADR-003](../adr/003-delivery-sequence-scopes.en.md) does not change Android storage/protocol.
- Observed implementation / evidence: Target AOSP `frameworks/base ba00643cc518`, `SQLiteSystemInbox.java:23` defines UNIQUE(sequence); `SystemPushTransportFactory.java:23` uses the v2 endpoint. Targeted inspection was reported in F2.8, not runtime qualification.
- Possible consequences: On device identity change, a new stream could overlap retained inbox sequence values; reachability and consequences **NOT VERIFIED**.
- Required decision: Investigate identity/reset/storage lifecycle and permitted transitions before schema changes. Related B-008/B-012 remain OPEN. Runtime reproduction: **NOT VERIFIED**.
