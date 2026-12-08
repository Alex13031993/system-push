<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](public-contracts.en.md) | [Русский](public-contracts.md)

# Public Integration Contracts

## Goal

Define the boundary between stable product contracts and internal implementation details.

## Stable Public Contracts

The following interfaces are considered integration boundaries:

1. Device Protocol.
2. Northbound REST API.
3. Northbound gRPC API.
4. Event Schema.
5. Android public API / SDK.
6. OEM Platform Adapter API.
7. Compatibility Profile.

Changing a public contract requires:
- explicit versioning;
- compatibility assessment;
- updated documentation;
- an automated regression/contract test.

## Internal Details

Partner code MUST NOT depend on:

- PostgreSQL schema;
- NATS subjects/streams unless declared as a separate public adapter contract;
- gateway topology;
- repository implementation;
- worker implementation;
- internal presence representation;
- internal retry scheduler.

These components may change without changing the public API.

## Requirements

### REQ-INT-001 — Stable boundary
Each external integration point MUST have a documented versioned contract.

### REQ-INT-002 — No storage coupling
The partner MUST NOT need direct access to the internal database for normal integration.

### REQ-INT-003 — Contract tests
Each public machine-readable contract MUST have an automated compatibility test.

### REQ-INT-004 — Independent evolution
The internal implementation MAY change without partner migration as long as the semantics of the supported public contract version are preserved.
