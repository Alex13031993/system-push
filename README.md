<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# System Push — Experimental Self-Hosted Event Delivery Platform

System Push is an experimental open source release candidate for targeted event delivery to managed Android/AOSP devices without requiring FCM. It combines a Go server, PostgreSQL, NATS JetStream, a device-oriented WebSocket protocol, an Android system service, SDKs and integration examples.

**PUBLICATION READINESS: READY for experimental source publication in the documented scope.** A new independently checked TEST ONLY vector replaces the excluded historical authentication key; see TESTING.md. **PRODUCTION QUALIFICATION: NOT COMPLETED.** Architecture development is paused. Publishing experimental source does not require claiming production readiness; independent security, native fuzz, transport isolation, full firmware reconstruction, physical product, power/Doze/lifecycle and scale remain unqualified. Do not use this candidate for critical or sensitive workloads. Licensing is mixed by component; see LICENSE.md, including AGPL requirements for linked CLI programs.

## Components and architecture

A backend submits an event through the Northbound API. PostgreSQL stores durable message and delivery state with a transactional outbox. Workers hand work to JetStream and gateways route it to the active device session. The Android system service commits its inbox before Device ACK; application acknowledgement is separate. Delivery is at-least-once, with stable logical identity and stream sequence across retry, without exactly-once application side effects.

The source includes server API/worker, V1 compatibility and V2 JSON/WebSocket transport, V3 enrollment, V4 Northbound API/OpenAPI, Go backend SDK, Android SDK, Gradle plugin, CLI, reference backend, demo app, AOSP patches, migrations, Docker/Ansible templates and automated tests.

## Requirements and first run

Use Go 1.25+, Docker Engine/Compose v2, PostgreSQL 17 and NATS JetStream. Android builds use JDK17+ (JDK21 used locally), Gradle8.13, Android SDK35, AGP8.8.2; no Gradle wrapper binary is shipped. Public dependencies require network access or a previously populated cache.

For a development-only smoke environment:

```sh
go build -trimpath ./cmd/...
docker compose up --build -d
curl --fail http://127.0.0.1:8080/healthz
```

The root Compose file uses explicitly public development credentials. It binds published ports to loopback. Never reuse its credentials for a deployed system. SQL migrations1–13 initialize fresh volumes only. This starts the development API/worker, not a fully enrolled Android product. See [DEPLOYMENT](DEPLOYMENT.md) for persistent topology and enrollment boundaries.

## Reading

[Architecture](ARCHITECTURE.md), [protocol](PROTOCOL.md), [build](BUILD.md), [deployment](DEPLOYMENT.md), [integration](INTEGRATION.md), [testing](TESTING.md), [security](SECURITY.md), [limitations](LIMITATIONS.md), [status](STATUS.md), [licensing](LICENSING.md), [dependencies](THIRD_PARTY.md), [Russian overview](README.ru.md).

Historical device scenarios do not qualify this candidate. Linux, Windows and Embedded device implementations are not supplied. Scale, power/radio, Doze, lifecycle interoperability and physical product qualification remain incomplete.
