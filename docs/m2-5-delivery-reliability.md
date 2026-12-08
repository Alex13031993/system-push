<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](m2-5-delivery-reliability.en.md) | [Русский](m2-5-delivery-reliability.md)

# M2.5: TTL, DEVICE_ACK и повторная доставка

Этот документ описывает inspected server source semantics, не текущий deployment.
P0–P5 и M2.1–M2.6 — **HISTORICAL PASS**; Android transport/inbox существуют
в AOSP source. Существование кода и historical tests не устанавливают current PASS.

Previous deployment **DESTROYED, USER REPORTED**; backup **USER CONFIRMED**,
integrity/consistency/security **NOT VERIFIED**. Infrastructure recovery и Security
Incident Review **PENDING**. После нового deployment обязательны новая provenance
и physical E2E. Потеря окружения не доказывает потерю данных или уязвимость System Push.
Status/evidence (internal evidence excluded; see root LIMITATIONS.md), [Package B conflicts](governance/open-architecture-decisions.md).
Semantics ниже сохранены; TTL normative conflict остаётся OPEN (B-007).

## Состояния и сроки

- `queued → sent` происходит при первой подготовке доставки. Тогда же
  выделяется sequence выбранного stream и устанавливаются `sent_at` и
  `retry_clock_at`. Это ещё не подтверждает физическую запись.
- TTL, истёкший до первой подготовки, переводит delivery в `expired` без
  sequence и без отправки. TTL после отправки переводит `sent` в `expired`
  без нового retry event. `acknowledged` и `expired` терминальны.
- V1 использует installation sequence и `device_id IS NULL`; v2 использует
  device sequence и закреплённый `device_id`. Выбранный stream не меняется
  при retry из-за изменения binding или presence. Успешный DEVICE_ACK
  переводит соответствующую `sent` delivery в `acknowledged`.

## Планирование повтора и защита записи

`RequeueAckTimedOut()` выбирает `sent` deliveries по
`retry_clock_at <= now() - DEVICE_ACK_TIMEOUT` с `FOR UPDATE SKIP LOCKED`.
В одной PostgreSQL транзакции он продвигает часы повтора, создаёт outbox
`message.queued` и записывает его ID в `current_retry_outbox_id`. Payload
содержит внутренний `retry_outbox_id`. Истёкшие кандидаты становятся
`expired` без outbox retry. Несколько workers не резервируют одну строку
одновременно.

Outbox publisher передаёт событие в JetStream. После успешной постановки
frame в очередь gateway consumer подтверждает broker event; DEVICE_ACK ожидает
PostgreSQL worker, а не удерживаемый JetStream event. Для временной ошибки
маршрутизации используется delayed NAK. Повтор использует исходные
`message_id` и sequence.

Окончательный допуск к физической записи выполняет владелец сокета сразу
перед `writeJSON`. `ClaimInstallationWrite()` или `ClaimDeviceWrite()`
проверяет message, sequence, stream identity, статус `sent`, TTL и текущий
`retry_outbox_id`. Для retry claim атомарно поглощает reservation ID.
Повторно доставленный или устаревший event после этого не может разрешить
ещё одну запись. При ACK/expiry до claim запись отклоняется. PostgreSQL
транзакция не держит row lock во время socket I/O.

`MarkInstallationAttempt()` или `MarkDeviceAttempt()` вызывается только после
успешного `writeJSON`: `attempt_count` считает успешно записанные frames,
учтённые в БД, `last_attempt_at` хранит время последнего такого учёта.
`retry_clock_at` — отдельные часы планирования; они продвигаются при первой
подготовке, reservation и успешной записи, пока delivery остаётся `sent`.
Неуспешная запись не увеличивает `attempt_count`. Учёт успешной записи после
быстрого ACK/expiry не меняет терминальный статус.

ACK и reservation сериализуются row lock delivery. Если ACK выигрывает
первым, retry не создаётся. Если reservation выигрывает первым, ACK может
завершить delivery, а event позже будет отклонён claim. Claim и физическая
запись разделены: ACK/expiry после успешного claim, но до socket write не
отменяет уже разрешённую запись. Поэтому гарантируется защита от **устаревшего
retry event после терминального перехода**, а не exactly-once физическая
передача. При crash после успешного socket write до accounting БД может не
знать об этой записи. Устройство обязано дедуплицировать `message_id`.

В Android system inbox reference path `InboxCoordinator` отвергает PUSH с
уже истёкшим `expires_at_ms` до durable storage, DEVICE_ACK и application
dispatch. `SQLiteSystemInbox` не возвращает ранее сохранённое сообщение как
pending для приложения после истечения TTL. Test coverage и прежние результаты
относятся к историческим baselines. В Package A tests не запускались;
current runtime/firmware qualification не установлена.

## Миграция и исторические данные

`migrations/000010_delivery_retry_identity.sql` добавляет
`current_retry_outbox_id`, `retry_clock_at` и partial index для `sent`.
Для существующих `sent` строк часы инициализируются из
`COALESCE(last_attempt_at, sent_at)`; миграция прерывается, если обе метки
отсутствуют. Применять её в числовом порядке после `000009` к существующей
БД; Compose init не обновляет уже созданный volume. Исторический
`attempt_count` из прежней реализации нельзя задним числом считать точным
числом успешных socket writes. Новая семантика действует после перехода на
новые binaries и migration.

## Проверки

Интеграционные PostgreSQL тесты покрывают TTL, ACK/retry row-lock race,
v1/v2 write claim, stale/duplicate retry, границу часов и физический
accounting. Gateway/distributed dispatcher tests проверяют передачу
`retry_outbox_id`, подтверждение broker event после handoff и отсутствие
accounting после неудачной записи. Полный серверный набор после изменения
кода: `go test -count=1 ./...`, `go test -race -count=1 ./...`, `go vet ./...`.
Для PostgreSQL/NATS integration tests задаются `TEST_DATABASE_URL` и
`TEST_NATS_URL`. Android coverage включает `InboxCoordinatorTest` и
`SQLiteSystemInboxTest` в `$AOSP_ROOT/frameworks/base`.
