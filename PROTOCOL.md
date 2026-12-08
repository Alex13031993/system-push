<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Protocol

The implemented device transport is JSON over WebSocket: `/v2/device/connect` with `push.v2.json`; `/v1/device/connect` and `push.v1.json` remain a compatibility path. [Device protocol](docs/device-protocol.en.md) defines frames, challenge authentication, ECDSA P-256, ACK/retry, sequencing and heartbeat. `protocol/device.proto` is a schema/future codec artifact, not the currently implemented binary wire format.

Commit the durable inbox before Device ACK. Keep logical message identity and the selected sequence stream on retries. Deduplication does not guarantee exactly-once application side effects. App ACK is a separate lifecycle signal. TLS and authenticated session behavior do not establish anonymity, metadata protection or end-to-end encryption.

Northbound V4: [guide](docs/northbound-v4.en.md), [OpenAPI3.1](docs/openapi/northbound-v4.json). V3 enrollment and Android API3 are different version namespaces. Existing wire/API/schema/security contracts have not been changed for export.
