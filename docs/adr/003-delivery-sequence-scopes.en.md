<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](003-delivery-sequence-scopes.en.md) | [Русский](003-delivery-sequence-scopes.md)

# ADR-003: Separate Uniqueness Scopes for Delivery Sequences

- Status: accepted (ACCEPTED by the user in F2.10).
- Date: 2026-11-29.
- Scope: F2, PostgreSQL delivery sequence; not other Package B decisions.
- Evidence: F2 qualification record (internal evidence excluded; see root LIMITATIONS.md).

## Context

[000003](../../migrations/000003_delivery_ack.sql) defines UNIQUE
(installation_id, sequence) for all non-null sequences.
[000007](../../migrations/000007_delivery_device.sql) adds device uniqueness,
but the old installation index continues to cover v2. Meanwhile,
[Prepare](../../internal/postgres/prepare_delivery.go) allocates a sequence from the
installation counter, and [PrepareForDevice](../../internal/postgres/device_delivery.go)
from an independent device counter. After v1 sequence=1, a new v2 sequence=1 for the same
installation was rejected by the old index.

F2.6 reproduced SQLSTATE 23505, ConstraintName
`deliveries_installation_sequence_idx`, on disposable PostgreSQL 16.15.
Two attempts had the same result; allocation rolled back;
the v2-only control passed. This is reported experimental evidence from the previous
session report; raw logs are unavailable after cleanup. The original characterization
source is preserved byte-for-byte, but does not by itself prove execution.

## Alternatives Considered

- Keep the shared installation index: retains the reproduced collision.
- Coordinate counters during binding or introduce shared allocation semantics:
  affects independent stream counters and exceeds the accepted F2.8 scope.
- Separate uniqueness predicates using the existing device_id: removes
  the unnecessary constraint while preserving allocation and the identity of previously prepared deliveries.

This is the rationale for accepted option A; the complete separate F2.7 artifact was
not retained in the repository, and its acceptance is based on the user's report.
No benchmark of alternatives is claimed.

## Decision

v1:

```sql
UNIQUE (installation_id, sequence)
WHERE device_id IS NULL AND sequence IS NOT NULL
```

v2:

```sql
UNIQUE (device_id, sequence)
WHERE device_id IS NOT NULL AND sequence IS NOT NULL
```

Numeric sequence values in independent streams may overlap; repetition within
one stream is prohibited. The only implementation artifact is the new
[000011](../../migrations/000011_delivery_sequence_scopes.sql); 000001–000010
are not rewritten, and the device index is retained.

The wire protocol, sequence allocation, counters during binding, previously
issued sequences, message/stream identity, ACK/claim/accounting predicates,
and TTL/retry/terminal semantics are unchanged. The stream must not change for a retry.

## Consequences, Migration, and Rollback

The migration runs transactionally with ACCESS EXCLUSIVE on deliveries, DROP of the old
installation index, and CREATE of the new one before COMMIT. Concurrent reads/writes wait
for lock release; there is no unprotected gap for concurrent writes.
Data is not rewritten. The previous uniqueness constraint is stronger than the new v1 predicate,
so valid original data satisfies the new constraint.

Lock timeout and CREATE failure after DROP were tested in the lab: rollback
preserves the old index and data. Production-scale locking duration NOT VERIFIED.
Operational timeout/retry and the upgrade window require a separate deployment plan.

There is no automatic down migration. After permitted cross-stream overlaps,
the old index may fail to build. Application/schema rollback requires a separate
compatibility assessment; deliveries must not be deleted or rewritten to enable rollback.

[The current migration lifecycle](../../deployment/server/scripts/list-migrations.sh)
automatically applies scripts only to new volumes. An existing database requires
controlled, separately authorized application of the necessary migration against the exact release
baseline; the entire 000001–000011 set must not be blindly reapplied. Deployment NOT VERIFIED.

## Verification and Acceptance Boundaries

F2.8 regression on PostgreSQL 16.15 and F2.9 qualification on PostgreSQL 17.11
were accepted by the user: R1–R16, seven related PostgreSQL tests, and historical source
integrity. The evidence record (internal evidence excluded; see root LIMITATIONS.md)
distinguishes reported runs from current artifact verification.

F2 CLOSED — technical correction and target database qualification.
Android E2E, NATS runtime regression, production-scale locking, and deployment
NOT VERIFIED. Android inbox identity lifecycle and migration operations remain
[open follow-ups](../governance/open-architecture-decisions.en.md#f2-follow-ups).
