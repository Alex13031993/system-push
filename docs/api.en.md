<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](api.en.md) | [Русский](api.md)

# HTTP API v1

All JSON responses include `Content-Type: application/json`. Identifiers are
opaque strings; clients must not parse their format.

The project must first be created in the control plane. Project management
is outside the public data-plane API of the first version.

## Health Check

`GET /healthz` returns `200` and `{"status":"ok"}`.

## Installation Registration

`POST /v1/installations`

```json
{
  "project_id": "project-1",
  "application_id": "com.example.app",
  "public_key": "<base64-x509-ecdsa-p256-public-key>"
}
```

`public_key` is the Base64 representation of X.509 SubjectPublicKeyInfo for ECDSA P-256.
The SDK creates the key pair and stores the private key in Android Keystore.

Response: `201 Created`:

```json
{
  "installation_id": "ins_...",
  "status": "active",
  "created_at": "2026-08-28T03:00:00Z"
}
```

## Sending a Message

`POST /v1/messages:send`

The `Idempotency-Key` header is required. Repeating a request with the same key and the same
project returns the original message.

```json
{
  "project_id": "project-1",
  "target": {"installation_id": "ins_..."},
  "notification": {
    "title": "Заказ готов",
    "body": "Заказ №842 можно забрать",
    "channel_id": "orders"
  },
  "data": {"type": "order_ready", "order_id": "842"},
  "ttl_seconds": 3600,
  "priority": "high",
  "collapse_key": "order-842"
}
```

The example retains the original notification payload in Russian: title “Order ready”, body “Order No. 842 is ready for pickup”.

Response: `202 Accepted`:

```json
{"message_id":"msg_...","status":"accepted"}
```

MVP limits:

- `ttl_seconds`: 1..2419200 (28 days);
- `priority`: `normal` or `high`;
- total JSON request body: at most 64 KiB;
- the target in the first version is a single installation.

## Message Status

`GET /v1/messages/{message_id}` returns the current status or `404`.

## Errors

```json
{
  "error": {
    "code": "invalid_argument",
    "message": "ttl_seconds must be between 1 and 2419200"
  }
}
```
