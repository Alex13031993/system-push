<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](android-sdk.en.md) | [Русский](android-sdk.md)

# Android Partner SDK

## Implemented SDK Baseline — 2026-12-04

The actual Java API, system-push.json, registration, and Gradle wiring are described in
SDK 0.1.0 (internal evidence excluded; see root LIMITATIONS.md). That record also lists the supported native provider,
framework API2/3 and wire V2, lifecycle limitations, and the separate App ACK.
The `EnterpriseMessaging` example below is only an earlier conceptual proposal;
it cannot be imported as an existing SDK. A working consumer fixture:
[sdk/integration-app](../../sdk/integration-app/build.gradle); the complete reference flow:
Lab37 (internal evidence excluded; see root LIMITATIONS.md).
Companion/GMS Bridge are not implemented; there is still no fallback.
Stabilization and restore verification (internal evidence excluded; see root LIMITATIONS.md).

## Goal

Provide partner applications with a stable API that hides Binder/AIDL and the internal system transport implementation.

## Layers

```text
Partner Application
        |
Android/Kotlin SDK
        |
Stable Java API
        |
Binder / AIDL
        |
PushManagerService
        |
System Transport
```

## Basic Capabilities

The SDK SHOULD provide:

- listener registration;
- retrieval of pending messages;
- application ACK;
- transport/device binding status;
- safe reconnect/reboot handling without application involvement.

Conceptual API example:

```kotlin
val manager = EnterpriseMessaging.get(context)

manager.registerListener { message ->
    process(message)
    manager.ack(message.id)
}
```

This illustrates the shape of the API; it is not an approved contract.

## Requirements

### REQ-INT-030 — Binder isolation
The application MUST NOT access unstable internal Binder details directly.

### REQ-INT-031 — Caller identity
Security-sensitive identity MUST be determined by the platform (UID/package/certificate binding), rather than trusting a package name string supplied by the calling application.

### REQ-INT-032 — Reboot behavior
The SDK contract MUST explicitly describe pending delivery behavior after reboot/application restart.

### REQ-INT-033 — Compatibility
The SDK version MUST publish the minimum/maximum compatible system API version or use capability negotiation.
