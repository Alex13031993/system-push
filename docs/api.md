<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](api.en.md) | [Русский](api.md)

# HTTP API v1

Все JSON-ответы содержат `Content-Type: application/json`. Идентификаторы —
непрозрачные строки; клиент не должен разбирать их формат.

Проект должен быть предварительно создан в control plane. Управление проектами
не входит в публичный data-plane API первой версии.

## Проверка состояния

`GET /healthz` возвращает `200` и `{"status":"ok"}`.

## Регистрация установки

`POST /v1/installations`

```json
{
  "project_id": "project-1",
  "application_id": "com.example.app",
  "public_key": "<base64-x509-ecdsa-p256-public-key>"
}
```

`public_key` — Base64-представление X.509 SubjectPublicKeyInfo для ECDSA P-256.
SDK создаёт пару ключей и хранит private key в Android Keystore.

Ответ `201 Created`:

```json
{
  "installation_id": "ins_...",
  "status": "active",
  "created_at": "2026-08-28T03:00:00Z"
}
```

## Отправка сообщения

`POST /v1/messages:send`

Заголовок `Idempotency-Key` обязателен. Повтор с тем же ключом и тем же
проектом возвращает исходное сообщение.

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

Ответ `202 Accepted`:

```json
{"message_id":"msg_...","status":"accepted"}
```

Ограничения MVP:

- `ttl_seconds`: 1..2419200 (28 дней);
- `priority`: `normal` или `high`;
- суммарный JSON request body: не более 64 KiB;
- target первой версии — одна installation.

## Состояние сообщения

`GET /v1/messages/{message_id}` возвращает текущее состояние или `404`.

## Ошибки

```json
{
  "error": {
    "code": "invalid_argument",
    "message": "ttl_seconds must be between 1 and 2419200"
  }
}
```
