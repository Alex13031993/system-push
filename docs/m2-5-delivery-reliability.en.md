<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](m2-5-delivery-reliability.en.md) | [Русский](m2-5-delivery-reliability.md)

# M2.5: TTL, DEVICE_ACK, and Redelivery

This document describes inspected server source semantics, not the current deployment.
P0–P5 and M2.1–M2.6 are **HISTORICAL PASS**; Android transport/inbox exist
in AOSP source. The existence of code and historical tests does not establish current PASS.

Previous deployment **DESTROYED, USER REPORTED**; backup **USER CONFIRMED**,
integrity/consistency/security **NOT VERIFIED**. Infrastructure recovery and Security
Incident Review **PENDING**. After a new deployment, new provenance
and physical E2E are mandatory. Loss of the environment does not establish data loss or a System Push vulnerability.
Status/evidence (internal evidence excluded; see root LIMITATIONS.md), [Package B conflicts](governance/open-architecture-decisions.en.md).
The semantics below are retained; the normative TTL conflict remains OPEN (B-007).

## States and Timing

- `queued → sent` occurs when a delivery is first prepared. At that point,
  a sequence is allocated in the selected stream, and `sent_at` and
  `retry_clock_at` are set. This does not yet confirm a physical write.
- A TTL that expires before initial preparation moves the delivery to `expired` without
  a sequence and without sending. TTL expiry after sending moves `sent` to `expired`
  without a new retry event. `acknowledged` and `expired` are terminal.
- V1 uses an installation sequence and `device_id IS NULL`; v2 uses
  a device sequence and a fixed `device_id`. The selected stream does not change
  on retry because of a binding or presence change. A successful DEVICE_ACK
  moves the corresponding `sent` delivery to `acknowledged`.

## Retry Scheduling and Write Protection

`RequeueAckTimedOut()` selects `sent` deliveries using
`retry_clock_at <= now() - DEVICE_ACK_TIMEOUT` with `FOR UPDATE SKIP LOCKED`.
In one PostgreSQL transaction, it advances the retry clock, creates an outbox
`message.queued`, and writes its ID to `current_retry_outbox_id`. The payload
contains the internal `retry_outbox_id`. Expired candidates become
`expired` without an outbox retry. Multiple workers do not reserve the same row
concurrently.

The outbox publisher hands the event to JetStream. After successfully enqueueing the
frame at the gateway, the consumer acknowledges the broker event; waiting for DEVICE_ACK is handled by
the PostgreSQL worker, not by a retained JetStream event. A transient routing
failure uses delayed NAK. The retry uses the original
`message_id` and sequence.

Final authorization for a physical write is performed by the socket owner immediately
before `writeJSON`. `ClaimInstallationWrite()` or `ClaimDeviceWrite()`
checks message, sequence, stream identity, `sent` status, TTL, and the current
`retry_outbox_id`. For a retry, the claim atomically consumes the reservation ID.
A redelivered or stale event can no longer authorize
another write afterward. If ACK/expiry precedes the claim, the write is rejected. The PostgreSQL
transaction does not hold a row lock during socket I/O.

`MarkInstallationAttempt()` or `MarkDeviceAttempt()` is called only after
successful `writeJSON`: `attempt_count` counts successfully written frames
accounted for in the database; `last_attempt_at` stores the time of the latest such accounting.
`retry_clock_at` is a separate scheduling clock; it advances on initial
preparation, reservation, and successful write while the delivery remains `sent`.
A failed write does not increment `attempt_count`. Accounting for a successful write after
a fast ACK/expiry does not change the terminal status.

ACK and reservation are serialized by the delivery row lock. If ACK wins
first, no retry is created. If reservation wins first, ACK can
complete the delivery, and the event will later be rejected by the claim. Claim and physical
write are separate: ACK/expiry after a successful claim but before the socket write does not
cancel the already authorized write. Therefore, protection is guaranteed against a **stale
retry event after a terminal transition**, not exactly-once physical
transmission. A crash after a successful socket write but before accounting can leave the database
unaware of that write. The device must deduplicate `message_id`.

In the Android system inbox reference path, `InboxCoordinator` rejects PUSH with
an already expired `expires_at_ms` before durable storage, DEVICE_ACK, and application
dispatch. `SQLiteSystemInbox` does not return a previously stored message as
pending for the application after TTL expiry. Test coverage and earlier results
refer to historical baselines. Tests were not run in Package A;
current runtime/firmware qualification has not been established.

## Migration and Historical Data

`migrations/000010_delivery_retry_identity.sql` adds
`current_retry_outbox_id`, `retry_clock_at`, and a partial index for `sent`.
For existing `sent` rows, the clock is initialized from
`COALESCE(last_attempt_at, sent_at)`; the migration aborts if both timestamps
are absent. Apply it in numeric order after `000009` to an existing
database; Compose init does not upgrade an already created volume. Historical
`attempt_count` from the previous implementation cannot retrospectively be treated as the exact
number of successful socket writes. The new semantics apply after switching to
new binaries and the migration.

## Verification

PostgreSQL integration tests cover TTL, the ACK/retry row-lock race,
v1/v2 write claim, stale/duplicate retry, the clock boundary, and physical write
accounting. Gateway/distributed dispatcher tests check propagation of
`retry_outbox_id`, broker event acknowledgement after handoff, and absence of
accounting after a failed write. Full server suite after code
changes: `go test -count=1 ./...`, `go test -race -count=1 ./...`, `go vet ./...`.
Set `TEST_DATABASE_URL` and
`TEST_NATS_URL` for PostgreSQL/NATS integration tests. Android coverage includes `InboxCoordinatorTest` and
`SQLiteSystemInboxTest` in `$AOSP_ROOT/frameworks/base`.
