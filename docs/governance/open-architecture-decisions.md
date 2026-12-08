<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](open-architecture-decisions.en.md) | [Русский](open-architecture-decisions.md)

# Open Architecture Decisions — Package B

Дата: 29.11.2026. B-001–B-013: **OPEN**. F2: **CLOSED** в принятом scope.
Package A разрешает регистрацию конфликтов, но не принятие решений Package B.
Отдельное принятие F2 пользователем в F2.10 не закрывает B-001–B-013.
Authority map (internal evidence excluded; see root LIMITATIONS.md) определяет полномочия.
Источники: reconciliation (internal evidence excluded; see root LIMITATIONS.md),
server audit (internal evidence excluded; see root LIMITATIONS.md),
Android audit (internal evidence excluded; see root LIMITATIONS.md).

Server source observations относятся к локальному HEAD `094a9b174e7a`;
Android — `frameworks/base ba00643cc518`. Аудиты имеют собственные baselines.
Прежний deployment DESTROYED, USER REPORTED. Source observation не описывает
текущий runtime. Incident review/recovery не выполнены. Запись инцидента
не является доказательством уязвимости System Push.

## B-001 — Delivery permission и public access policy

- Status: **OPEN**.
- Current contract: REQ-044 (internal evidence excluded; see root LIMITATIONS.md), [architecture](../architecture.md): signature/privileged delivery permission; INV-005 isolation.
- Observed implementation: AOSP USE_SYSTEM_PUSH normal; MANAGE_SYSTEM_PUSH signature; UID/package/cert checks существуют.
- Evidence: `$AOSP_ROOT/frameworks/base/core/res/AndroidManifest.xml:8868`, `AndroidCallerIdentityResolver.java:25`; Android audit §5/10.
- Possible consequences: Расширенный доступ к API; compatibility и threat-model impact.
- Required decision: Утвердить delivery/provisioning access policy и изменение requirement, если требуется.

## B-002 — Versioned wire, JSON/protobuf и envelope validation

- Status: **OPEN**.
- Current contract: [ADR-001](../adr/001-native-android-transport.md): protobuf frames; [device protocol](../device-protocol.md) описывает JSON transition.
- Observed implementation: JSON text push.v1.json/push.v2.json; notification/data вместо payload; нет exactly-one-envelope/EOF validation.
- Evidence: `internal/delivery/delivery.go:14`, `internal/devicegateway/handler.go:284`, `protocol/device.proto:57`; server audit §7/8/F4.
- Possible consequences: Несовместимый decoder/SDK; неоднозначная conformance schema; несогласованные request/frame limits.
- Required decision: Утвердить точную versioned wire schema, bounds и validation; при изменении ADR оформить supersession.

## B-003 — Offline bound-device fallback

- Status: **OPEN**.
- Current contract: [device protocol](../device-protocol.md): queued offline v2 может идти v1; REQ-037.
- Observed implementation: Production-wired DistributedDispatcher для bound device без owner возвращает ErrNoActiveGateway; DualDispatcher иной path.
- Evidence: `cmd/api/main.go:151`, `internal/delivery/distributed_dispatcher.go:72`; reconciliation C7.
- Possible consequences: Изменение route/availability semantics; нельзя менять stream после preparation.
- Required decision: Определить допустимый fallback и compatibility policy, не менять контракт по коду.

## B-004 — Resume cursor и ACK semantics

- Status: **OPEN**.
- Current contract: [device protocol](../device-protocol.md): last_acked_sequence; AOSP reference (internal evidence excluded; see root LIMITATIONS.md) описывает cursor restore.
- Observed implementation: AOSP передаёт 0; server принимает поле без resume replay; commit != server-observed ACK.
- Evidence: `$AOSP_ROOT/frameworks/base/services/core/java/com/android/server/push/PushTransportCore.java:60`, `internal/devicegateway/handler_v2.go:71`; server audit §7.
- Possible consequences: Нельзя обещать replay/cursor recovery на основании наличия поля.
- Required decision: Определить нормативную semantics, compatibility и связь с DB retry.

## B-005 — Message acceptance и delivery lookup

- Status: **OPEN**.
- Current contract: [API](../api.md): GET текущее состояние; [REQ-INT-011](../integration/northbound-api.md): delivery visibility.
- Observed implementation: GET читает messages.status, не deliveries.status.
- Evidence: `internal/httpapi/api.go:59`, `internal/postgres/repository.go:147`; server audit F3.
- Possible consequences: SDK может ошибочно представить acceptance как delivery confirmation.
- Required decision: Утвердить public lookup/status semantics и evolution path.

## B-006 — Idempotency mismatch/replay guarantee

- Status: **OPEN**.
- Current contract: [API](../api.md): повтор key/project возвращает исходное сообщение.
- Observed implementation: Validation и installation check до lookup; body fingerprint не сравнивается.
- Evidence: `internal/core/service.go:67`; server audit §10; reconciliation C12.
- Possible consequences: После изменения installation replay может вернуть ошибку; иной body получает старый result.
- Required decision: Утвердить mismatch policy и пределы replay guarantee.

## B-007 — TTL и physical-write residual windows

- Status: **OPEN**.
- Current contract: [Architecture invariant 4](../architecture.md): expired message не передаётся.
- Observed implementation: M2.5 допускает claim→terminal→write (G3) и write→crash→accounting (G4).
- Evidence: [M2.5](../m2-5-delivery-reliability.md), server audit §11; historical Design D.
- Possible consequences: Нельзя обещать ни одного write после expiry/ACK или точное accounting при crash.
- Required decision: Согласовать точку TTL validation и нормативные ограничения, не ослаблять invariant автоматически.

## B-008 — Provisioning, revoke, rotation и lifecycle vocabulary

- Status: **OPEN**.
- Current contract: Device identity (internal evidence excluded; see root LIMITATIONS.md): quarantined; rotation (internal evidence excluded; see root LIMITATIONS.md): SUSPENDED/ROTATING; trusted enrollment.
- Observed implementation: Android ingress/key/DE persistence есть; server register/activate/bind CLI и revoke primitive, end-to-end rotation/recovery неполны.
- Evidence: Android audit §3/10; server audit §4; reconciliation C18.
- Possible consequences: Недоверенный enrollment, stranded credentials, revoke действующей session не доказан.
- Required decision: Утвердить owner, lifecycle, rotation/revoke/reset/re-enrollment и incident credential handling.

## B-009 — Application identity lifecycle

- Status: **OPEN**.
- Current contract: [INV-005](../platform/invariants.md), [SDK caller identity](../integration/android-sdk.md).
- Observed implementation: UID/package/первый текущий signer; bindings по package name; multi-user/shared UID/reinstall/signing rotation не квалифицированы.
- Evidence: Android audit §10; `AndroidCallerIdentityResolver.java:25`; `PushManagerCore.java:15` в AOSP push package.
- Possible consequences: Cross-user ambiguity, потеря binding при reinstall/rotation, isolation regressions.
- Required decision: Утвердить identity model и qualification matrix без изменения isolation intent.

## B-010 — Canonical Android source и SDK/API distribution

- Status: **OPEN**.
- Current contract: [Public integration contracts](../integration/public-contracts.md), [SDK](../integration/android-sdk.md), backward compatibility.
- Observed implementation: Public flagged manager/signatures есть; released stubs/effective flag не проверены; overlay отличается от AOSP.
- Evidence: Android audit §2/3/5/6; reconciliation source baseline/C5/C6.
- Possible consequences: Ошибочная поставка overlay/SDK, incompatible apps/OEM integration.
- Required decision: Выбрать canonical source и supported API/version/capability/distribution policy.

## B-011 — APEX packaging и process isolation

- Status: **OPEN**.
- Current contract: Replaceable boundaries (internal evidence excluded; see root LIMITATIONS.md), INV-001/004/005; принятых APEX/IPC contracts нет.
- Observed implementation: target transport/inbox/identity client в system_server; target static monitor inversion CONFIRMED, runtime deadlock NOT VERIFIED.
- Evidence: AT-2–AT-3.3 record (internal evidence excluded; see root LIMITATIONS.md), Android audit §6–11; собственные named baselines сохранены.
- Proposed decision: [ADR-004](../adr/004-android-transport-security-boundary.md) **PROPOSED** C2+, dedicated package/UID/domain, S-owned keys/inbox/ownership, T outer carrier, S↔Server independently authenticated channel; malicious T in proposed scope.
- Possible consequences: fault/privilege boundary и новая crypto/IPC/recovery surface; local ACK permit не сдерживает malicious socket owner. Trusted crypto/critical decoding остаются в S TCB.
- Required decision: approve/reject architecture, authority/fencing/resource/compatibility requirements; final crypto не выбран. Nested TLS — candidate; SSLEngine/Conscrypt NOT VERIFIED; outer TLS OPEN; APEX DEFERRED, mandatory C1 отсутствует.
- Next proposed investigation: AT-4.1 (internal evidence excluded; see root LIMITATIONS.md), **NOT RUN**, только после отдельного разрешения. Architecture qualification NOT VERIFIED; запись не закрывает Package B.

## B-012 — Data schema upgrade/rollback

- Status: **OPEN**.
- Current contract: Evolution policy (internal evidence excluded; see root LIMITATIONS.md), durable state и compatibility requirements.
- Observed implementation: SQLite schema v1; onUpgrade throws; новый module/UID ownership не квалифицирован.
- Evidence: Android audit §6/10; AOSP `SQLiteSystemInbox.java:12` и `:41`.
- Possible consequences: Потеря доступа к inbox/key, incompatible rollback/data migration.
- Required decision: Утвердить storage ownership и versioned upgrade/downgrade/rollback contract.

## B-013 — Полнота approved specification baseline

- Status: **OPEN**.
- Current contract: Context invariant reference (internal evidence excluded; see root LIMITATIONS.md) упоминал specification v0.2.
- Observed implementation: Файл SYSTEM_PUSH_SPECIFICATION_v0.2_2026-09-20.md не найден в inventory; approval/content не подтверждены.
- Evidence: Reconciliation C17; historical roadmap содержит имя файла.
- Possible consequences: Реконструированная норма может быть ошибочно принята за approved requirement.
- Required decision: Установить доступность и approval спецификации либо утвердить явный canonical baseline.

## Correctness finding F2 — CLOSED

- Status: **CLOSED — technical correction and target database qualification**.
- Architecture decision / implementation / technical closure: **ACCEPTED** пользователем в F2.10.
- Current contract: [ADR-003](../adr/003-delivery-sequence-scopes.md), раздельные v1 installation / v2 device sequence scopes.
- Implementation: [000011](../../migrations/000011_delivery_sequence_scopes.sql); production Go predicates и allocation не менялись.
- Evidence: F2 record (internal evidence excluded; see root LIMITATIONS.md): F2.6 REPRODUCED на 16.15, F2.8 regression PASS на 16.15, F2.9 qualification PASS на 17.11; reported runs, raw logs NOT AVAILABLE.
- Private F2 commit: **COMPLETE**, `34c4fd49d07b23de4a068c0b6c8b7f19155c2bb0` (Git verified AT-3.4). Deployment: **NOT VERIFIED**.
- Production-scale locking / Android E2E / NATS runtime regression: **NOT VERIFIED**.

Историческая запись Package A: static finding CONFIRMED, reproduction NOT VERIFIED,
architecture decision OPEN. Эти статусы были верны для того аудита; исходные
исторические reports сохранены. Позднее F2.6 воспроизвела отклонение v2 preparation
старым installation index при совпадении независимо выделенных sequence.
Закрытие относится к исправлению и target DB qualification, не к действующему deployment.

## F2 follow-ups

### F2-FU-01 — Managed migration lifecycle

- Status: **OPEN**.
- Current contract: [ADR-003](../adr/003-delivery-sequence-scopes.md), evolution policy (internal evidence excluded; see root LIMITATIONS.md).
- Observed implementation / evidence: [list-migrations.sh](../../deployment/server/scripts/list-migrations.sh) предупреждает: init scripts работают на fresh volumes; existing volumes автоматически не обновляются.
- Possible consequences: существующая БД может остаться на прежнем index; слепой replay scripts небезопасен.
- Required decision: release-specific baseline, управляемое применение, timeout/window, verification и rollback compatibility. Реализация/deployment не разрешены этой записью.

### F2-FU-02 — Межgateway forwarding error classification

- Status: **OPEN**.
- Evidence: F2.7 accepted with limitations по user-provided baseline; отдельный impact report NOT AVAILABLE. F2.8/F2.9 не включали NATS runtime experiments.
- Current contract: terminal/retry semantics и [M2.5](../m2-5-delivery-reliability.md); F2 index correction их не меняет.
- Observed implementation: возможная потеря terminal/error classification при forwarding зарегистрирована как вопрос; в F2.10 повторная source/runtime verification не выполнялась.
- Possible consequences: неверный retry/handoff outcome между gateways — гипотеза, не воспроизведённый здесь defect.
- Required decision: ограниченная source-path verification и отдельный разрешённый runtime experiment до выбора исправления. Runtime reproduction: **NOT VERIFIED**.

### F2-FU-03 — Android inbox sequence uniqueness / device identity change

- Status: **OPEN**.
- Current contract: durable inbox и identity lifecycle; [ADR-003](../adr/003-delivery-sequence-scopes.md) не изменяет Android storage/protocol.
- Observed implementation / evidence: target AOSP `frameworks/base ba00643cc518`, `SQLiteSystemInbox.java:23` задаёт UNIQUE(sequence); `SystemPushTransportFactory.java:23` использует v2 endpoint. Адресная inspection reported в F2.8, не runtime qualification.
- Possible consequences: при смене device identity новый stream потенциально пересечётся с retained inbox sequence; достижимость и последствия **NOT VERIFIED**.
- Required decision: исследовать identity/reset/storage lifecycle и допустимые переходы до изменения схемы. Связанные B-008/B-012 остаются OPEN. Runtime reproduction: **NOT VERIFIED**.
