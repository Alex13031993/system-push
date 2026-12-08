<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](architecture.en.md) | [Русский](architecture.md)

# Architecture

## Purpose

The system is intended to deliver push messages to Android/AOSP applications without
FCM. Legacy `native_app` uses a foreground service; the target `native_system`
moves transport ownership into `system_server`. The inspected AOSP source contains
transport, a persistent inbox, and an identity client in system_server.

## Status and Evidence Scope — 29.11.2026

Pilot/Productization. P0–P5/M2.1–M2.6 are **HISTORICAL PASS**;
current source inspection is not a current runtime PASS.
Previous deployment **DESTROYED, USER REPORTED**; backup **USER CONFIRMED**,
integrity/consistency/security **NOT VERIFIED**. Recovery/incident review **PENDING**.
New provenance and physical E2E are mandatory after a new deployment.
The incident does not establish data loss or a System Push vulnerability.
Baselines/status (internal evidence excluded; see root LIMITATIONS.md), authority (internal evidence excluded; see root LIMITATIONS.md),
[open decisions](governance/open-architecture-decisions.en.md).
The normative invariants below are unchanged; observed drift is recorded separately.

On ordinary consumer Android, immediate delivery without system push
is not guaranteed: the OS or OEM may stop the process and restrict background networking.

## Invariants

1. An `accepted` response is returned only after the message is durably stored.
2. Delivery has at-least-once semantics; the SDK must deduplicate using
   `message_id`.
3. The device sends ACK only after writing the message to the local inbox.
4. An expired message is not sent to the device.
5. `Idempotency-Key` within a project corresponds to one message.
6. In protocol v1, message order is guaranteed within an installation; in
   protocol v2, within a persistent device stream.
7. Push signals a change; the application retrieves critical data from the
   business API.

## Current Server/Reference Delivery Slice

```text
Business backend -> HTTP API -> PostgreSQL + outbox -> NATS JetStream
                                                        |
                                                        v
                                                Connection Gateway
                                                        |
                                                WebSocket transport
                                                        |
                                      legacy Android foreground SDK or
                                      repository AOSP transport template
```

- **API** registers installations and accepts messages.
- **PostgreSQL** is the source of truth for installations, messages, and
  deliveries.
- **Outbox publisher** publishes stored events to NATS JetStream.
- **Gateway** maintains device connections and delivers messages.
- **Legacy Android SDK** stores the inbox in Room, displays notifications, and
  sends ACK. The repository AOSP template contains a separate system inbox path
  and differs from the integrated AOSP implementation; current source does not establish firmware provenance.

## Device Identity

Phase A adds the physical `device` entity without changing protocol v1:

```text
device (ECDSA P-256 identity)
  +-- installation A
  +-- installation B
```

`installations.device_id` is nullable: existing installations without a device
remain fully compatible with the installation-oriented transport. One
installation can be bound to at most one device; one device can
contain multiple installations. A device transitions through `pending`,
`active`, and `revoked`; a revoked device does not accept new bindings and in subsequent
phases will not be admitted to the system transport.

## Message Lifecycle

A delivery in PostgreSQL transitions through `queued → sent → acknowledged`; from `queued`
or `sent` it can transition to `expired`. `acknowledged` and `expired` are terminal.
`sent` means durable preparation of the first delivery and sequence allocation,
not proof that a frame was written to the socket. `displayed` and `opened` refer to
subsequent application processing, not to `delivery.status`.

## Security

- The production contract provides for service-account bearer tokens with project
  scope; their validation is not yet enabled in the MVP API.
- Protocol v1 installations and Protocol v2 devices have different credential
  identities. The current v2 profile uses a device-owned P-256 public SPKI;
  the reference Android P3.2 private key remains in AndroidKeyStore.
- On connection, the device signs a server nonce.
- The session token is short-lived; no permanent secret is stored in the APK.
- Production deployment must use TLS. The current development E2E
  uses cleartext JSON/WebSocket only through local `adb reverse`;
  the server supports `push.v1.json` and `push.v2.json`. Binary protobuf migration
  has not been performed; the final standard wire codec has not been selected.

## Scaling

API and gateway processes are stateless. The gateway registers presence,
and messages are routed through NATS subjects. Partitioning preserves
order by `installation_id`. Backpressure is applied separately per project and
gateway.

## Outbox Delivery

Multiple dispatcher workers safely select events using
`FOR UPDATE SKIP LOCKED`. A claim has a bounded lease; a lost worker connection
does not block the event forever. After a publish failure, the event is released with
exponential backoff and full jitter. After success, `published_at` is set
only by the lease owner.

Publication remains at-least-once: a failure between sending to the transport and writing
`published_at` causes a repeat. JetStream receives `outbox-{outbox_id}` as the
message ID. The socket owner additionally checks a stale retry event
against delivery state and `current_retry_outbox_id`.

## Protocol v1 Installation Sessions

Within a gateway, active connections are indexed by `installation_id`.
A reconnect atomically replaces the previous session. Each session has a
single writer and a bounded frame queue, so concurrent
deliveries do not write to the WebSocket in parallel.

ACK changes a delivery to `acknowledged` only when installation,
message, and sequence match and `device_id IS NULL`. `acknowledged_at` is written
once, making repeated ACK safe. The application heartbeat removes connections from the registry that
remain half-open after network loss.

Sequence numbers are allocated by the PostgreSQL counter for the specific installation. Within a transaction,
the delivery is locked, receives a sequence, and transitions `queued → sent`. Repeated
preparation of a `sent` delivery returns the same sequence. If the WebSocket is unavailable
after commit, PostgreSQL schedules a retry using `retry_clock_at` with the same
`message_id` and sequence. An expired delivery transitions to `expired` without
another send.

The V1 registry is process-local. For the v2 server path, distributed presence and
routing to the owning gateway are already implemented; this is server automated
evidence, not Android P3.3 physical evidence.

Phase B retains this v1 path and adds a separate device-oriented session
for `push.v2.json`. One device connection carries frames for multiple
installations; each frame contains `installation_id`. PostgreSQL fixes the
selected stream when a delivery is first prepared: `device_id` means v2;
absence of `device_id` on an already sent delivery means v1. A retry does not change the
stream because local presence changes. For a still-queued delivery, the dual
dispatcher prefers an online v2 device and uses v1 as a fallback.

## Distributed Presence

Phase C stores the active device session owner in PostgreSQL as a lease:
`device_id`, `gateway_id`, `session_id`, `lease_expires_at`. A new
authenticated connection atomically replaces the owner. Renew and release
check the gateway/session fencing token, so an old session cannot renew
or delete the new record. Gateway crash requires no cleanup: the record ceases to
be active after the TTL.

The local registry remains the fast path, but is not the source of truth for
multi-gateway routing. The router must recheck the current lease;
an event cannot be permanently assigned to a gateway queue whose lease may
expire.

A gateway receiving a JetStream event reads the current lease. For a remote owner, it
makes a NATS request/reply on a subject safely derived from `gateway_id`.
The owner rechecks `gateway_id + session_id`, durably prepares the
delivery, and returns success only after enqueueing the frame in the matching local
session. On transient failure, the consumer issues a delayed NAK. Successful
enqueueing completes the broker event; waiting for DEVICE_ACK and recovery after
crash are handled by a PostgreSQL worker, which creates a new outbox event after
`DEVICE_ACK_TIMEOUT` with the same `message_id` and sequence.

Each gateway participates in the durable JetStream consumer `GATEWAY_DELIVERY_MVP`.
The consumer determines the current owner and uses the local fast path or NATS
request/reply. Successfully enqueueing a frame acknowledges the broker event;
invalid and terminal events are completed with terminal acknowledgement.

Immediately before the physical write, the socket owner checks the delivery
and atomically consumes the identity of the current retry event. V1 checks the
installation-bound stream (`device_id IS NULL`); v2 checks the device-bound stream.
After a successful write, `attempt_count` and `last_attempt_at` are updated;
a failed write is not counted as an attempt. `retry_clock_at` controls retry
scheduling. An already authorized write may overlap with ACK/expiry, and a crash after
write but before accounting leaves the physical write unaccounted for. Details:
[M2.5 delivery reliability](m2-5-delivery-reliability.en.md).

## AOSP System Service

Historical P0–P3.2 records include Binder `push`, a privileged client,
persistent P-256 identity, `TRUSTED_ENVIRONMENT`, identical SPKI after reboot,
and `AWAITING_REGISTRATION`; this is not current provisioning state.
Later P4/P5/M2 acceptance records are retained as HISTORICAL PASS.
Current source at `frameworks/base ba00643cc518` contains public flagged
`SystemPushManager`, hidden AIDL, Binder `system_push` and `push_provisioning`,
a DE SQLite inbox, and identity/provisioning. Full inventory (internal evidence excluded; see root LIMITATIONS.md).
Correspondence to installed firmware has not been established.

The Binder wrapper obtains the caller UID itself through `Binder.getCallingUid()`. The supplied
package name is only a selector: `PackageManager` checks that it
belongs to the UID and computes the SHA-256 signing-certificate
identity inside `system_server`. In the inspected source, `USE_SYSTEM_PUSH` has protectionLevel `normal`;
`MANAGE_SYSTEM_PUSH` has `signature`. The signature/privileged requirement in REQ-044
is retained; the access-policy conflict is **OPEN** (B-001), not closed merely by the presence of checks.
The core stores the binding
`UID -> package -> certificate -> installation_id` and rejects cross-app
register/read/ownership. Binding is durable on the target. The repository `aosp/` also
contains a separate reference/template transport slice; the overlay and integrated
AOSP differ, and their relative currency must not be inferred from directory names.

The repository Phase F reference moves Protocol v2 transport ownership into
`system_server`. One
`SystemPushTransport` serves the device stream, while `PushTransportCore` defines
hello/challenge/authenticate, Ping/Pong, single-generation fencing, and bounded
full-jitter reconnect. The AOSP adapter uses `/v2/device/connect` and
`push.v2.json`; the system ECDSA P-256 key is stored non-exportably in
AndroidKeyStore. Historically, before Phase G, a push frame received no ACK and closed the
connection: the gateway retains the delivery for retry once a durable inbox is available.
The legacy application FGS remains the `native_app` mode.
`ro.push.device_id` and `ro.push.gateway_url` belong to a separate system SELinux
property type; the trusted control plane creates the device ID/public key binding.

Repository Phase G adds a device-protected SQLite inbox. One transaction stores the
unique message/device sequence pair; only after commit is the v2
ACK sent. An identical retry is idempotent; a conflicting duplicate is rejected.
Application binding is also durable and restored before transport starts.
The Binder listener only signals availability; the application reads the pending message
for its installation and separately acknowledges application delivery. Therefore,
transport ACK does not mean that the application was launched or processed the payload.

Repository Phase H makes the reference transport network-aware. Until a validated default
network appears, the core stays in `WAITING_FOR_NETWORK` and does not start a reconnect timer.
Network loss or change immediately invalidates the connection generation; recovery
uses bounded full jitter. `ConnectivityManager.NetworkCallback` belongs to
`system_server`, so maintaining the socket does not start an application process
or FGS and does not hold a permanent wakelock. On the gateway, any valid
authenticated traffic postpones the next Protocol v2 heartbeat and thus
reduces unnecessary radio/CPU wakeups.

The long-lived model for selecting resource behavior is defined in
Adaptive Resource & Energy Policy (internal evidence excluded; see root LIMITATIONS.md).
It does not change current MVP contracts or replace the physical Phase H benchmark.

The current AOSP factory creates a native WebSocket transport when a host is configured,
otherwise `DisabledTransport`. Properties `ro.system.push.host/port` and the device ID from the
provisioning store differ from the overlay properties above. Provisioning primitives
exist; complete trusted production enrollment/recovery remains OPEN (B-008).
Current source does not establish a physical runtime PASS.
Fallback, cursor, and wire assertions are retained as contracts/history; observed
implementation drift is listed in the [Package B register](governance/open-architecture-decisions.en.md).
APEX and process isolation remain distinct, unapproved options.

## Transaction Boundary When Sending

In one transaction, the PostgreSQL repository:

1. creates `messages` with unique `(project_id, idempotency_key)`;
2. creates `deliveries` in state `queued`;
3. creates the `outbox` event `message.queued`.

An idempotency key conflict returns the previously stored message and does not create
a duplicate delivery or outbox event. The API responds `accepted` only after
this transaction commits successfully.
