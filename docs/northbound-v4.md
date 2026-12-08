<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](northbound-v4.en.md) | [Русский](northbound-v4.md)

# Northbound v4 и Go Backend SDK

Статус: локальная инженерная реализация от 2026-12-03, исходный baseline
pushService `060eaf4`, AOSP `a24f6e7e8594`. Этот документ описывает реализацию и
порядок испытания; он не закрывает независимые security gates и не заменяет
[нормативные delivery contracts](m2-5-delivery-reliability.md),
verification policy (internal evidence excluded; see root LIMITATIONS.md),
[open decisions](governance/open-architecture-decisions.md).

## Компоненты и границы

`internal/northbound` реализует v4 admission, каталог, scoped credentials,
транзакционные операции, scheduling и подписанные webhooks. `sdk/backend` — публичный
Go-пакет; он не импортирует private runtime packages. `cmd/reference-backend` —
собираемый HTTPS backend с grant issuer, отправкой, статусом и durable webhook inbox.
`cmd/pushctl` генерирует приватный bootstrap комплект и публичную спецификацию.
[OpenAPI 3.1](openapi/northbound-v4.json) строится из фактического route catalogue и
публичных DTO; snapshot test проверяет drift. Другие языковые SDK не квалифицированы.

```mermaid
sequenceDiagram
    participant App as Lab / Android SDK
    participant Core as System Push Core API3
    participant B as Application backend / Go SDK
    participant API as Northbound v4 / Enrollment
    participant DB as PostgreSQL / outbox
    participant GW as Existing V2 Gateway
    App->>Core: explicit beginRegistration
    Core-->>App: opaque request_id + digest
    App->>B: authenticated grant request
    B-->>App: short signed body-bound grant
    App->>Core: completeRegistration(grant)
    Core->>API: descriptor + grant + key proof
    API->>DB: serializable binding transaction
    API-->>Core: stable receipt
    Core-->>App: installation_id
    B->>API: message + Idempotency-Key
    API->>DB: atomic admission + delivery + outbox
    API-->>B: 202 acceptance, not delivery
    DB->>GW: existing M2 handoff / sequence / retry
    GW->>Core: authenticated V2 message
    Core->>Core: durable system inbox commit
    Core->>GW: Device ACK
    Core-->>App: callback / pending payload API
    App->>Core: separate local App ACK
    DB-->>B: signed durable webhook observations
```

Android SDK/Core и V2 wire в этом блоке не изменены. `system-push.json`, Native provider,
Core journal и штатное управление неэкспортируемым ключом описаны в
SDK guide (internal evidence excluded; see root LIMITATIONS.md). Grant/credential application backend никогда не попадают
в APK. Регистрация не является attestation честности firmware или пользователя.

## Фактическая карта маршрутов

Ниже `P=/v4/projects/{project}`. Все изменения, кроме cryptographic enrollment,
требуют `Idempotency-Key`; GET — только чтение. `Authorization: Bearer` обязателен,
кроме enrollment с grant+device proof и публичного `GET /v4/openapi.json`.

| Method/path | Назначение / capability |
|---|---|
| POST, GET `/v4/projects` | создать / перечислить; private root admin |
| GET, PUT `P` | project.read / project.manage; quotas, active |
| POST `P/grant-issuer` | project.manage; заменить verifier, не device key |
| GET, POST `P/applications` | application.read / application.manage |
| GET, PUT `P/applications/{application}` | чтение / active или revoked |
| GET, PUT `P/applications/{application}/config` | публичный config / смена grant endpoint |
| GET, POST `P/credentials` | credential.manage; hash-only credential |
| POST `P/credentials/{credential}/rotate` | создать новый ID/hash и атомарно отозвать старый |
| DELETE `P/credentials/{credential}` | отзыв отдельным manager |
| GET `P/installations` и `P/installations/{installation}` | installation.read |
| DELETE `P/installations/{installation}` | installation.manage; отзыв и terminal failure pending work |
| POST `P/messages` | message.send; один target или bounded fanout; 202 |
| POST `P/messages:batch` | message.send; per-entry results; 200 |
| GET `P/messages` и `P/messages/{message}` | message.read; безопасный статус |
| DELETE `P/messages/{message}` | message.send; отмена только scheduled |
| GET `P/operations/{operation}` | исходный result при подходящих scope/capability |
| GET, POST `P/topics`, `P/groups` | topic.read / topic.manage |
| DELETE `P/topics/{topic}`, `P/groups/{group}` | отключить получателя |
| GET, PUT, DELETE `P/topics/{topic}/members`, `P/groups/{group}/members` | прочитать / добавить / удалить |
| GET, POST `P/webhooks` | webhook.read / webhook.manage |
| PUT, DELETE `P/webhooks/{webhook}` | изменить URL/secret (version++) / отозвать |
| GET `P/webhooks/{webhook}/deliveries` | webhook.read; leased attempt accounting |
| GET `P/events` | event.read; delivery observations |
| GET `P/audit` | project.manage; mutations, actor/operation |
| POST `/v4/enrollment/challenge`, `/v4/enrollment/complete` | aliases существующего v3 grant+proof flow |

43 business routes + 2 enrollment aliases; OpenAPI endpoint отдельно.
Существующие v1/v3 сохранены. Старые v3 service credentials не становятся v4
credentials; reuse их hash отклоняется. Legacy/admin маршруты остаются private.

List API: keyset `limit=1..100` (default50), opaque `cursor`, `status`. Для списков
кроме projects/audit есть `application_id`; events дополнительно `message_id`.
`status` означает state сущности, event type для events и action для audit.
Неизвестные/повторные/неподдерживаемые query parameters отклоняются400. Cursor —
срез по ID, не consistent snapshot и не строгий журнал по времени; новые UUID до
cursor могут не попасть в продолжаемую страницу. Для наблюдения конкретной доставки
использовать MessageStatus / Events с message_id, хранить event IDs.

## Authorization, lifecycle и неопределённый результат

Credentials содержат capabilities из фактического allowlist в `model.go` и scope
project, optional application. Делегация не может расширить права вызывающего.
Application credential не меняет project settings/issuer или immutable package/cert.
Обычные DTO не содержат Device ID, ключей, sequence, gateway/session IDs. Root admin
обслуживается отдельно; не выдавать его приложению или reference app session.

Клиент генерирует случайный token локально; API принимает SHA256, хранит только hash.
`NewServiceCredential()` возвращает token/hash; сохранять token в secret storage.
Ротация требует отдельного manager credential: в одной транзакции создаётся новая
credential, старая отзывается. Ответ содержит новый ID, не token. Старый manager scope
не обходится operation replay. Самоотзыв/саморотация отклоняются409, чтобы не потерять
доступ к uncertain-result recovery. Issuer rotation инвалидирует любые grants старого issuer, включая повтор completion
после потери ответа. Уже committed binding сохраняется; локальный сохранённый receipt
Core может завершить без нового HTTP commit. Перед rotation дождаться pending receipts;
если ответ потерян и локального receipt нет, автоматическое восстановление старым grant
не поддерживается и fail closed. Это ограничение lifecycle, не повод ослабить проверку подписи.

Каждая mutation сериализуется project advisory lock и хранит canonical request hash,
route **с конкретными IDs**, application scope, HTTP status и immutable response в
`nb_operations`. Повтор той же операции с тем же ключом/телом возвращает тот же result;
изменение тела409. Для новых намерений нужен новый ключ. При timeout/потере ответа
повторить **тот же** запрос; не выдавать новый ключ. Получив operation_id, можно прочитать
его результат; до получения ID восстановление выполняется повтором исходного запроса.
Идемпотентность относится к durable admission, а не exactly-once side effects.

Project disable запрещает новые операции/enrollment обычным credentials; ранее
подготовленный M2 transport может закончить работу. Это admission gate, не обещание
retract уже записанного сообщения. Application revoke дополнительно отзывает installations,
app-scoped credentials и webhooks, завершает pending delivery/scheduled state ошибкой.
In-flight socket/HTTP write отозвать ретроспективно нельзя. Reactivate application не
оживляет старые credentials/installations. Installation revoke не меняет device key.
Audit фиксирует успешные новые mutations, не каждый GET/denied request.

## Messaging, batch, scheduling и collapse

Target ровно один: installation_id, topic_id или group_id, в одной application.
Подписчики snapshot-ятся при приёме. Изменение membership после приёма не меняет
уже принятые message IDs. Batch≤100 input entries; максимум100 получателей всей
операции. Results содержат input index и по одному message_id на принятого получателя.
Неверная отдельная batch entry возвращает error; валидные entries сохраняются в той же
транзакции. `failed_count` считает ошибочные input entries, `accepted_count` — получателей.
Общее превышение fanout/quota/body или ошибка БД откатывает всю mutation.
Single target errors — HTTP error, не скрытый accepted result. Пустая группа422.

Payload: notification(title/body/channel_id), data string→string; TTL1..2419200 seconds,
priority normal/high. Max payload12288 bytes включает JSON encoding notification/data.
Priority передаётся существующему engine; это не SLA и не гарантия порядка.

`scheduled_at`: RFC3339, до30 суток вперёд.
Фактическое `scheduled_at` — не раньше admission; TTL отсчитывается от этого времени.
До due time создаётся только product durable row; M2 sequence/outbox отсутствуют.
Scheduler атомарно создаёт native message/delivery/outbox. При late activation TTL не
продлевается. Истёкшая scheduled row становится expired без transport. Collapse key
отменяет только ещё scheduled rows того же project/app/installation/key. Уже enqueued
не retract-ятся. DELETE message разрешён только scheduled, отмену durable transport
нельзя обещать. Scheduler не меняет retry policy/heartbeat/sequence allocation.

## Достоверная наблюдаемость

| Поле/событие | Что фактически доказано |
|---|---|
| accepted_at / server.accepted | продуктовая admission transaction |
| enqueued / outbox.enqueued | native message/delivery/outbox durable rows |
| prepared / delivery.prepared | в native row выделен sequence; сам counter не выдаётся |
| preparation_observed_at | время первого **наблюдения**, не точный allocation timestamp |
| successful_write_observed / transport.write_observed | M2 attempt_count>0; successful transport write accounting |
| attempt_count / last_write_at | реальные native attempt_count / last_attempt_at |
| device_acknowledged_at / device.acknowledged | durable server Device ACK |
| retry / delivery.retry_observed | DB ACK-timeout authority; наблюдение повторных writes |
| expired / failed | terminal native/product state, не delivery success |
| app_ack="unsupported" | серверного App ACK evidence нет |

Webhook `first_write_at` optional: выдаётся только при observation с native attempt_count=1,
как фактический `last_attempt_at`. `sent_at` означает preparation и не используется как
write timestamp. При count>1 точное first-write time в native schema не сохранено, поле
отсутствует; предыдущий immutable write-event может содержать ранее подтверждённый timestamp.
Attempt count и timestamps каждого нового event читаются одним SQL snapshot.

Events — transactionally persisted **polling observations**: несколько writes могут
coalesce; максимум4 retry snapshots/message. Это не полный per-attempt telemetry stream.
Webhook может прийти позже, повторно или не по порядку. Использовать stable event_id и
timestamps, а не порядок HTTP. `server.accepted` не означает preparation, transport write
или Device ACK. Failed write не увеличивает successful-attempt count. G3/G4 ambiguity
сохраняется согласно M2. ACK/expiry terminal и stale-work fencing не переписаны.

Public Android pending API возвращает payload без authoritative message ID; callback ID
не квалифицирует correlation с payload. В этой версии SDK не добавлен обходной getter
или серверный App ACK endpoint. Минимальное будущее совместимое изменение — owned inbox
record `{message_id,payload}` под существующей caller isolation; это требует отдельной
qualification открытых gates. Удалённое доказательство App ACK дополнительно потребовало
бы аутентифицированного wire reporting, которого сейчас нет. Локальный App ACK Lab
можно наблюдать отдельно, но не объявлять серверно подтверждённым.

## Resource controls

| Ресурс | Фактическая граница |
|---|---|
| HTTP request / headers | 64KiB body, 16KiB server headers |
| Handler concurrency / deadline | 32, context10s; read5s/write10s |
| Peer limiter | 1000/min, map≤1024 peers; trusted direct peer, XFF не принимается |
| Project / credential rates | 600/min /120/min, fixed windows в БД |
| Batch / total fanout / member change | 100 /100 /100 |
| Payload / page | 12KiB /100 (default50) |
| Projects / apps / credentials / topics | 100 global /100 each per project; revoked rows тоже считаются |
| Members / webhooks / installations | 100/topic; 5 retained hooks/project; 1000 active installations/project;10000 retained enrollment requests/project |
| Messages | default1000/UTC day, retained10000; configurable upper10000/100000 |
| Operations | 200000 retained/project, then fail closed429 |
| Schedule horizon / scheduler batch | 30days /100 per tick |
| Webhook |4 concurrent,20 per drain;5s attempt;≤5 claimed attempts,24h total; lease30s |
| Reference backend |16 concurrent,120/min,15s context; event inbox≤4096/1MiB |
| SDK |15s default timeout (1ms..1min),0..3 retries default0,1MiB response |

Retained quotas ограничивают дальнейший рост; автоматического удаления истории нет.
Для заполненной квоты требуется отдельно разрешённая retention policy/операция, а не
silent eviction idempotency evidence. Параметры — инженерные bounds, не benchmark и не
production capacity qualification. Проектный lock может ограничивать throughput. При
proxy peer limiter общий; не доверять произвольному X-Forwarded-For. Existing device
transport/outbox resource policies сохраняются. Legacy v1/v3 не становятся публичными.

## Webhooks

Create/update принимает fresh 32-byte base64url secret. API не возвращает его; в БД
AES256-GCM с master key, scope AAD project:hookID. Master хранить отдельно и сохранять
при restart; замена без миграции ciphertext не является supported rotation.
Subscription events создаются только для активной подписки в момент фиксации event;
ретроспективной рассылки нет. Update меняет ключ для последующих попыток, включая pending
старых events: coordinated receiver rotation нужна до PUT; учитывать key_version.

Все исходящие запросы: HTTPS/443, обычная hostname/chain verification; без proxy,
redirect, URL credentials/query/fragment. При create и каждой попытке снова проверяются
все DNS addresses (≤16): loopback/private/linklocal/CGNAT/special запрещены. Dial pinned
к проверенному IP при сохранении TLS hostname. Внутренний webhook destination в LAN не
разрешён: лабораторный reference webhook требует разрешённого public HTTPS destination
либо исключительно in-process test fixture, как в joint test; production bypass flag нет.

Stable event body сохраняется в PostgreSQL. Task leased/fenced, crash consumes claimed
attempt; повтор возможен при потере HTTP response после приёма. Receiver проверяет
`X-System-Push-Timestamp`, `X-System-Push-Signature`, `X-System-Push-Key-Version`
через `backend.VerifyWebhook(secret, headers, body, now)` и dedup event_id.
Signature — HMAC-SHA256(timestamp + "." + body), freshness±5min; синхронизировать часы.
Reference inbox атомарно fsync+rename+directory sync; изменённый body для того же ID
отклоняется. Это single-process event inbox, не Android inbox и не business exactly-once.
Webhook worker отделён от scheduler/Delivery Engine; HTTP не выполняется внутри M2 tx.

## Публичный Go API

Import `pushservice/sdk/backend` (module source pinning нужен до публикации версии).
`NewAPI(APIConfig{Endpoint,Credential,Timeout,MaxRetries,HTTP})` требует HTTPS origin,
отключает redirects, отклоняет явный InsecureSkipVerify в стандартном transport.
Переданный custom RoundTripper — доверенная ответственность интегратора.

Методы: Create/Get/List/SetProject; Create/Get/ListApplication, SetApplicationStatus,
Configuration, SetConfiguration, RotateGrantIssuer; Create/List/Rotate/RevokeCredential;
SendMessage, SendBatch, MessageStatus, ListMessages, CancelMessage, Operation;
Get/List/RevokeInstallation; Create/List/DeleteTopic и ChangeMembers/ListMembers
(`group=true` для groups); Create/Update/List/DeleteWebhook, WebhookDeliveries, Events,
Audit. Везде context.Context, structured `*APIError` (HTTPStatus/Code/Retryable/RequestID).
Enrollment: GrantIssuer.Issue, ParseIssuerKey, PublicKeyBase64, GrantHandler с application
IAM callback. Старый Client остаётся v3 compatibility; новые приложения используют API.

Retry только при транспортной неопределённости/structured retryable error, с тем же
encoded body и key; redirects и arbitrary proxy error bodies не превращаются в success.
Context cancellation завершает ожидание/backoff; APIError не содержит credentials.
SDK не генерирует новый ключ автоматически при повторе пользовательского намерения.

```go
ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
defer cancel()
api, err := backend.NewAPI(backend.APIConfig{
    Endpoint: "https://northbound.lab.example", Credential: tokenFromPrivateStore,
    MaxRetries: 2,
})
if err != nil { return err }
// Сохранить key вместе с исходным business request до первого вызова.
key, err := backend.NewIdempotencyKey()
if err != nil { return err }
receipt, err := api.SendMessage(ctx, "prj_lab", backend.SendRequest{
    ApplicationID: "app_lab", Target: backend.Target{InstallationID: installationID},
    Notification: backend.Notification{Title: "Synthetic test"},
    Data: map[string]string{"case": "physical-e2e"}, TTLSeconds: 300, Priority: "normal",
}, key)
if err != nil { return err } // uncertain: retry same key/body, not another send
status, err := api.MessageStatus(ctx, "prj_lab", receipt.Results[0].MessageID)
```

## Quick Start и совместное развёртывание

**Подготовка, не разрешение на production apply/flash.** Новая изолированная PostgreSQL17,
NATS/JetStream и TLS edges по существующему deployment contract. Для текущего VPS/Redmi
автоматического обновления нет. Проверить gates перед любым физическим запуском.

1. `go build -o build/product/northbound/ ./cmd/api ./cmd/outbox ./cmd/pushctl ./cmd/reference-backend`.
2. `build/product/northbound/pushctl reference-init --out /absolute/NEW-private-directory`.
   Directory0700/files0600; команда не печатает secrets и не заменяет существующие файлы.
   Это новые лабораторные backend secrets, не замена ключа Redmi.
3. На **новой disposable БД** штатным механизмом применить migration1..13 один раз,
   `ON_ERROR_STOP=1`. Для upgrade12→13 сначала consistent backup и targeted qualification.
   Миграция13 transactional; не применять повторно как idempotent shell action.
4. Запустить API с прежними M2/NATS settings и явно loopback HTTP_ADDR. Пример файлов:

```sh
export HTTP_ADDR=127.0.0.1:8088
export PRODUCT_ENROLLMENT_ENABLED=true NORTHBOUND_ENABLED=true
export PRODUCT_ADMIN_TOKEN_FILE=/absolute/NEW-private-directory/admin-token
export NORTHBOUND_WEBHOOK_MASTER_KEY_FILE=/absolute/NEW-private-directory/webhook-master-key
# DATABASE_URL и NATS_URL — из существующего private runtime configuration, не CLI args.
./build/product/northbound/api
```

5. Backend HTTPS edge доступен только доверенной backend/admin сети/source с Bearer auth,
   Northbound listener остаётся loopback. Не публиковать весь router: legacy/admin/metrics
   не должны оказаться на public device edge. Device edge сохраняет exact V2 path и
   добавляет только POST `/v3/enrollment/challenge`, `/v3/enrollment/complete` для Core;
   v4 aliases необязательны. Existing TLS/source/security gates сохраняются.
6. Настроить reference backend (ниже placeholders заменяются реальными absolute paths,
   certificate fingerprint APK и разрешёнными лабораторными origins):

```sh
export REF_SYSTEM_PUSH_ORIGIN=https://northbound.lab.example
export REF_PROJECT_ID=prj_lab REF_APPLICATION_ID=app_lab
export REF_PACKAGE_NAME=com.pushservice.p5e2e
export REF_SIGNING_CERT_SHA256=ACTUAL_APK_SIGNER_SHA256
export REF_PUBLIC_GRANT_URL=https://app-backend.lab.example/enrollment/grant
export REF_ISSUER_KEY_FILE=/absolute/NEW-private-directory/issuer.pem
export REF_APP_SESSION_TOKEN_FILE=/absolute/NEW-private-directory/app-session-token
export REF_SERVICE_TOKEN_FILE=/absolute/NEW-private-directory/service-token
export REF_ADMIN_TOKEN_FILE=/absolute/NEW-private-directory/admin-token
export REF_WEBHOOK_SECRET_FILE=/absolute/NEW-private-directory/webhook-secret
export REF_EVENT_INBOX=/absolute/NEW-private-event-directory/events.json
export REF_HTTP_ADDR=127.0.0.1:9443
export REF_TLS_CERT=/absolute/fullchain.pem REF_TLS_KEY=/absolute/private-key.pem
export REF_PUBLIC_CONFIG_OUT=/absolute/NEW-output/system-push.json
# Optional public, verified HTTPS443 webhook; omit if route not qualified:
export REF_WEBHOOK_URL=https://app-backend.lab.example/webhooks/delivery
./build/product/northbound/reference-backend --bootstrap
```

Bootstrap использует typed API для проекта/приложения/credential/webhook с постоянными
ключами; изменённые параметры конфликтуют409. Он не вводит Device ID/sequence. После
первого экспорта unset REF_PUBLIC_CONFIG_OUT (exclusive create) и после bootstrap
убрать REF_ADMIN_TOKEN_FILE; обычный restart без --bootstrap. Сохранить issuer/session/
service/webhook/master files. Reference session — заранее авторизованный лабораторный
клиент, не универсальный production IAM; заменить на приложение-специфичный authorizer.
Account→installation ownership/logout policy остаётся обязанностью app backend.

7. Включить сгенерированный public JSON в **существующий** Lab/SDK Gradle integration,
   сопоставить actual package/signer. Lab37 поддерживает явный ввод app session credential;
   не встраивать private backend credential или issuer. Core origin берётся из доверенной
   firmware configuration, не JSON. Нужна firmware API3; нынешний Redmi API2 не обновляется
   этим серверным блоком. Нельзя автоматически восстановить старый allocator.

Пример HTTP отправки: приватный header file0600 содержит строку Authorization, не
помещать token в аргументы процесса/history. `message.json` — публичный synthetic payload.

```sh
curl --fail-with-body --proto '=https' --tlsv1.2 \
  --header @/absolute/private-authorization-header \
  --header 'Content-Type: application/json' --header 'Idempotency-Key: physical_case_001' \
  --data-binary @/absolute/message.json \
  https://northbound.lab.example/v4/projects/prj_lab/messages
curl --fail-with-body --proto '=https' --header @/absolute/private-authorization-header \
  https://northbound.lab.example/v4/projects/prj_lab/messages/MESSAGE_ID
```

Получить config: GET `P/applications/app_lab/config` через application.read credential.
Grant: Android SDK вызывает `/enrollment/grant` reference backend с app-session Bearer
и `{request_id,request_digest}`; backend возвращает SignedGrant, Core выполняет proof.
Application backend хранит installation address после успешной регистрации отдельно от
user identity. Никто на backend не должен вручную читать NATS/sequence/device keys.

## Миграция, rollback и сохранение данных

Migration13 добавляет product tables/индексы и grant_endpoint; не переписывает native
messages/deliveries/outbox/devices/counters. Qualification проверяет upgrade с seeded
историей, constraints, filenode и injected DDL rollback. Helper CreateMessageTx сохраняет
прежние atomic SQL inserts, проверяется существующей M2 PG regression.

Rollback приложения: убрать новые private routes/отключить NORTHBOUND_ENABLED, вернуть
предыдущий artifact; оставить PRODUCT_ENROLLMENT_ENABLED и HTTP_ADDR loopback/private.
Сохранить nb tables, keys и journals. Если scheduled/webhook work уже принято, сначала
остановить новые admissions и согласованно drain/preserve pending work; отключение worker
не означает отмену обещанной операции. Не DROP tables после трафика, не уменьшать sequence,
не восстанавливать частичный metadata backup поверх живого allocator. До первого трафика
неуспешная migration откатывается самой транзакцией; после commit/traffic — forward fix
или согласованное восстановление consistent whole baseline. Никакого автоматического
rollback production этот блок не выполнял.

## Verification scope и физическая приёмка

Локальные suites: Go/race/M2 regression; PostgreSQL17 schema13/migration rollback;
43 route success + failure/isolation/idempotency/concurrency/resource/lifecycle;
OpenAPI validator и JSON Schema фактических ответов; real local TLS webhook retry/
SSRF rebinding/lease fences; reference backend→grant→V2 auth→host model fsynced inbox→
Device ACK→подписанные webhook observations. В joint test outbox использует direct
local handoff adapter: это **не** JetStream runtime participation proof.

Физический план после отдельного разрешения:

1. Выделенный API3 device/baseline, source-to-runtime provenance, signer comparison,
   сохранение старых Redmi keys/data. Применимые gates должны разрешать этот scope.
2. В Lab Status read-only: API3, signer/config/provider, registration state; никаких
   startup registration/listener/ACK мутаций. Явная product registration через backend.
3. Проверить потерю completion response/restart/replay на лабораторной identity без
   нового ключа; lost binding/unknown allocator должен fail RECOVERY_REQUIRED.
4. Явный listener, single synthetic send; сопоставить message/installation IDs, durable
   message/outbox, actual V2 session, native sequence/write count, durable Android inbox
   перед Device ACK, terminal acknowledged. Не брать server acceptance за delivery.
5. Отдельно pending read/local App ACK и limitation correlation; сервер App ACK unsupported.
6. Bounded batch/topic/scheduled/collapse, revoke/rotate и подписанные повторные webhooks;
   проверить isolation, quotas и неизменность посторонних ресурсов. Без fault injection,
   flash или production migration вне отдельного разрешения.

Решение: **GO для изолированного функционального host integration**, при локальных
PASS; **NO-GO для безусловного физического/product deployment** до совместимого API3
baseline, provenance и применимых security gates. AT-4.1c BLOCKED, VCG-002/003/006 и
B-001 не закрываются этими функциональными тестами. Independent acceptance не выполнена.
Power/radio/Doze/interoperability/crash/security qualification не заявляются.

### Дополнение локальной NATS qualification — 2026-12-03

Шесть ранее пропущенных existing NATS integration tests выполнены с race detector на
изолированном loopback NATS2.11.10/JetStream: exit0,6 PASS/0 SKIP; broker shutdown0,
listener closed. Это дополнительные broker publish/consumer/routing/handoff/model
failover evidence, не изменение topology прежнего direct-handoff joint experiment.
Совокупно в двух отдельных запусках122+6 PASS; только F26/F28 остаются deferred.
Current evidence/index и неизменные physical/security gates: context/EVIDENCE.md.
LOCAL FUNCTIONAL PASS усилен; CONDITIONAL GO/NO-GO physical rollout boundaries прежние.

### Integrated product qualification: подготовленный deployment baseline

Основной `TestIntegratedProductJetStreamCLI` теперь использует **реальный JetStream
FileStorage**, actual PostgreSQL17 и existing M2 consumer/dispatcher, без direct-handoff
adapter. Запускаются compiled `pushctl reference-init` и отдельный compiled HTTPS
`reference-backend --bootstrap`; API/Gateway — реальные in-process handlers на TLS
fixture. V2 client и fsynced inbox — **host model**, не физический Android. Webhook
TLS/DNS dial fixture остаётся package-private test seam; production SSRF policy не
ослаблена и private webhook destination не разрешён.

Проверяются grant/receipt replay, uncertain send replay, broker persistence/correlation,
Device ACK, 30s ACK timeout/повтор, fsynced host dedup, attempt_count1→2, TTL без write,
30s post-ACK с7 реальными reaper passes каждые5s и signed webhook в durable reference
inbox; сохраняются safe DB/outbox/consumer snapshots. Этот тест не превращает предыдущий
historical direct-handoff run в broker E2E evidence: это отдельный новый запуск.

Новый lab overlay **подготовлен, не применён**:
`deployment/server/compose.product-lab.yaml` + `Caddyfile.product-lab`. Он переиспользует
основной compose/Dockerfile и migrations directory1–13, создаёт отдельный project и
volumes. Only host publish127.0.0.1:18088→Caddy80; DB/NATS/gateways не публикуются.
Internal HTTP_ADDR принудительно:8080 независимо от host HTTP_ADDR; secret mounts read-only,
owner UID/GID обязателен и non-root. Healthcheck читает существующий admin file и
передаёт header через stdin curl (не argv); unauthenticated /healthz остаётся401,
а не открывается для обхода проверки. Caddy пропускает exact GET V2, exact POST v3 enrollment
и loopback backend `/v4/*`; admin-v3/legacy/metrics/default404. Scoped auth остаётся в API.
Реальный Caddy route fixture проверен отдельно; Docker daemon локально отсутствует,
поэтому **container image build/start — NOT VERIFIED**, compose parse/assertions — PASS.

После отдельного разрешения на **новый изолированный** runtime baseline:

1. Existing approved deployment/image/provenance prerequisites, новый namespace/volumes,
   новый private DB secret; не использовать recovery image d369968 как новое приложение.
   Не применять этот overlay к текущему production project. Сохранить существующие TLS,
   DNS, source allowlist и другие сервисы; публичный Northbound не открывать.
2. Сгенерировать новые backend secrets `pushctl reference-init --out NEW_PRIVATE_DIR`.
   В private env-file0600 задать POSTGRES_PASSWORD/DATABASE_URL без печати/CLI arguments.
   UID/GID должны совпадать с владельцем600 secret files; не chmod644 для обхода permissions.
3. Пример **предлагаемых** команд (не исполненных этим блоком):

```sh
export PRODUCT_LAB_UID="$(id -u)" PRODUCT_LAB_GID="$(id -g)"
export PRODUCT_LAB_SECRETS_DIR=/absolute/NEW-private-directory
export PUSH_IMAGE=push-service:QUALIFIED_SOURCE_CHECKPOINT
# Private env file contains new isolated DB values, no inherited production credentials.
docker compose --project-name system-push-product-lab \
  --env-file /absolute/private-product-lab.env \
  -f deployment/server/compose.yaml -f deployment/server/compose.product-lab.yaml config --quiet
# STOP: runtime application requires separate operator authorization.
docker compose --project-name system-push-product-lab \
  --env-file /absolute/private-product-lab.env \
  -f deployment/server/compose.yaml -f deployment/server/compose.product-lab.yaml up -d --build
```

Fresh-volume init applies1–13; never point at existing production DB/volumes. Before an
actual image launch verify source checkpoint, image build result and secret-file readability
in non-root context. `config --quiet` avoids printing real DB credentials. Existing edge
would require an explicitly authorized upstream change to this **new** loopback listener
and the two enrollment POST routes; preserve its TLS/source restrictions. No DNS/firewall
re-audit/change was performed for this preparation.

4. Reference backend uses ready host binary/private files/TLS and trusted backend-only
   access to `/v4`. Use the Quick Start above; actual package certificate must replace
   synthetic64a from the automated host fixture. Never ship fixture JSON or test CA as
   physical application configuration. Existing Lab37 APK signer/runtime Java sources
   are checked against prior qualified artifacts/Soong SDK sources.
5. Rollback lab: `docker compose` with the **same explicit project/files/env-file** `stop`;
   preserve volumes, DB state, private secrets, device journal and evidence. No `down -v`,
   fresh-reset script, key replacement or sequence decrement.

### Решение по historical Redmi identity

Фактический API3 Core `ProductEnrollmentController.prepare` требует known provider server
generation для assigned identity; orphan/historical state и неизвестный allocator fail
`RECOVERY_REQUIRED`. Сервер additionally validates generation/assigned ID/key binding.
У нынешнего Redmi исторические ключ/inbox/provisioning сохраняются; новая firmware/API3
**не делает этот state fresh**. Новый project/application/переустановка APK не создают
безопасно новый device stream. SQLite inboxMAX не ограничивает все прежние allocations;
произвольное next_sequence или sequence epoch не допускаются.

В текущей реализации **нет штатного неразрушающего same-device product enrollment
migration** из этого неизвестного исторического state. Metadata SQL без доказанного
bound и доверенного generation adoption этого не решает. Current Redmi physical
registration — **NO-GO**. Поддерживаемый следующий сценарий — отдельно разрешённый
совместимый API3 device baseline с **доказанной fresh product identity**, сохраняющий
нынешний Redmi нетронутым. Для использования именно нынешнего Redmi нужен отдельный
архитектурно согласованный recovery contract и qualification либо полное достоверное
состояние прежней identity/allocator и поддерживаемое adoption; не новая серия shell probes.
API/crypto/permission gates и запрет удаления ключей не обходятся ради этого перехода.
Полный firmware ZIP, даже успешно собранный, является build candidate, а не boot/OTA/
Keystore/data-retention/physical security acceptance. См. итоговый integrated report.

Фактическая full firmware попытка2026-12-03: `m -j8 bacon` **exit1**, unchanged
`fuzzer_bindings_check` **exit1** — missing `system_push` registry entry. Предложение
Java `EXCEPTION_NO_FUZZER` отклонено automatic approval review как неразрешённое
снижение security-test coverage; изменение не выполнено, sepolicy ff493414b clean.
Полный installable API3 ZIP не квалифицирован; обходной target/skip flags не применяются.
Итог integrated qualification (internal evidence excluded; see root LIMITATIONS.md): host PASS,
firmware BLOCKED, физическая приёмка текущего Redmi NO-GO. Требуется отдельное решение
по fuzz coverage/Java policy exception; это не закрывает независимые security gates.

Уточнение 2026-12-04: Java policy exception / EXCEPTION_NO_FUZZER не разрешены;
требуется работоспособная штатная fuzzing integration. Firmware остаётся BLOCKED.
