<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](004-android-transport-security-boundary.en.md) | [Русский](004-android-transport-security-boundary.md)

# ADR-004: Android Transport C2+ Trust and Process Boundary

- Status: **PROPOSED**, awaiting explicit architecture approval.
- Date: 2026-11-29, Asia/Yakutsk.
- Baseline: server `34c4fd49d07b23de4a068c0b6c8b7f19155c2bb0`;
  target frameworks/base `ba00643cc5188e06e721c353352c0e0da9bdd89f`.
- Authority map (internal evidence excluded; see root LIMITATIONS.md),
  evidence and corrections (internal evidence excluded; see root LIMITATIONS.md).

## Context and Problem

The current target transport runs in system_server. Separate Java threads do not
provide process isolation. The target source shows opposite monitor order and
blocking socket write under a monitor. Runtime deadlock NOT VERIFIED.

C2 moves socket/TLS/WebSocket, protocol core, outer session, and reconnect out.
C2 alone with the current wire does not protect durable-before-ACK, incoming authenticity,
or enrollment results from a compromised socket owner. A local ACK permit does not prevent
that owner from constructing ACK independently.

## Alternatives

| Option | Benefit | Limitation |
|---|---|---|
| A: hardened in-process | Less IPC; concurrency defects can be removed | No process fault/privilege isolation |
| C1: socket-only process | Network I/O and framing outside system_server | Protocol core remains trusted; separate IPC/regression cost for a later C2 move |
| C2: transport-core process, current wire | More network-facing execution is isolated | T remains trusted for message/ACK/server-result semantics |
| C2+: C2 hosting plus independently authenticated S↔Server channel | Critical operations do not trust T alone | New security profile, trusted crypto/decoding, and compatibility qualification |

The recommended target is C2+, **not approved**. Intermediate C1 is not mandatory.
This is not a choice of final cryptographic implementation.

## Proposed Hosting Boundary

Dedicated preinstalled Android service package, own package UID, separate SELinux
domain, explicit binding from the trusted System Push Service (S), private bounded
versioned IPC. Independent Transport (T) lifecycle. Neither system UID nor broad
NetworkStack/netd privileges are transferred automatically.

S selects the component and checks package/signer/UID/role, not just a signature
permission. Process death invalidates the Service-issued incarnation. A T crash must
not escalate to a system_server crash. The hang recovery mechanism is still OPEN.
APEX packaging DEFERRED; a process boundary does not in itself require APEX.

## Authority Ownership — Proposed

| State | Sole Authoritative Owner |
|---|---|
| Device identity, private keys, key/provisioning generation | S |
| Service epoch, Transport incarnation admission | S |
| Outer carrier connection generation, session/reconnect, physical I/O | T |
| Inner security session and protected operation verification | S and Server, each at its endpoint |
| Durable inbox acceptance, application ownership/dispatch | S |
| Service ACK authorization | S; Server verifies protected Service authority |
| Physical write and local write outcome | T; reported outcome does not equal server receipt |
| Future enrollment pending/local binding/reconciliation | S; Server is authoritative for server commit |

Outer carrier session and inner security session are distinct states. Their projections
and caches do not create a second authoritative copy. Enrollment compatibility here
is only a proposed A7 requirement, not permission to implement A7.

## Proposed Security and IPC Invariants

The following are **PROPOSED**, not implemented/qualified and not replacements for approved INV/SEC:

1. T receives neither Service private keys nor access to trusted inbox/ownership storage.
2. No generic signing oracle; S checks purpose/state/identity bounds.
3. Trusted message acceptance is not based solely on Transport claims.
4. T alone cannot create an authoritative ACK; Server verifies S authority.
5. Enrollment ownership does not mutate solely on a Transport-reported result.
6. Durable inbox commit precedes Service ACK. A cryptographic ACK
   authenticates S; it does not prove SQLite persistence independently of S.
7. Bounded asynchronous IPC; no synchronous cyclic waits or network I/O
   under Service state locks. DB/Keystore operations have bounded admission.
8. Explicit Service epoch / T incarnation / connection generation /
   key-provisioning version fencing and exact request/message correlation.
9. Timeout means unknown outcome, not automatic rollback; reconcile using
   durable identity. An old write command is not transferred into a new session.
10. No silent security downgrade. Local write success does not equal server receipt.

## Security Channel and Threat Model

Compromised T is included in the proposed threat model. S/Server independently authenticate
critical messages and authority. T can suppress delivery, disclose metadata
available to it, and create bounded resource pressure; availability with a malicious
carrier is not promised. A compromised trusted platform/Server is outside this guarantee.

An independently authenticated channel is an architecture requirement. Nested TLS is only
an implementation candidate. SSLEngine/Conscrypt carrier feasibility **NOT VERIFIED**.
Outer TLS necessity **OPEN**. Standard protocols/libraries are preferred;
custom crypto primitives are not being designed. The final authentication/key-binding
profile still requires review; device PoP is not application attestation.

Trusted crypto and bounded critical decoding remain in the Service TCB. There is no claim
that all network parsing is removed from system_server. C2+ does not prevent future
application-level E2EE and does not replace it.

## Compatibility and Downgrade

Versioned IPC, security-profile negotiation, and an explicit supported skew matrix are required.
An unknown major/security profile fails closed. Current-wire v1/v2 are not declared
malicious-T secure. Secure mode does not fall back to legacy automatically. A separate
lab legacy profile requires a separate scope and admission policy. Accepted F2
sequence scopes and M2 identity/terminal/retry/ACK guarantees are unchanged.

Carrier framing/channel design will require separate future protocol approval;
no wire change has been made or authorized by the existence of this ADR.

## Consequences, Risks, and Qualification

Additional crypto/IPC state machines, resource budgets, restart/reconciliation,
and package version compatibility increase the regression surface. Isolation requires
actual UID/domain/storage restrictions, not merely separate Java classes.
Bytes already handed over cannot be revoked; endpoint compromise violates the guarantees.
Power/radio attribution and overhead **NOT VERIFIED**.

Future E1–E17 from the AT-2 proposal are mandatory (normalized in the session report,
not presented here as executed evidence), including E13 deterministic monitor cycle,
blocked-write/cancel, frame serialization, unauthorized IPC/signing, epoch reuse,
late results, and Service/Transport death boundaries. False ACK,
fabricated message/result, replay, downgrade/skew, malformed records, and bounded
memory/CPU qualification are additionally required. Historical M2 PASS does not qualify the new architecture.

The next bounded step is the AT-4.1 feasibility proposal (internal evidence excluded; see root LIMITATIONS.md),
only after separate authorization. Architecture qualification **NOT VERIFIED**.

## Reconsideration Conditions

If trusted crypto/critical decoding in S is unacceptable, wire extension is prohibited,
a standard engine cannot provide the required key lifecycle/bounds, or qualification
shows unacceptable recovery/power impact, return to the alternatives and explicitly
reconsider the threat requirements. Do not conceal weakened security claims.

B-011 **OPEN**, Package B **OPEN**, M3–M7 **DEFERRED**. STOP until approval.
