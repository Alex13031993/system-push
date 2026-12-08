<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](003-delivery-sequence-scopes.en.md) | [Русский](003-delivery-sequence-scopes.md)

# ADR-003: раздельные области уникальности delivery sequence

- Статус: принято (ACCEPTED пользователем в F2.10).
- Дата: 2026-11-29.
- Область: F2, PostgreSQL delivery sequence; не другие решения Package B.
- Evidence: F2 qualification record (internal evidence excluded; see root LIMITATIONS.md).

## Контекст

[000003](../../migrations/000003_delivery_ack.sql) задаёт UNIQUE
(installation_id, sequence) для всех ненулевых sequence.
[000007](../../migrations/000007_delivery_device.sql) добавляет device uniqueness,
но прежний installation index продолжает охватывать v2. Между тем
[Prepare](../../internal/postgres/prepare_delivery.go) выделяет sequence из
installation counter, а [PrepareForDevice](../../internal/postgres/device_delivery.go)
из независимого device counter. После v1 sequence=1 новая v2 sequence=1 той же
installation отклонялась старым индексом.

F2.6 воспроизвела SQLSTATE 23505, ConstraintName
`deliveries_installation_sequence_idx` на disposable PostgreSQL 16.15.
Две попытки имели одинаковый результат, allocation откатывалась;
v2-only control проходил. Это reported experimental evidence из предыдущего
отчёта сессии; raw logs после cleanup недоступны. Исходный characterization
source сохранён побайтово, но сам по себе не доказывает факт запуска.

## Рассмотренные альтернативы

- Сохранить общий installation index: сохраняет воспроизведённую коллизию.
- Согласовывать counters при binding либо вводить общую allocation semantics:
  затрагивает независимые stream counters и выходит за принятый scope F2.8.
- Разделить predicates уникальности по уже существующему device_id: устраняет
  лишнее ограничение, сохраняя allocation и идентичность ранее prepared deliveries.

Это обоснование принятого варианта A; полный отдельный артефакт F2.7 в
репозитории не сохранён, его acceptance — по сообщению пользователя.
Benchmark альтернатив не заявляется.

## Решение

v1:

```sql
UNIQUE (installation_id, sequence)
WHERE device_id IS NULL AND sequence IS NOT NULL
```

v2:

```sql
UNIQUE (device_id, sequence)
WHERE device_id IS NOT NULL AND sequence IS NOT NULL
```

Числовые sequence независимых потоков могут совпадать; повтор sequence внутри
одного потока запрещён. Единственный implementation artifact — новая
[000011](../../migrations/000011_delivery_sequence_scopes.sql); 000001–000010
не переписываются, device index сохраняется.

Не меняются wire protocol, sequence allocation, counters при binding, ранее
выданные sequence, message/stream identity, ACK/claim/accounting predicates,
TTL/retry/terminal semantics. Stream нельзя менять ради retry.

## Последствия, migration и rollback

Миграция выполняется транзакционно с ACCESS EXCLUSIVE на deliveries, DROP старого
installation index и CREATE нового до COMMIT. Concurrent reads/writes ожидают
освобождения блокировки; незащищённого промежутка для concurrent writes нет.
Данные не переписываются. Прежняя уникальность сильнее нового v1 predicate,
поэтому корректные исходные данные удовлетворяют новому ограничению.

Lock timeout и ошибка CREATE после DROP проверены в лаборатории: rollback
сохраняет старый index и данные. Production-scale locking duration NOT VERIFIED.
Операционный timeout/retry и окно обновления требуют отдельного deployment plan.

Автоматического down migration нет. После разрешённых cross-stream overlaps
старый индекс может не создаться. Rollback приложения/схемы требует отдельной
compatibility оценки; удалять или переписывать доставки ради отката нельзя.

[Текущий migration lifecycle](../../deployment/server/scripts/list-migrations.sh)
автоматически применяет scripts только к новым volumes. Существующая БД требует
управляемого, отдельно разрешённого применения нужной миграции по точному release
baseline; нельзя вслепую повторять весь набор 000001–000011. Deployment NOT VERIFIED.

## Проверка и границы принятия

F2.8 regression на PostgreSQL 16.15 и F2.9 qualification на PostgreSQL 17.11
приняты пользователем: R1–R16, семь связанных PostgreSQL tests и historical source
integrity. Evidence record (internal evidence excluded; see root LIMITATIONS.md)
отделяет reported runs от текущей проверки артефактов.

F2 CLOSED — technical correction and target database qualification.
Android E2E, NATS runtime regression, production-scale locking и deployment
NOT VERIFIED. Identity lifecycle Android inbox и migration operations остаются
[открытыми follow-ups](../governance/open-architecture-decisions.md#f2-follow-ups).
