<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](001-native-android-transport.en.md) | [Русский](001-native-android-transport.md)

# ADR-001: Custom Android Transport

- Status: accepted
- Date: 2026-08-28

## Context

Delivery to Android/AOSP is required without a dependency on FCM. The system targets
managed devices where the application can run continuously as a
foreground service or have system privileges.

## Decision

Use a persistent WebSocket/TLS connection, protobuf frames, a server queue, and
ACK after the SDK durably writes the message. The semantics are at-least-once.

## Consequences

- Immediate delivery is not guaranteed on unmanaged devices.
- The user sees a persistent foreground service notification.
- The SDK implements local deduplication and recovery using sequence numbers.
- The server needs a gateway fleet, presence, and backpressure.
