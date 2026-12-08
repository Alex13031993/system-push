<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Architecture

The implemented server is under `cmd/` and `internal/`. `sdk/backend` is the Go integration library. `migrations/` contains the ordered PostgreSQL schema chain. PostgreSQL remains authoritative for durable state and ACK-timeout retries; broker acknowledgement after handoff is distinct from Device ACK. Gateways use distributed presence, session ownership and generation fencing. Retry reservations are not successful physical writes.

V1 uses an installation sequence stream; V2 uses a device stream. ACK and expiry are terminal. `sent_at`, `last_attempt_at` and `retry_clock_at` have separate meanings. Failed socket writes are not successful delivery attempts. G3 claim-to-write and G4 write-to-accounting ambiguity remain documented in [delivery reliability](docs/m2-5-delivery-reliability.en.md).

Android source is mirrored under `aosp/frameworks/base` for host tests, while `aosp/patches` is the authoritative integration delta against the pinned external trees. A system server component owns transport and SQLite inbox. Public Binder and privileged provisioning interfaces are separate. API3 product enrollment and application binding are implemented; complete multi-user/reinstall/rotation/security qualification is incomplete.

Detailed contracts: [architecture](docs/architecture.en.md), [invariants](docs/platform/invariants.en.md), [sequence scopes](docs/adr/003-delivery-sequence-scopes.en.md). ADR001/002/003 retain their recorded accepted scope. ADR004 is PROPOSED, not an implemented isolation guarantee. Open decisions remain in [the register](docs/governance/open-architecture-decisions.en.md). Internal evidence references were removed from this source distribution; their absence does not resolve issues.
