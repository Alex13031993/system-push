<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](004-android-transport-security-boundary.en.md) | [Русский](004-android-transport-security-boundary.md)

# ADR-004: Android Transport C2+ trust and process boundary

- Статус: **PROPOSED**, ожидает явного architecture approval.
- Дата: 2026-11-29, Asia/Yakutsk.
- Baseline: server `34c4fd49d07b23de4a068c0b6c8b7f19155c2bb0`;
  target frameworks/base `ba00643cc5188e06e721c353352c0e0da9bdd89f`.
- Authority map (internal evidence excluded; see root LIMITATIONS.md),
  evidence и corrections (internal evidence excluded; see root LIMITATIONS.md).

## Контекст и проблема

Текущий target transport выполняется в system_server. Separate Java threads не
создают process isolation. Target source показывает opposite monitor order и
blocking socket write под monitor. Runtime deadlock NOT VERIFIED.

C2 выносит socket/TLS/WebSocket, protocol core, outer session и reconnect.
Сам по себе C2 с текущим wire не защищает durable-before-ACK, incoming authenticity
или enrollment result от compromised socket owner. Local ACK permit не мешает
такому владельцу сформировать ACK самостоятельно.

## Альтернативы

| Вариант | Польза | Ограничение |
|---|---|---|
| A: hardened in-process | Меньше IPC, можно устранить concurrency defects | Нет process fault/privilege isolation |
| C1: socket-only process | Сетевой I/O и framing вне system_server | Protocol core остаётся trusted; отдельная IPC/regression стоимость при дальнейшем C2 |
| C2: transport-core process, current wire | Больше network-facing execution изолировано | T остаётся trusted для message/ACK/server-result semantics |
| C2+: C2 hosting плюс independently authenticated S↔Server channel | Критические операции не доверяют только T | Новый security profile, trusted crypto/decoding и compatibility qualification |

Рекомендуемый target — C2+, **не утверждён**. Intermediate C1 не обязателен.
Это не выбор окончательной криптографической реализации.

## Proposed hosting boundary

Dedicated preinstalled Android service package, own package UID, separate SELinux
domain, explicit binding от trusted System Push Service (S), private bounded
versioned IPC. Независимый Transport (T) lifecycle. Ни system UID, ни широкие
NetworkStack/netd privileges не переносятся автоматически.

S выбирает component и проверяет package/signer/UID/role, а не только signature
permission. Process death инвалидирует Service-issued incarnation. Crash T не
должен эскалировать в crash system_server. Hang recovery mechanism ещё OPEN.
APEX packaging DEFERRED; процессная граница не требует APEX сама по себе.

## Authority ownership — proposed

| Состояние | Единственный authoritative owner |
|---|---|
| Device identity, private keys, key/provisioning generation | S |
| Service epoch, Transport incarnation admission | S |
| Outer carrier connection generation, session/reconnect, physical I/O | T |
| Inner security session и protected operation verification | S и Server, каждый на своём endpoint |
| Durable inbox acceptance, application ownership/dispatch | S |
| Service ACK authorization | S; Server проверяет protected Service authority |
| Physical write и local write outcome | T; reported outcome не равен server receipt |
| Future enrollment pending/local binding/reconciliation | S; Server authoritative для server commit |

Outer carrier session и inner security session — разные состояния. Их projections
и caches не создают вторую authoritative copy. Enrollment compatibility здесь
только proposed A7 requirement, не разрешение реализовать A7.

## Proposed security and IPC invariants

Ниже **PROPOSED**, не implemented/qualified и не замена approved INV/SEC:

1. T не получает Service private keys или доступ к trusted inbox/ownership storage.
2. Нет generic signing oracle; purpose/state/identity bounds проверяются S.
3. Trusted message acceptance не основан только на Transport claims.
4. Авторитетный ACK не может быть создан только T; Server проверяет S authority.
5. Enrollment ownership не мутирует только по Transport-reported result.
6. Durable inbox commit предшествует Service ACK. Криптографический ACK
   аутентифицирует S; он не доказывает SQLite persistence независимо от S.
7. Bounded asynchronous IPC; никаких synchronous cyclic waits или network I/O
   под Service state locks. DB/Keystore operations имеют bounded admission.
8. Explicit Service epoch / T incarnation / connection generation /
   key-provisioning version fencing и exact request/message correlation.
9. Timeout — unknown outcome, не автоматический rollback; reconciliation по
   устойчивой identity. Старый write command не переносится в новую session.
10. No silent security downgrade. Local write success не равен server receipt.

## Security channel и threat model

Compromised T включён в proposed threat model. S/Server независимо аутентифицируют
критические сообщения и полномочия. T может подавлять delivery, раскрывать доступные
ему metadata и создавать bounded resource pressure; availability при malicious
carrier не обещается. Compromised trusted platform/Server вне этой гарантии.

Independently authenticated channel — требование архитектуры. Nested TLS — лишь
implementation candidate. SSLEngine/Conscrypt carrier feasibility **NOT VERIFIED**.
Outer TLS necessity **OPEN**. Стандартные протоколы/библиотеки предпочтительны;
собственные crypto primitives не проектируются. Final authentication/key-binding
profile ещё требует review; device PoP не является application attestation.

Trusted crypto и bounded critical decoding остаются в Service TCB. Не заявляется,
что весь network parsing удалён из system_server. C2+ не препятствует будущему
application-level E2EE и не заменяет его.

## Compatibility и downgrade

Нужны versioned IPC, security-profile negotiation и явная supported skew matrix.
Unknown major/security profile fails closed. Current-wire v1/v2 не объявляются
malicious-T secure. Secure mode не fallback в legacy автоматически. Раздельный
lab legacy profile требует отдельного scope и admission policy. Accepted F2
sequence scopes и M2 identity/terminal/retry/ACK guarantees не меняются.

Carrier framing/channel design потребует будущего отдельного protocol approval;
никакой wire change не выполнен и не разрешён фактом появления этого ADR.

## Последствия, риски и qualification

Дополнительные crypto/IPC state machines, resource budgets, restart/reconciliation
и package version compatibility увеличивают regression surface. Изоляция требует
реального UID/domain/storage ограничения, а не только отдельных Java classes.
Нельзя отозвать уже переданные bytes; endpoint compromise нарушает гарантии.
Power/radio attribution и overhead **NOT VERIFIED**.

Обязательны будущие E1–E17 из AT-2 proposal (нормализованы в session report,
не представлены здесь как executed evidence), E13 deterministic monitor cycle,
blocked-write/cancel, frame serialization, unauthorized IPC/signing, epoch reuse,
late results и Service/Transport death boundaries. Дополнительно нужны false ACK,
fabricated message/result, replay, downgrade/skew, malformed records и bounded
memory/CPU qualification. Исторический M2 PASS не квалифицирует новую архитектуру.

Следующий bounded шаг — AT-4.1 feasibility proposal (internal evidence excluded; see root LIMITATIONS.md),
только после отдельного разрешения. Architecture qualification **NOT VERIFIED**.

## Условия пересмотра

Если trusted crypto/critical decoding в S недопустимы, wire extension запрещён,
стандартный engine не обеспечивает нужный key lifecycle/bounds либо qualification
показывает неприемлемый recovery/power impact — вернуться к alternatives и явно
пересмотреть threat requirements. Не скрывать ослабление security claims.

B-011 **OPEN**, Package B **OPEN**, M3–M7 **DEFERRED**. До approval STOP.
