<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](architecture.en.md) | [Русский](architecture.md)

# Архитектура

## Назначение

Система предназначена для доставки push-сообщений Android/AOSP-приложениям без
FCM. Legacy `native_app` использует foreground service; целевой `native_system`
переносит владение transport в `system_server`. Inspected AOSP source содержит
transport, persistent inbox и identity client в system_server.

## Статус и область доказательств — 29.11.2026

Pilot/Productization. P0–P5/M2.1–M2.6 — **HISTORICAL PASS**;
current source inspection не является current runtime PASS.
Previous deployment **DESTROYED, USER REPORTED**; backup **USER CONFIRMED**,
integrity/consistency/security **NOT VERIFIED**. Recovery/incident review **PENDING**.
Новая provenance и physical E2E обязательны после нового deployment.
Инцидент не доказывает потерю данных или уязвимость System Push.
Baselines/status (internal evidence excluded; see root LIMITATIONS.md), authority (internal evidence excluded; see root LIMITATIONS.md),
[open decisions](governance/open-architecture-decisions.md).
Нормативные инварианты ниже не изменены; observed drift зарегистрирован отдельно.

На обычном пользовательском Android мгновенная доставка без системного push
не гарантируется: ОС или OEM может остановить процесс и ограничить фоновую сеть.

## Инварианты

1. Ответ `accepted` выдаётся только после устойчивого сохранения сообщения.
2. Доставка имеет семантику at-least-once; SDK обязан удалять дубликаты по
   `message_id`.
3. ACK отправляется устройством только после записи сообщения в локальный inbox.
4. Просроченное сообщение не передаётся устройству.
5. `Idempotency-Key` в пределах проекта соответствует одному сообщению.
6. В protocol v1 порядок сообщений гарантируется в пределах installation; в
   protocol v2 — в пределах persistent device stream.
7. Push сообщает об изменении; критичные данные приложение получает из
   бизнес-API.

## Текущий server/reference delivery slice

```text
Business backend -> HTTP API -> PostgreSQL + outbox -> NATS JetStream
                                                        |
                                                        v
                                                Connection Gateway
                                                        |
                                                WebSocket transport
                                                        |
                                      legacy Android foreground SDK или
                                      repository AOSP transport template
```

- **API** регистрирует установки и принимает сообщения.
- **PostgreSQL** является источником истины для installations, messages и
  deliveries.
- **Outbox publisher** публикует сохранённые события в NATS JetStream.
- **Gateway** держит соединения устройств и доставляет сообщения.
- **Legacy Android SDK** хранит inbox в Room, отображает notification и
  отправляет ACK. Repository AOSP template содержит отдельный system inbox path,
  и отличается от integrated AOSP implementation; current source не доказывает firmware provenance.

## Device identity

Phase A добавляет физическую сущность `device`, не меняя protocol v1:

```text
device (ECDSA P-256 identity)
  +-- installation A
  +-- installation B
```

`installations.device_id` nullable: существующие installations без device
остаются полностью совместимыми с installation-oriented transport. Одна
installation может быть привязана максимум к одному device, один device может
содержать несколько installations. Device проходит состояния `pending`,
`active`, `revoked`; revoked device не принимает новые bindings и в следующих
фазах не будет допускаться к system transport.

## Жизненный цикл сообщения

Delivery в PostgreSQL проходит `queued → sent → acknowledged`; из `queued`
или `sent` возможен переход в `expired`. `acknowledged` и `expired` терминальны.
`sent` означает устойчивую подготовку первой доставки и выделение sequence,
а не доказательство записи frame в сокет. `displayed` и `opened` относятся к
последующей обработке приложением, а не к `delivery.status`.

## Безопасность

- Production-контракт предусматривает service-account bearer tokens с project
  scope; их проверка ещё не включена в MVP API.
- Protocol v1 installation и Protocol v2 device имеют разные credential
  identities. Current v2 profile использует device-owned P-256 public SPKI;
  reference Android P3.2 private key остаётся в AndroidKeyStore.
- При соединении устройство подписывает server nonce.
- Сессионный токен короткоживущий; постоянный секрет в APK не хранится.
- Production deployment обязан использовать TLS. Текущий development E2E
  использует cleartext JSON/WebSocket только через локальный `adb reverse`;
  сервер поддерживает `push.v1.json` и `push.v2.json`. Binary protobuf migration
  не выполнена; окончательный standard wire codec не выбран.

## Масштабирование

API и gateway stateless относительно процессов. Gateway регистрирует presence,
а сообщения маршрутизируются через NATS subjects. Партиционирование сохраняет
порядок по `installation_id`. Backpressure применяется отдельно к проекту и
gateway.

## Outbox delivery

Несколько dispatcher workers безопасно выбирают события через
`FOR UPDATE SKIP LOCKED`. Claim имеет ограниченный lease; потерянное worker-соединение
не блокирует событие навсегда. После ошибки публикации событие освобождается с
exponential backoff и full jitter. После успеха `published_at` устанавливается
только владельцем lease.

Публикация остаётся at-least-once: сбой между отправкой в транспорт и записью
`published_at` приводит к повтору. JetStream получает `outbox-{outbox_id}` как
message ID. Устаревший retry event дополнительно проверяется владельцем сокета
по состоянию delivery и `current_retry_outbox_id`.

## Protocol v1 installation sessions

Внутри одного gateway активные соединения индексируются по `installation_id`.
Повторное подключение атомарно заменяет предыдущую сессию. Каждая сессия имеет
единственный writer и ограниченную очередь frames, поэтому конкурентные
доставки не выполняют параллельные записи в WebSocket.

ACK изменяет delivery на `acknowledged` только при совпадении installation,
message и sequence и при `device_id IS NULL`. `acknowledged_at` записывается
один раз, поэтому повторный ACK безопасен. Application heartbeat удаляет из registry соединения, которые
остались полуоткрытыми после потери сети.

Sequence выделяется PostgreSQL-счётчиком конкретной installation. В транзакции
delivery блокируется, получает sequence и переходит `queued → sent`. Повторная
подготовка `sent` delivery возвращает тот же sequence. Если WebSocket недоступен
после commit, PostgreSQL планирует повтор по `retry_clock_at` с тем же
`message_id` и sequence. Просроченный delivery переводится в `expired` без
новой отправки.

V1 registry локален процессу. Для v2 server path распределённый presence и
маршрутизация на gateway-владельца уже реализованы; это server automated
evidence, не Android P3.3 physical evidence.

Phase B сохраняет этот v1 путь и добавляет отдельную device-oriented session
для `push.v2.json`. Одно соединение device переносит frames нескольких
installations; каждый frame содержит `installation_id`. PostgreSQL фиксирует
выбранный stream при первой подготовке delivery: `device_id` означает v2,
отсутствие `device_id` у уже отправленной delivery означает v1. Retry не меняет
stream из-за изменения локального presence. Для ещё queued delivery dual
dispatcher предпочитает online v2 device и использует v1 как fallback.

## Distributed presence

Phase C хранит активного владельца device session в PostgreSQL как lease:
`device_id`, `gateway_id`, `session_id`, `lease_expires_at`. Новое
аутентифицированное соединение атомарно заменяет владельца. Renew и release
проверяют gateway/session fencing token, поэтому старая сессия не может продлить
или удалить новую запись. Gateway crash не требует cleanup: запись перестаёт
быть активной после TTL.

Локальный registry остаётся fast path, но не является источником истины для
multi-gateway routing. Маршрутизатор обязан повторно проверять актуальный lease;
событие нельзя навсегда закреплять за очередью gateway, lease которого может
истечь.

Gateway, получивший JetStream event, читает текущий lease. Для remote owner он
делает NATS request/reply на subject, безопасно производный от `gateway_id`.
Owner повторно проверяет `gateway_id + session_id`, устойчиво подготавливает
delivery и отвечает success только после постановки frame в совпадающую local
session. При transient failure consumer выполняет delayed NAK. Успешная
постановка завершает broker event; ожидание DEVICE_ACK и восстановление после
crash выполняет PostgreSQL worker, создавая новый outbox event после
`DEVICE_ACK_TIMEOUT` с тем же `message_id` и sequence.

Каждый gateway участвует в durable JetStream consumer `GATEWAY_DELIVERY_MVP`.
Consumer вычисляет актуального owner и использует local fast path либо NATS
request/reply. Успешная постановка frame подтверждает broker event;
некорректные и terminal events завершаются terminal acknowledgement.

Непосредственно перед физической записью владелец сокета проверяет delivery
и атомарно поглощает identity текущего retry event. V1 проверяет
installation-bound stream (`device_id IS NULL`), v2 — device-bound stream.
После успешной записи обновляются `attempt_count` и `last_attempt_at`;
неудачная запись не считается попыткой. `retry_clock_at` управляет планированием
повтора. Уже разрешённая запись может пересечься с ACK/expiry, а crash после
записи до accounting оставляет физическую запись неучтённой. Подробнее:
[M2.5 delivery reliability](m2-5-delivery-reliability.md).

## AOSP system service

Исторические P0–P3.2 записи включают Binder `push`, privileged client,
persistent P-256 identity, `TRUSTED_ENVIRONMENT`, одинаковый SPKI после reboot
и `AWAITING_REGISTRATION`; это не current provisioning state.
Поздние P4/P5/M2 acceptance records сохраняются как HISTORICAL PASS.
Current source на `frameworks/base ba00643cc518` содержит public flagged
`SystemPushManager`, hidden AIDL, Binder `system_push` и `push_provisioning`,
DE SQLite inbox и identity/provisioning. Полный inventory (internal evidence excluded; see root LIMITATIONS.md).
Соответствие установленной firmware не доказано.

Binder wrapper сам получает caller UID через `Binder.getCallingUid()`. Переданный
package name служит только селектором: `PackageManager` проверяет его
принадлежность UID и внутри `system_server` вычисляет SHA-256 signing-certificate
identity. В inspected source `USE_SYSTEM_PUSH` имеет protectionLevel `normal`,
`MANAGE_SYSTEM_PUSH` — `signature`. Signature/privileged requirement в REQ-044
сохранён; access-policy conflict **OPEN** (B-001), не закрыт фактом наличия проверок.
Core хранит binding
`UID -> package -> certificate -> installation_id` и отклоняет cross-app
register/read/ownership. Binding на target durable. Repository `aosp/` также
содержит отдельный reference/template transport slice; overlay и integrated
AOSP различаются, их порядок актуальности не следует выводить из имени каталога.

Repository Phase F reference переносит ownership Protocol v2 transport в
`system_server`. Один
`SystemPushTransport` обслуживает device stream, а `PushTransportCore` задаёт
hello/challenge/authenticate, Ping/Pong, single-generation fencing и bounded
full-jitter reconnect. AOSP adapter использует `/v2/device/connect` и
`push.v2.json`; системный ECDSA P-256 key хранится non-exportable в
AndroidKeyStore. Исторически до Phase G push frame не получал ACK и закрывал
соединение: gateway сохраняет delivery для retry после появления durable inbox.
Legacy application FGS остаётся режимом `native_app`.
`ro.push.device_id` и `ro.push.gateway_url` относятся к отдельному system SELinux
property type; связку device ID/public key создаёт доверенный control plane.

Repository Phase G добавляет device-protected SQLite inbox. В одной транзакции сохраняется
уникальная пара message/device sequence; только после commit отправляется v2
ACK. Идентичный retry идемпотентен, конфликтующий duplicate отклоняется.
Application binding также durable и восстанавливается до старта transport.
Binder listener сообщает только о доступности, приложение читает pending message
своей installation и отдельно подтверждает application delivery. Поэтому
transport ACK не означает, что application была запущена или обработала payload.

Repository Phase H делает reference transport network-aware. До появления validated default
network core находится в `WAITING_FOR_NETWORK` и не запускает reconnect timer.
Потеря или смена сети немедленно инвалидирует connection generation; восстановление
идёт с bounded full jitter. `ConnectivityManager.NetworkCallback` принадлежит
`system_server`, поэтому для поддержания socket не запускается application process
или FGS и не удерживается постоянный wakelock. На gateway любое корректное
authenticated traffic переносит следующий Protocol v2 heartbeat и тем самым
уменьшает лишние radio/CPU wakeups.

Долгоживущая модель выбора resource behavior вынесена в
Adaptive Resource & Energy Policy (internal evidence excluded; see root LIMITATIONS.md).
Она не изменяет текущие MVP-контракты и не заменяет физический Phase H benchmark.

Current AOSP factory создаёт native WebSocket transport при configured host,
иначе `DisabledTransport`. Properties `ro.system.push.host/port` и device ID из
provisioning store отличаются от overlay properties выше. Provisioning primitives
существуют; полный trusted production enrollment/recovery остаётся OPEN (B-008).
Current source не доказывает физический runtime PASS.
Fallback, cursor и wire assertions сохранены как contracts/history; observed
implementation drift перечислен в [Package B register](governance/open-architecture-decisions.md).
APEX и process isolation остаются разными неутверждёнными вариантами.

## Граница транзакции при отправке

PostgreSQL repository в одной транзакции:

1. создаёт `messages` с уникальным `(project_id, idempotency_key)`;
2. создаёт `deliveries` в состоянии `queued`;
3. создаёт `outbox` event `message.queued`.

Конфликт idempotency key возвращает ранее сохранённое сообщение и не создаёт
повторные delivery или outbox event. API отвечает `accepted` только после
успешного commit этой транзакции.
