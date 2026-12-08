<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](northbound-api.en.md) | [Русский](northbound-api.md)

# Northbound API

## Implemented Baseline — 2026-12-04

Current REST routes/DTOs: [Northbound v4](../northbound-v4.en.md),
[OpenAPI 3.1](../openapi/northbound-v4.json), [Go Backend SDK](../../sdk/backend/api.go).
The gRPC preferences and logical `/v1/devices/*` paths below describe an architectural
direction, not an implemented endpoint catalogue. Do not use them as a Quick Start.
The standard integration example is the [HTTPS reference backend](../../cmd/reference-backend/main.go).
202 acceptance does not mean Device ACK or App ACK; server-side App ACK is not claimed.
Stabilization packaging does not change the API or authorize deployment.

## Purpose

The Northbound API connects the partner backend to the control plane/transport service.

Preferred model:

- REST is a simple, widely compatible interface;
- gRPC + Protobuf is the primary typed machine-to-machine contract;
- the SDK is a thin wrapper around the public API, without separate semantics.

## Basic Operations

The minimum contract SHOULD support:

- sending a message/command to a device;
- retrieving message status;
- retrieving device status;
- retrieving presence/last-seen;
- batch operations;
- idempotency key;
- TTL;
- correlation ID.

Example logical surface:

```text
POST /v1/devices/{device_id}/messages
GET  /v1/messages/{message_id}
GET  /v1/devices/{device_id}
GET  /v1/devices/{device_id}/presence
POST /v1/devices:batch
```

Actual endpoint names must follow the project's primary API specification.

## Authentication

Supported enterprise mechanisms SHOULD include service accounts.

The following MAY be supported in the future:
- mTLS;
- OAuth2 client credentials;
- workload identity adapters.

## Semantics

HTTP/gRPC success confirms acceptance of the operation by the control plane, but MUST NOT automatically mean application-level delivery.

Delivery state must remain a separate entity.

## Requirements

### REQ-INT-010 — Idempotent submission
Repeating a logical request with the same idempotency key MUST NOT create independent deliveries.

### REQ-INT-011 — Delivery visibility
The partner MUST be able to determine terminal/non-terminal delivery state through the public interface.

### REQ-INT-012 — Correlation
The API MUST allow a partner request to be correlated with the resulting message/delivery identifier.

### REQ-INT-013 — Backpressure
The API MUST have defined overload behavior instead of accumulating unbounded work.
