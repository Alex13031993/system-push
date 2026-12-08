<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](configuration.en.md) | [Русский](configuration.md)

# Configuration

## API

| Variable | Required | Meaning |
|---|---|---|
| `HTTP_ADDR` | no | HTTP listener address; default `:8080` |
| `DATABASE_URL` | for persistent mode | PostgreSQL connection URL |
| `NATS_URL` | for device delivery | Enables the JetStream delivery consumer |
| `GATEWAY_ID` | no | Unique, stable gateway instance ID; defaults to hostname |
| `GATEWAY_PRESENCE_TTL` | no | Protocol v2 presence lease TTL; default `45s` |
| `PUSH_HEARTBEAT_MIN` | no | Lower bound for the negotiated heartbeat; default `30s` |
| `PUSH_HEARTBEAT_RECOMMENDED` | no | Operational server Ping interval; default `5m` |
| `PUSH_HEARTBEAT_MAX` | no | Upper bound for the negotiated heartbeat; default `30m` |
| `PUSH_HEARTBEAT_POLICY_VERSION` | no | Positive fleet policy version; default `1` |

Without `DATABASE_URL`, the API explicitly logs a warning and uses a volatile
in-memory repository. This mode is intended only for development and tests.
Without `NATS_URL`, the WebSocket endpoint works, but automatic event delivery
from the outbox is disabled.

The heartbeat configuration must satisfy
`0 < min <= recommended <= max`; otherwise the API does not start. `/metrics` serves
Prometheus text with aggregate v2 connection/heartbeat/frame/priority
counters without device, installation, or network identifiers.

## Development PostgreSQL

`compose.yaml` starts PostgreSQL on `127.0.0.1:54320` and applies SQL from
`migrations/` when the volume is first created. Migrations are not reapplied to an
existing volume.

When upgrading an existing development volume, migrations are applied manually in
numeric order. Phase A requires `migrations/000005_devices.sql`; the script
adds a nullable binding without changing existing installation rows.
Phase C additionally requires `migrations/000008_device_presence.sql`.
M2.5 additionally requires `000009` and `000010` in numeric order.
`000010` initializes `retry_clock_at` for existing `sent` rows using
`last_attempt_at` or `sent_at`, and aborts if both timestamps are absent.

Integration tests are enabled only when `TEST_DATABASE_URL` is set; otherwise they
are marked skipped.

## Outbox worker

| Variable | Required | Meaning |
|---|---|---|
| `DATABASE_URL` | yes | PostgreSQL connection URL |
| `NATS_URL` | no | NATS URL; default `nats://127.0.0.1:4222` |
| `WORKER_ID` | no | Unique lease owner; defaults to hostname and PID |
| `OUTBOX_POLL_INTERVAL` | no | Empty polling interval; default `250ms` |
| `DEVICE_ACK_TIMEOUT` | no | Interval from `retry_clock_at` to retry reservation; default `30s` |
| `DEVICE_ACK_RETRY_INTERVAL` | no | Scan interval for overdue ACKs; default `5s` |
| `DEVICE_ACK_RETRY_BATCH` | no | Maximum deliveries per pass; default `100` |

The worker creates or updates the JetStream stream `PUSH_EVENTS` with the subject pattern
`push.events.>`. JetStream deduplication uses the message ID
`outbox-{outbox_id}`.

ACK retry scans PostgreSQL `sent` deliveries, creates a new outbox event
atomically with the reservation, and does not depend on the state of the previous JetStream event.
`DEVICE_ACK_TIMEOUT` is measured from `retry_clock_at`, not from
`last_attempt_at`; see [M2.5 delivery reliability](m2-5-delivery-reliability.en.md) for details.
