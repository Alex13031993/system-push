<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](northbound-v4.en.md) | [Русский](northbound-v4.md)

# Northbound v4 and Go Backend SDK

Status: local engineering implementation dated 2026-12-03, original baseline
pushService `060eaf4`, AOSP `a24f6e7e8594`. This document describes the implementation and
test procedure; it does not close independent security gates or replace
[normative delivery contracts](m2-5-delivery-reliability.en.md),
verification policy (internal evidence excluded; see root LIMITATIONS.md),
[open decisions](governance/open-architecture-decisions.en.md).

## Components and Boundaries

`internal/northbound` implements v4 admission, the catalogue, scoped credentials,
transactional operations, scheduling, and signed webhooks. `sdk/backend` is a public
Go package; it does not import private runtime packages. `cmd/reference-backend` is a
buildable HTTPS backend with a grant issuer, sending, status, and a durable webhook inbox.
`cmd/pushctl` generates a private bootstrap bundle and the public specification.
[OpenAPI 3.1](openapi/northbound-v4.json) is built from the actual route catalogue and
public DTOs; a snapshot test checks drift. SDKs for other languages are not qualified.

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

Android SDK/Core and the V2 wire are unchanged in this work. `system-push.json`, the Native provider,
the Core journal, and standard non-exportable key management are described in the
SDK guide (internal evidence excluded; see root LIMITATIONS.md). Application backend grants/credentials never enter
the APK. Registration does not attest to firmware or user integrity.

## Actual Route Map

Below, `P=/v4/projects/{project}`. All mutations except cryptographic enrollment
require `Idempotency-Key`; GET is read-only. `Authorization: Bearer` is required,
except for enrollment with grant+device proof and public `GET /v4/openapi.json`.

| Method/path | Purpose / capability |
|---|---|
| POST, GET `/v4/projects` | create / list; private root admin |
| GET, PUT `P` | project.read / project.manage; quotas, active |
| POST `P/grant-issuer` | project.manage; replace verifier, not device key |
| GET, POST `P/applications` | application.read / application.manage |
| GET, PUT `P/applications/{application}` | read / active or revoked |
| GET, PUT `P/applications/{application}/config` | public config / change grant endpoint |
| GET, POST `P/credentials` | credential.manage; hash-only credential |
| POST `P/credentials/{credential}/rotate` | create new ID/hash and atomically revoke the old one |
| DELETE `P/credentials/{credential}` | revocation by a separate manager |
| GET `P/installations` and `P/installations/{installation}` | installation.read |
| DELETE `P/installations/{installation}` | installation.manage; revocation and terminal failure of pending work |
| POST `P/messages` | message.send; one target or bounded fanout; 202 |
| POST `P/messages:batch` | message.send; per-entry results; 200 |
| GET `P/messages` and `P/messages/{message}` | message.read; safe status |
| DELETE `P/messages/{message}` | message.send; cancel scheduled only |
| GET `P/operations/{operation}` | original result with matching scope/capability |
| GET, POST `P/topics`, `P/groups` | topic.read / topic.manage |
| DELETE `P/topics/{topic}`, `P/groups/{group}` | disable recipient |
| GET, PUT, DELETE `P/topics/{topic}/members`, `P/groups/{group}/members` | read / add / remove |
| GET, POST `P/webhooks` | webhook.read / webhook.manage |
| PUT, DELETE `P/webhooks/{webhook}` | change URL/secret (version++) / revoke |
| GET `P/webhooks/{webhook}/deliveries` | webhook.read; leased attempt accounting |
| GET `P/events` | event.read; delivery observations |
| GET `P/audit` | project.manage; mutations, actor/operation |
| POST `/v4/enrollment/challenge`, `/v4/enrollment/complete` | aliases of the existing v3 grant+proof flow |

43 business routes + 2 enrollment aliases; the OpenAPI endpoint is separate.
Existing v1/v3 are retained. Old v3 service credentials do not become v4
credentials; reuse of their hash is rejected. Legacy/admin routes remain private.

List API: keyset `limit=1..100` (default50), opaque `cursor`, `status`. Lists
other than projects/audit support `application_id`; events additionally support `message_id`.
`status` means entity state, event type for events, and action for audit.
Unknown/duplicate/unsupported query parameters are rejected with 400. A cursor is
an ID-based slice, not a consistent snapshot or a strict chronological journal; new UUIDs before the
cursor may be absent from continued pagination. To observe a specific delivery,
use MessageStatus / Events with message_id and retain event IDs.

## Authorization, Lifecycle, and Uncertain Outcomes

Credentials contain capabilities from the actual allowlist in `model.go` and
project scope, optionally application scope. Delegation cannot broaden the caller's permissions.
An application credential cannot change project settings/issuer or immutable package/cert.
Ordinary DTOs contain no Device ID, keys, sequence, or gateway/session IDs. Root admin
is handled separately; do not give it to an application or reference app session.

The client generates a random token locally; the API accepts SHA256 and stores only the hash.
`NewServiceCredential()` returns token/hash; store the token in secret storage.
Rotation requires a separate manager credential: one transaction creates a new
credential and revokes the old one. The response contains the new ID, not the token. The old manager scope
cannot be bypassed by operation replay. Self-revocation/self-rotation are rejected with 409 to avoid losing
access to uncertain-result recovery. Issuer rotation invalidates all grants from the old issuer, including repeated completion
after a lost response. An already committed binding is retained; Core can finish using its locally saved receipt
without a new HTTP commit. Before rotation, wait for pending receipts;
if the response is lost and no local receipt exists, automatic recovery with the old grant
is unsupported and fails closed. This is a lifecycle limitation, not a reason to weaken signature verification.

Each mutation is serialized by the project advisory lock and stores a canonical request hash,
the route **with specific IDs**, application scope, HTTP status, and immutable response in
`nb_operations`. Repeating the same operation with the same key/body returns the same result;
a changed body yields 409. A new intent requires a new key. On timeout/lost response,
repeat **the same** request; do not issue a new key. Once operation_id is received, its result can be
read; before receiving the ID, recovery uses a repeat of the original request.
Idempotency applies to durable admission, not exactly-once side effects.

Project disable prohibits new operations/enrollment by ordinary credentials; previously
prepared M2 transport work may finish. This is an admission gate, not a promise to
retract an already written message. Application revoke additionally revokes installations,
app-scoped credentials, and webhooks, and fails pending delivery/scheduled state.
An in-flight socket/HTTP write cannot be revoked retrospectively. Reactivating an application does not
revive old credentials/installations. Installation revoke does not change the device key.
Audit records successful new mutations, not every GET/denied request.

## Messaging, Batch, Scheduling, and Collapse

There is exactly one target: installation_id, topic_id, or group_id, within one application.
Subscribers are snapshotted at acceptance. Membership changes after acceptance do not change
already accepted message IDs. Batch ≤ 100 input entries; at most 100 recipients across the entire
operation. Results contain the input index and one message_id per accepted recipient.
An invalid individual batch entry returns an error; valid entries are saved in the same
transaction. `failed_count` counts invalid input entries; `accepted_count` counts recipients.
An overall fanout/quota/body limit violation or database error rolls back the entire mutation.
Single target errors are HTTP errors, not hidden accepted results. An empty group yields 422.

Payload: notification(title/body/channel_id), data string→string; TTL 1..2419200 seconds,
priority normal/high. Maximum payload 12288 bytes includes JSON encoding of notification/data.
Priority is passed to the existing engine; it is not an SLA or an ordering guarantee.

`scheduled_at`: RFC3339, up to 30 days ahead.
The effective `scheduled_at` is no earlier than admission; TTL is measured from that time.
Before due time, only a product durable row is created; there is no M2 sequence/outbox.
The scheduler atomically creates native message/delivery/outbox. Late activation does not
extend TTL. An expired scheduled row becomes expired without transport. A collapse key
cancels only still-scheduled rows for the same project/app/installation/key. Already enqueued
messages are not retracted. DELETE message is allowed only for scheduled messages; cancellation of durable transport
cannot be promised. The scheduler does not change retry policy/heartbeat/sequence allocation.

## Trustworthy Observability

| Field/event | What Is Actually Established |
|---|---|
| accepted_at / server.accepted | product admission transaction |
| enqueued / outbox.enqueued | native message/delivery/outbox durable rows |
| prepared / delivery.prepared | a sequence is allocated in the native row; the counter itself is not exposed |
| preparation_observed_at | time of first **observation**, not the exact allocation timestamp |
| successful_write_observed / transport.write_observed | M2 attempt_count>0; successful transport write accounting |
| attempt_count / last_write_at | actual native attempt_count / last_attempt_at |
| device_acknowledged_at / device.acknowledged | durable server Device ACK |
| retry / delivery.retry_observed | DB ACK-timeout authority; observation of repeated writes |
| expired / failed | terminal native/product state, not delivery success |
| app_ack="unsupported" | no server-side App ACK evidence |

Webhook `first_write_at` is optional: it is emitted only on an observation with native attempt_count=1,
as the actual `last_attempt_at`. `sent_at` means preparation and is not used as a
write timestamp. When count>1, the exact first-write time is not retained in the native schema, so the field
is absent; a previous immutable write-event may contain an earlier confirmed timestamp.
The attempt count and timestamps of each new event are read in one SQL snapshot.

Events are transactionally persisted **polling observations**: multiple writes may
coalesce; at most 4 retry snapshots/message. This is not a complete per-attempt telemetry stream.
A webhook may arrive late, repeatedly, or out of order. Use stable event_id and
timestamps, not HTTP order. `server.accepted` does not mean preparation, transport write,
or Device ACK. A failed write does not increment the successful-attempt count. G3/G4 ambiguity
remains as specified by M2. ACK/expiry terminality and stale-work fencing are not rewritten.

The public Android pending API returns payload without an authoritative message ID; a callback ID
does not establish correlation with the payload. This SDK version adds neither a workaround getter
nor a server App ACK endpoint. The minimum future compatible change is an owned inbox
record `{message_id,payload}` under existing caller isolation; this requires separate
qualification of open gates. Remote proof of App ACK would additionally require
authenticated wire reporting, which does not currently exist. The Lab's local App ACK
can be observed separately, but must not be declared server-confirmed.

## Resource Controls

| Resource | Actual Bound |
|---|---|
| HTTP request / headers | 64KiB body, 16KiB server headers |
| Handler concurrency / deadline | 32, context10s; read5s/write10s |
| Peer limiter | 1000/min, map≤1024 peers; trusted direct peer, XFF is not accepted |
| Project / credential rates | 600/min /120/min, fixed windows in the database |
| Batch / total fanout / member change | 100 /100 /100 |
| Payload / page | 12KiB /100 (default50) |
| Projects / apps / credentials / topics | 100 global /100 each per project; revoked rows also count |
| Members / webhooks / installations | 100/topic; 5 retained hooks/project; 1000 active installations/project;10000 retained enrollment requests/project |
| Messages | default1000/UTC day, retained10000; configurable upper10000/100000 |
| Operations | 200000 retained/project, then fail closed429 |
| Schedule horizon / scheduler batch | 30days /100 per tick |
| Webhook |4 concurrent,20 per drain;5s attempt;≤5 claimed attempts,24h total; lease30s |
| Reference backend |16 concurrent,120/min,15s context; event inbox≤4096/1MiB |
| SDK |15s default timeout (1ms..1min),0..3 retries default0,1MiB response |

Retained quotas limit further growth; there is no automatic history deletion.
A full quota requires a separately authorized retention policy/operation, not
silent eviction of idempotency evidence. These parameters are engineering bounds, not a benchmark or
production capacity qualification. The project lock may limit throughput. Behind a
proxy, the peer limiter is shared; do not trust arbitrary X-Forwarded-For. Existing device
transport/outbox resource policies are retained. Legacy v1/v3 do not become public.

## Webhooks

Create/update accepts a fresh 32-byte base64url secret. The API does not return it; in the database it uses
AES256-GCM with a master key and project:hookID as scope AAD. Store the master separately and retain it
across restarts; replacement without ciphertext migration is not supported rotation.
Subscription events are created only for a subscription active when the event is recorded;
there is no retrospective delivery. Update changes the key for subsequent attempts, including pending
old events: coordinated receiver rotation is needed before PUT; account for key_version.

All outgoing requests: HTTPS/443, normal hostname/chain verification; no proxy,
redirect, URL credentials/query/fragment. At creation and each attempt, all
DNS addresses (≤16) are rechecked: loopback/private/linklocal/CGNAT/special are prohibited. Dial is pinned
to a verified IP while retaining the TLS hostname. An internal webhook destination on the LAN is not
allowed: the laboratory reference webhook requires an allowed public HTTPS destination
or an exclusively in-process test fixture, as in the joint test; there is no production bypass flag.

The stable event body is stored in PostgreSQL. The task is leased/fenced; a crash consumes a claimed
attempt; a repeat is possible if the HTTP response is lost after acceptance. The receiver checks
`X-System-Push-Timestamp`, `X-System-Push-Signature`, `X-System-Push-Key-Version`
using `backend.VerifyWebhook(secret, headers, body, now)` and deduplicates event_id.
The signature is HMAC-SHA256(timestamp + "." + body), freshness±5min; synchronize clocks.
The reference inbox uses atomic fsync+rename+directory sync; a changed body for the same ID
is rejected. This is a single-process event inbox, not an Android inbox or business exactly-once.
The webhook worker is separate from the scheduler/Delivery Engine; HTTP does not run inside an M2 transaction.

## Public Go API

Import `pushservice/sdk/backend` (module source pinning is needed until a version is published).
`NewAPI(APIConfig{Endpoint,Credential,Timeout,MaxRetries,HTTP})` requires an HTTPS origin,
disables redirects, and rejects explicit InsecureSkipVerify in the standard transport.
A supplied custom RoundTripper is the integrator's trusted responsibility.

Methods: Create/Get/List/SetProject; Create/Get/ListApplication, SetApplicationStatus,
Configuration, SetConfiguration, RotateGrantIssuer; Create/List/Rotate/RevokeCredential;
SendMessage, SendBatch, MessageStatus, ListMessages, CancelMessage, Operation;
Get/List/RevokeInstallation; Create/List/DeleteTopic and ChangeMembers/ListMembers
(`group=true` for groups); Create/Update/List/DeleteWebhook, WebhookDeliveries, Events,
Audit. All use context.Context and structured `*APIError` (HTTPStatus/Code/Retryable/RequestID).
Enrollment: GrantIssuer.Issue, ParseIssuerKey, PublicKeyBase64, GrantHandler with an application
IAM callback. The old Client remains v3 compatibility; new applications use API.

Retry occurs only for transport uncertainty/structured retryable error, with the same
encoded body and key; redirects and arbitrary proxy error bodies are not converted into success.
Context cancellation ends waiting/backoff; APIError contains no credentials.
The SDK does not automatically generate a new key when repeating user intent.

```go
ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
defer cancel()
api, err := backend.NewAPI(backend.APIConfig{
    Endpoint: "https://northbound.lab.example", Credential: tokenFromPrivateStore,
    MaxRetries: 2,
})
if err != nil { return err }
// Save the key with the original business request before the first call.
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

## Quick Start and Joint Deployment

**Preparation, not authorization for production apply/flash.** New isolated PostgreSQL 17,
NATS/JetStream, and TLS edges under the existing deployment contract. There is no
automatic upgrade for the current VPS/Redmi. Check gates before any physical run.

1. `go build -o build/product/northbound/ ./cmd/api ./cmd/outbox ./cmd/pushctl ./cmd/reference-backend`.
2. `build/product/northbound/pushctl reference-init --out /absolute/NEW-private-directory`.
   Directory0700/files0600; the command does not print secrets or replace existing files.
   These are new laboratory backend secrets, not a replacement for the Redmi key.
3. On a **new disposable database**, apply migrations 1..13 once using the standard mechanism,
   `ON_ERROR_STOP=1`. For upgrade 12→13, first take a consistent backup and perform targeted qualification.
   Migration 13 is transactional; do not reapply it as an idempotent shell action.
4. Start the API with the previous M2/NATS settings and an explicitly loopback HTTP_ADDR. Example files:

```sh
export HTTP_ADDR=127.0.0.1:8088
export PRODUCT_ENROLLMENT_ENABLED=true NORTHBOUND_ENABLED=true
export PRODUCT_ADMIN_TOKEN_FILE=/absolute/NEW-private-directory/admin-token
export NORTHBOUND_WEBHOOK_MASTER_KEY_FILE=/absolute/NEW-private-directory/webhook-master-key
# DATABASE_URL and NATS_URL come from existing private runtime configuration, not CLI args.
./build/product/northbound/api
```

5. The backend HTTPS edge is accessible only from the trusted backend/admin network/source with Bearer auth;
   the Northbound listener remains loopback. Do not publish the entire router: legacy/admin/metrics
   must not reach the public device edge. The device edge retains the exact V2 path and
   adds only POST `/v3/enrollment/challenge`, `/v3/enrollment/complete` for Core;
   v4 aliases are optional. Existing TLS/source/security gates remain.
6. Configure the reference backend (replace the placeholders below with actual absolute paths,
   the APK certificate fingerprint, and allowed laboratory origins):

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

Bootstrap uses the typed API for project/application/credential/webhook with persistent
keys; changed parameters conflict with 409. It does not introduce Device ID/sequence. After the
first export, unset REF_PUBLIC_CONFIG_OUT (exclusive create), and after bootstrap
remove REF_ADMIN_TOKEN_FILE; normal restart is without --bootstrap. Retain issuer/session/
service/webhook/master files. The reference session is a preauthorized laboratory
client, not general production IAM; replace it with an application-specific authorizer.
Account→installation ownership/logout policy remains the app backend's responsibility.

7. Include the generated public JSON in the **existing** Lab/SDK Gradle integration,
   matching the actual package/signer. Lab37 supports explicit entry of the app session credential;
   do not embed a private backend credential or issuer. Core origin comes from trusted
   firmware configuration, not JSON. Firmware API3 is required; the current Redmi API2 is not upgraded
   by this server work. The old allocator cannot be restored automatically.

HTTP send example: a private header file0600 contains the Authorization line; do not
place the token in process arguments/history. `message.json` is a public synthetic payload.

```sh
curl --fail-with-body --proto '=https' --tlsv1.2 \
  --header @/absolute/private-authorization-header \
  --header 'Content-Type: application/json' --header 'Idempotency-Key: physical_case_001' \
  --data-binary @/absolute/message.json \
  https://northbound.lab.example/v4/projects/prj_lab/messages
curl --fail-with-body --proto '=https' --header @/absolute/private-authorization-header \
  https://northbound.lab.example/v4/projects/prj_lab/messages/MESSAGE_ID
```

Retrieve config: GET `P/applications/app_lab/config` using an application.read credential.
Grant: the Android SDK calls `/enrollment/grant` on the reference backend with app-session Bearer
and `{request_id,request_digest}`; the backend returns SignedGrant, and Core performs proof.
The application backend stores the installation address after successful registration separately from
user identity. Nobody on the backend should manually read NATS/sequence/device keys.

## Migration, Rollback, and Data Preservation

Migration 13 adds product tables/indexes and grant_endpoint; it does not rewrite native
messages/deliveries/outbox/devices/counters. Qualification checks upgrade with seeded
history, constraints, filenode, and injected DDL rollback. The CreateMessageTx helper preserves
the previous atomic SQL inserts and is checked by the existing M2 PG regression.

Application rollback: remove new private routes/disable NORTHBOUND_ENABLED, restore the
previous artifact; retain PRODUCT_ENROLLMENT_ENABLED and loopback/private HTTP_ADDR.
Preserve nb tables, keys, and journals. If scheduled/webhook work has already been accepted, first
stop new admissions and coordinate draining/preserving pending work; disabling a worker
does not cancel a promised operation. Do not DROP tables after traffic, decrement sequence,
or restore a partial metadata backup over a live allocator. Before first traffic,
a failed migration rolls itself back transactionally; after commit/traffic, use a forward fix
or coordinated restoration of a consistent whole baseline. This work performed no automatic
production rollback.

## Verification Scope and Physical Acceptance

Local suites: Go/race/M2 regression; PostgreSQL 17 schema13/migration rollback;
43 route success + failure/isolation/idempotency/concurrency/resource/lifecycle;
OpenAPI validator and JSON Schema of actual responses; real local TLS webhook retry/
SSRF rebinding/lease fences; reference backend→grant→V2 auth→host model fsynced inbox→
Device ACK→signed webhook observations. In the joint test, the outbox uses a direct
local handoff adapter: this is **not** proof of JetStream runtime participation.

Physical plan after separate authorization:

1. Dedicated API3 device/baseline, source-to-runtime provenance, signer comparison,
   preservation of old Redmi keys/data. Applicable gates must permit this scope.
2. In Lab Status, read-only: API3, signer/config/provider, registration state; no
   startup registration/listener/ACK mutations. Explicit product registration through the backend.
3. Check lost completion response/restart/replay on a laboratory identity without
   a new key; lost binding/unknown allocator must fail with RECOVERY_REQUIRED.
4. Explicit listener, single synthetic send; correlate message/installation IDs, durable
   message/outbox, actual V2 session, native sequence/write count, durable Android inbox
   before Device ACK, terminal acknowledged. Do not treat server acceptance as delivery.
5. Separately, pending read/local App ACK and the correlation limitation; server App ACK is unsupported.
6. Bounded batch/topic/scheduled/collapse, revoke/rotate, and signed repeated webhooks;
   check isolation, quotas, and that unrelated resources are unchanged. No fault injection,
   flash, or production migration without separate authorization.

Decision: **GO for isolated functional host integration**, with local
PASS; **NO-GO for unconditional physical/product deployment** until a compatible API3
baseline, provenance, and applicable security gates are available. AT-4.1c BLOCKED, VCG-002/003/006, and
B-001 are not closed by these functional tests. Independent acceptance has not been performed.
Power/radio/Doze/interoperability/crash/security qualification is not claimed.

### Additional Local NATS Qualification — 2026-12-03

Six previously skipped existing NATS integration tests were run with the race detector on
isolated loopback NATS 2.11.10/JetStream: exit 0, 6 PASS / 0 SKIP; broker shutdown 0,
listener closed. This is additional broker publish/consumer/routing/handoff/model
failover evidence, not a topology change to the earlier direct-handoff joint experiment.
Across two separate runs, 122+6 PASS in total; only F26/F28 remain deferred.
Current evidence/index and unchanged physical/security gates: context/EVIDENCE.md.
LOCAL FUNCTIONAL PASS is strengthened; CONDITIONAL GO/NO-GO physical rollout boundaries are unchanged.

### Integrated Product Qualification: Prepared Deployment Baseline

The main `TestIntegratedProductJetStreamCLI` now uses **real JetStream
FileStorage**, actual PostgreSQL 17, and the existing M2 consumer/dispatcher, without a direct-handoff
adapter. Compiled `pushctl reference-init` and a separate compiled HTTPS
`reference-backend --bootstrap` are launched; API/Gateway are real in-process handlers on a TLS
fixture. The V2 client and fsynced inbox are a **host model**, not physical Android. The webhook
TLS/DNS dial fixture remains a package-private test seam; production SSRF policy is not
weakened, and a private webhook destination is not permitted.

Checks cover grant/receipt replay, uncertain send replay, broker persistence/correlation,
Device ACK, 30s ACK timeout/retry, fsynced host dedup, attempt_count1→2, TTL without write,
30s post-ACK with 7 real reaper passes every 5s, and a signed webhook in the durable reference
inbox; safe DB/outbox/consumer snapshots are retained. This test does not turn the previous
historical direct-handoff run into broker E2E evidence: this is a separate new run.

The new lab overlay is **prepared, not applied**:
`deployment/server/compose.product-lab.yaml` + `Caddyfile.product-lab`. It reuses the
main compose/Dockerfile and migrations directory 1–13, and creates a separate project and
volumes. Only host publish 127.0.0.1:18088→Caddy80; DB/NATS/gateways are not published.
Internal HTTP_ADDR is forced to :8080 regardless of host HTTP_ADDR; secret mounts are read-only,
owner UID/GID is mandatory and non-root. The healthcheck reads the existing admin file and
passes the header through curl stdin (not argv); unauthenticated /healthz remains 401,
rather than being opened to bypass the check. Caddy permits exact GET V2, exact POST v3 enrollment,
and loopback backend `/v4/*`; admin-v3/legacy/metrics/default404. Scoped auth remains in the API.
The real Caddy route fixture was checked separately; the Docker daemon is absent locally,
so **container image build/start — NOT VERIFIED**, compose parse/assertions — PASS.

After separate authorization for a **new isolated** runtime baseline:

1. Existing approved deployment/image/provenance prerequisites, new namespace/volumes,
   new private DB secret; do not use recovery image d369968 as a new application.
   Do not apply this overlay to the current production project. Preserve existing TLS,
   DNS, source allowlist, and other services; do not open public Northbound access.
2. Generate new backend secrets with `pushctl reference-init --out NEW_PRIVATE_DIR`.
   Set POSTGRES_PASSWORD/DATABASE_URL in a private env-file0600 without printing/CLI arguments.
   UID/GID must match the owner of 600 secret files; do not chmod644 to bypass permissions.
3. Example **proposed** commands (not executed by this work):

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

Fresh-volume init applies 1–13; never point at existing production DB/volumes. Before an
actual image launch verify source checkpoint, image build result and secret-file readability
in non-root context. `config --quiet` avoids printing real DB credentials. Existing edge
would require an explicitly authorized upstream change to this **new** loopback listener
and the two enrollment POST routes; preserve its TLS/source restrictions. No DNS/firewall
re-audit/change was performed for this preparation.

4. Reference backend uses ready host binary/private files/TLS and trusted backend-only
   access to `/v4`. Use the Quick Start above; actual package certificate must replace
   synthetic 64a from the automated host fixture. Never ship fixture JSON or test CA as
   physical application configuration. Existing Lab37 APK signer/runtime Java sources
   are checked against prior qualified artifacts/Soong SDK sources.
5. Rollback lab: `docker compose` with the **same explicit project/files/env-file** `stop`;
   preserve volumes, DB state, private secrets, device journal and evidence. No `down -v`,
   fresh-reset script, key replacement or sequence decrement.

### Decision on Historical Redmi Identity

The actual API3 Core `ProductEnrollmentController.prepare` requires a known provider server
generation for an assigned identity; orphan/historical state and an unknown allocator fail with
`RECOVERY_REQUIRED`. The server additionally validates generation/assigned ID/key binding.
The current Redmi's historical key/inbox/provisioning are preserved; new firmware/API3
**does not make this state fresh**. A new project/application/APK reinstall does not safely create
a new device stream. SQLite inboxMAX does not bound all previous allocations;
arbitrary next_sequence or sequence epoch are not permitted.

The current implementation has **no standard nondestructive same-device product enrollment
migration** from this unknown historical state. Metadata SQL without an established
bound and trusted generation adoption does not solve this. Current Redmi physical
registration is **NO-GO**. The supported next scenario is a separately authorized
compatible API3 device baseline with a **proven fresh product identity**, leaving the
current Redmi untouched. Using this particular Redmi requires a separate
architecturally agreed recovery contract and qualification, or complete trustworthy
state of the previous identity/allocator and supported adoption; not another series of shell probes.
API/crypto/permission gates and the prohibition on key deletion are not bypassed for this transition.
A full firmware ZIP, even successfully built, is a build candidate, not boot/OTA/
Keystore/data-retention/physical security acceptance. See the final integrated report.

Actual full firmware attempt 2026-12-03: `m -j8 bacon` **exit1**, unchanged
`fuzzer_bindings_check` **exit1** — missing `system_push` registry entry. The proposed
Java `EXCEPTION_NO_FUZZER` was rejected by automatic approval review as an unauthorized
reduction in security-test coverage; the change was not made, sepolicy ff493414b clean.
A full installable API3 ZIP is not qualified; workaround targets/skip flags are not used.
Integrated qualification result (internal evidence excluded; see root LIMITATIONS.md): host PASS,
firmware BLOCKED, physical acceptance of the current Redmi NO-GO. A separate decision is needed
on fuzz coverage/Java policy exception; this does not close independent security gates.

Clarification 2026-12-04: Java policy exception / EXCEPTION_NO_FUZZER are not authorized;
working standard fuzzing integration is required. Firmware remains BLOCKED.
