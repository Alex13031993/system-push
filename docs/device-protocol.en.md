<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](device-protocol.en.md) | [Русский](device-protocol.md)

# Device Protocol

The current server supports two explicitly versioned JSON/WebSocket contracts:
legacy installation-oriented `/v1/device/connect` (`push.v1.json`) and
device-oriented `/v2/device/connect` (`push.v2.json`). Protocol v2 is the
relevant contract for the current P3 Android system integration; Protocol v1
remains a compatibility path. `protocol/device.proto` exists as schema/
future codec work, but migration to binary protobuf has not been performed, and the final
standard wire format has not been declared.

## Protocol v1 Compatibility Handshake

1. The client opens `/v1/device/connect`.
2. The client sends `Hello` with the installation ID and protocol version.
3. The server checks the installation and sends a random 32-byte nonce.
4. The client signs the nonce with the private key from Android Keystore.
5. The server atomically consumes the challenge, verifies the ECDSA P-256/SHA-256 signature, and
   confirms the session.
6. The Authenticate frame contains the last durably acknowledged sequence.

```json
{"hello":{"installation_id":"ins_...","protocol_version":1}}
{"authenticate":{"installation_id":"ins_...","nonce":"...","signature":"...","last_acked_sequence":41}}
```

The challenge is single-use and removed after any verification attempt. An intercepted
signature cannot be reused to create a session.

The handshake must complete within 10 seconds; the incoming frame size is limited to
16 KiB. Invalid installation, signature, and challenge all return the same code,
`authentication_failed`, so the endpoint does not reveal whether an installation exists.

## Protocol v1 Compatibility Delivery

```json
{
  "push_message": {
    "message_id": "msg_...",
    "sequence": 42,
    "expires_at_ms": 1787890000000,
    "collapse_key": "order-842",
    "payload": "..."
  }
}
```

After `Connected`, the gateway registers exactly one active session per
installation. A new connection replaces the old one. The outgoing queue is limited to 64
frames; a full queue creates backpressure rather than memory growth.

The client first writes the frame to Room in one transaction, then responds:

```json
{"ack":{"message_id":"msg_...","sequence":42}}
```

A repeated frame with a known `message_id` does not trigger repeated business processing,
but the client sends ACK again.

ACK is accepted only from the installation that owns the delivery, and
only when `message_id`, `sequence`, and the v1 stream match
(`device_id IS NULL`). A repeated valid ACK is idempotent.

## Shared Heartbeat/Reconnect Semantics

- The server sets the heartbeat interval.
- `connected` carries `heartbeat_min_interval_ms`,
  `heartbeat_recommended_interval_ms`, `heartbeat_max_interval_ms`, and
  `heartbeat_policy_version`; the earlier `heartbeat_interval_ms` remains the operational
  interval for backward compatibility.
- The server sends numbered `Ping` frames; the client responds with `Pong` carrying the same ID.
- Any valid authenticated traffic postpones the next Ping by a full
  interval; there is no separate application heartbeat.
- Two heartbeats without a valid `Pong` close the session.
- The repository Android reference transport core uses exponential backoff with
  full jitter; the inspected AOSP source has its own transport implementation.
  Source inspection does not replace firmware/runtime qualification.
- After reconnect, the client sends the last acknowledged sequence.
- WorkManager reconciliation belongs to the legacy/native-app recovery profile and
  is neither a v2 wire requirement nor the current P3.2 system transport.

## Protocol v2: Current Device-Oriented Server Contract

Phase B adds endpoint `/v2/device/connect` with subprotocol `push.v2.json`.
It does not replace `/v1/device/connect` and `push.v1.json`: the client explicitly selects the
version during the WebSocket handshake.

V2 handshake:

1. The client opens `/v2/device/connect` and negotiates `push.v2.json`.
2. `hello` contains `device_id` and `protocol_version: 2`.
3. The server checks the active device and returns `challenge` with a single-use
   32-byte nonce of the current server profile in standard Base64 and
   `expires_at_ms`.
4. `authenticate` contains the same `device_id`, Base64 nonce, standard-Base64
   ASN.1 DER ECDSA signature, and `last_acked_sequence`.
5. The raw decoded challenge bytes are signed: SHA-256 + ECDSA P-256 in the current
   crypto profile. JSON is not signed, and canonicalization is not required.
6. The server creates an opaque `session_id`, acquires a presence lease, and returns
   `connected` with the session ID and a bounded heartbeat policy.

```json
{"hello":{"device_id":"dev_...","protocol_version":2}}
{"authenticate":{"device_id":"dev_...","nonce":"...","signature":"...","last_acked_sequence":41}}
{"connected":{"session_id":"...","heartbeat_interval_ms":300000,"heartbeat_min_interval_ms":30000,"heartbeat_recommended_interval_ms":300000,"heartbeat_max_interval_ms":1800000,"heartbeat_policy_version":1}}
```

The connection is authenticated using `device_id` and the device key, and one bounded
session queue (current implementation capacity: 64 frames) carries messages
for multiple bound installations.
push_message additionally contains installation_id and priority; ACK must
contain installation_id, message_id, and the device-stream sequence. The server
checks the connected device, installation, message, and sequence.

The sequence stream is selected before the first send and remains stable across retries:
a delivery already prepared for a v1 installation stream or v2 device stream
cannot silently move to another stream merely because online presence changes.
For a queued delivery, online presence of an active bound device selects v2;
if no v2 session exists, the compatible v1 transport is used. After initial
preparation, the selected stream is stored in PostgreSQL and reused on
retry/reconnect regardless of subsequent presence changes.

The gateway generates `session_id`. After authentication and before `connected`,
the distributed implementation performs `Acquire(device_id, gateway_id, session_id)`.
A new local session replaces/cancels the previous one for the device. PostgreSQL
`Renew`/`Release` require all three identifiers to match; loss of the lease during
renew ends the session loop, and a stale owner cannot renew or delete the lease
of a new session. PostgreSQL is the reference storage, not a normative requirement.

The server-provided heartbeat has min/recommended/max/version. Any valid
authenticated traffic postpones the next ping; after two missed
heartbeat opportunities, the session ends. Specific intervals are
policy, while bounded liveness and stale-session fencing are normative candidates.

Status 29.11.2026: historical P0–P5/M2.1–M2.6 are HISTORICAL PASS.
The inspected AOSP source contains transport/inbox and privileged provisioning ingress;
complete trusted enrollment/recovery is not qualified. Current runtime PASS has not been established.
Previous deployment DESTROYED, USER REPORTED; backup USER CONFIRMED,
integrity/consistency/security NOT VERIFIED, recovery/incident review PENDING.
New provenance and physical E2E are mandatory after a new deployment.
Status (internal evidence excluded; see root LIMITATIONS.md), [open wire/cursor/fallback decisions](governance/open-architecture-decisions.en.md).
The contract clauses above are retained; implementation drift does not change the norms.

## M2.5: Server TTL and Retry

The wire format of both protocols is unchanged. `retry_outbox_id` is an internal
server outbox reservation identifier and is not sent to the device. The server
checks TTL and the current retry identity immediately before socket write;
a stale event after DEVICE_ACK or expiry does not authorize a new write.
A permitted retry retains `message_id`, sequence, and the selected stream.
A gap between write admission and physical write remains possible:
ACK/expiry during that gap does not cancel an already admitted frame. The client continues to
deduplicate `message_id`. See [M2.5 delivery reliability](m2-5-delivery-reliability.en.md).
