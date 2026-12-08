<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](device-protocol.en.md) | [Русский](device-protocol.md)

# Протокол устройства

Текущий сервер поддерживает два явно версионированных JSON/WebSocket контракта:
legacy installation-oriented `/v1/device/connect` (`push.v1.json`) и
device-oriented `/v2/device/connect` (`push.v2.json`). Protocol v2 является
релевантным контрактом для текущей P3 Android system integration; Protocol v1
остаётся compatibility path. `protocol/device.proto` существует как schema/
future codec work, но migration на бинарный protobuf не выполнена и финальный
standard wire format не объявлен.

## Protocol v1 compatibility handshake

1. Клиент открывает `/v1/device/connect`.
2. Клиент отправляет `Hello` с installation ID и версией протокола.
3. Сервер проверяет installation и отправляет случайный 32-байтовый nonce.
4. Клиент подписывает nonce private key из Android Keystore.
5. Сервер атомарно поглощает challenge, проверяет ECDSA P-256/SHA-256 подпись и
   подтверждает сессию.
6. Authenticate frame содержит последний устойчиво подтверждённый sequence.

```json
{"hello":{"installation_id":"ins_...","protocol_version":1}}
{"authenticate":{"installation_id":"ins_...","nonce":"...","signature":"...","last_acked_sequence":41}}
```

Challenge одноразовый и удаляется после любой попытки проверки. Перехваченная
подпись не может быть повторно использована для создания сессии.

Handshake должен завершиться за 10 секунд, размер входящего frame ограничен
16 KiB. Неверная installation, подпись и challenge возвращают одинаковый код
`authentication_failed`, чтобы endpoint не раскрывал существование installation.

## Protocol v1 compatibility delivery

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

После `Connected` gateway регистрирует ровно одну активную сессию на
installation. Новое соединение заменяет старое. Исходящая очередь ограничена 64
frames; заполнение очереди создаёт backpressure и не приводит к росту памяти.

Клиент сначала записывает frame в Room одной транзакцией, затем отвечает:

```json
{"ack":{"message_id":"msg_...","sequence":42}}
```

Повторный frame с известным `message_id` не вызывает повторную бизнес-обработку,
но клиент снова отправляет ACK.

ACK принимается только от той installation, которой принадлежит delivery, и
только при совпадении `message_id`, `sequence` и v1 stream
(`device_id IS NULL`). Повторный корректный ACK идемпотентен.

## Общие heartbeat/reconnect semantics

- Интервал heartbeat задаёт сервер.
- `connected` передаёт `heartbeat_min_interval_ms`,
  `heartbeat_recommended_interval_ms`, `heartbeat_max_interval_ms` и
  `heartbeat_policy_version`; прежний `heartbeat_interval_ms` остаётся рабочим
  интервалом для обратной совместимости.
- Сервер отправляет нумерованные `Ping`; клиент отвечает `Pong` с тем же ID.
- Любой корректный authenticated traffic переносит ближайший Ping на полный
  интервал; отдельного application heartbeat нет.
- Два heartbeat без корректного `Pong` закрывают сессию.
- Repository Android reference transport core использует exponential backoff с
  full jitter; inspected AOSP source имеет собственную transport implementation.
  Source inspection не заменяет firmware/runtime qualification.
- После reconnect клиент передаёт последний подтверждённый sequence.
- WorkManager reconciliation относится к legacy/native-app recovery profile и
  не является ни v2 wire requirement, ни current P3.2 system transport.

## Protocol v2: текущий device-oriented server contract

Phase B добавляет endpoint `/v2/device/connect` с subprotocol `push.v2.json`.
Он не заменяет `/v1/device/connect` и `push.v1.json`: клиент явно выбирает
версию при WebSocket handshake.

V2 handshake:

1. Клиент открывает `/v2/device/connect` и согласует `push.v2.json`.
2. `hello` содержит `device_id` и `protocol_version: 2`.
3. Сервер проверяет active device и возвращает `challenge` с одноразовым
   32-байтовым nonce текущего server profile в standard Base64 и
   `expires_at_ms`.
4. `authenticate` содержит тот же `device_id`, Base64 nonce, standard-Base64
   ASN.1 DER ECDSA signature и `last_acked_sequence`.
5. Подписываются raw decoded challenge bytes: SHA-256 + ECDSA P-256 в текущем
   crypto profile. JSON не подписывается и canonicalization не требуется.
6. Сервер создаёт opaque `session_id`, приобретает presence lease и возвращает
   `connected` с session ID и bounded heartbeat policy.

```json
{"hello":{"device_id":"dev_...","protocol_version":2}}
{"authenticate":{"device_id":"dev_...","nonce":"...","signature":"...","last_acked_sequence":41}}
{"connected":{"session_id":"...","heartbeat_interval_ms":300000,"heartbeat_min_interval_ms":30000,"heartbeat_recommended_interval_ms":300000,"heartbeat_max_interval_ms":1800000,"heartbeat_policy_version":1}}
```

Соединение аутентифицируется `device_id` и device key, а одна bounded
session queue (текущая implementation capacity 64 frames) переносит сообщения
нескольких привязанных installations.
push_message дополнительно содержит installation_id и priority; ACK обязан
содержать installation_id, message_id и device-stream sequence. Сервер
проверяет connected device, installation, message и sequence.

Sequence stream выбирается до первой отправки и остаётся устойчивым на retry:
delivery, уже подготовленную для v1 installation stream или v2 device stream,
нельзя молча перевести в другой stream только из-за изменения online presence.
Для queued delivery online presence активного привязанного device выбирает v2;
при отсутствии v2 session используется совместимый v1 transport. После первой
подготовки выбранный stream хранится в PostgreSQL и повторно используется при
retry/reconnect независимо от последующих изменений presence.

`session_id` генерирует gateway. После authentication и до `connected`
distributed implementation делает `Acquire(device_id, gateway_id, session_id)`.
Новая local session заменяет/отменяет прежнюю для device. PostgreSQL
`Renew`/`Release` требуют совпадения всех трёх identifiers; потеря lease при
renew завершает session loop, а stale owner не может продлить или удалить lease
новой session. PostgreSQL является reference storage, не нормативным требованием.

Server-provided heartbeat имеет min/recommended/max/version. Любой корректный
authenticated traffic переносит следующий ping; после двух пропущенных
heartbeat opportunities session завершается. Конкретные интервалы являются
policy, а bounded liveness и stale-session fencing — нормативные кандидаты.

Статус 29.11.2026: исторические P0–P5/M2.1–M2.6 — HISTORICAL PASS.
Inspected AOSP source содержит transport/inbox и privileged provisioning ingress;
полный trusted enrollment/recovery не квалифицирован. Current runtime PASS не установлен.
Previous deployment DESTROYED, USER REPORTED; backup USER CONFIRMED,
integrity/consistency/security NOT VERIFIED, recovery/incident review PENDING.
Новая provenance и physical E2E обязательны после нового deployment.
Status (internal evidence excluded; see root LIMITATIONS.md), [open wire/cursor/fallback decisions](governance/open-architecture-decisions.md).
Contract clauses выше сохранены; implementation drift не изменяет нормы.

## M2.5: server TTL и retry

Wire format обоих протоколов не меняется. `retry_outbox_id` — внутренний
идентификатор server outbox reservation и не передаётся устройству. Сервер
проверяет TTL и текущую retry identity непосредственно перед socket write;
устаревший event после DEVICE_ACK или expiry не разрешает новую запись.
При допустимом retry сохраняются `message_id`, sequence и выбранный stream.
Промежуток между допуском записи и физической записью остаётся возможным:
ACK/expiry в этот момент не отменяет уже допущенный frame. Клиент продолжает
дедуплицировать `message_id`. См. [M2.5 delivery reliability](m2-5-delivery-reliability.md).
