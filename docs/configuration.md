<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](configuration.en.md) | [Русский](configuration.md)

# Конфигурация

## API

| Переменная | Обязательность | Значение |
|---|---|---|
| `HTTP_ADDR` | нет | Адрес HTTP listener, по умолчанию `:8080` |
| `DATABASE_URL` | для persistent режима | PostgreSQL connection URL |
| `NATS_URL` | для device delivery | Включает JetStream delivery consumer |
| `GATEWAY_ID` | нет | Уникальный стабильный ID gateway instance; по умолчанию hostname |
| `GATEWAY_PRESENCE_TTL` | нет | TTL Protocol v2 presence lease, по умолчанию `45s` |
| `PUSH_HEARTBEAT_MIN` | нет | Нижняя граница negotiated heartbeat, по умолчанию `30s` |
| `PUSH_HEARTBEAT_RECOMMENDED` | нет | Рабочий server Ping interval, по умолчанию `5m` |
| `PUSH_HEARTBEAT_MAX` | нет | Верхняя граница negotiated heartbeat, по умолчанию `30m` |
| `PUSH_HEARTBEAT_POLICY_VERSION` | нет | Положительная версия fleet policy, по умолчанию `1` |

Без `DATABASE_URL` API явно пишет предупреждение и использует volatile
in-memory repository. Этот режим предназначен только для разработки и тестов.
Без `NATS_URL` WebSocket endpoint работает, но автоматическая доставка событий
из outbox отключена.

Heartbeat-конфигурация должна удовлетворять
`0 < min <= recommended <= max`, иначе API не запускается. `/metrics` отдаёт
Prometheus text с агрегированными v2 connection/heartbeat/frame/priority
counters без device, installation или network identifiers.

## Development PostgreSQL

`compose.yaml` поднимает PostgreSQL на `127.0.0.1:54320` и применяет SQL из
`migrations/` при первом создании volume. Миграции повторно не применяются к уже
существующему volume.

При обновлении существующего development volume миграции применяются вручную в
порядке номеров. Phase A требует `migrations/000005_devices.sql`; скрипт
добавляет nullable binding и не изменяет существующие installation rows.
Phase C дополнительно требует `migrations/000008_device_presence.sql`.
M2.5 дополнительно требует `000009` и `000010` в числовом порядке.
`000010` инициализирует `retry_clock_at` для существующих `sent` строк из
`last_attempt_at` или `sent_at` и прерывается, если обе метки отсутствуют.

Integration tests включаются только при заданном `TEST_DATABASE_URL`; иначе они
помечаются skipped.

## Outbox worker

| Переменная | Обязательность | Значение |
|---|---|---|
| `DATABASE_URL` | да | PostgreSQL connection URL |
| `NATS_URL` | нет | NATS URL, по умолчанию `nats://127.0.0.1:4222` |
| `WORKER_ID` | нет | Уникальный lease owner; по умолчанию hostname и PID |
| `OUTBOX_POLL_INTERVAL` | нет | Интервал пустого polling, по умолчанию `250ms` |
| `DEVICE_ACK_TIMEOUT` | нет | Интервал от `retry_clock_at` до reservation повтора, по умолчанию `30s` |
| `DEVICE_ACK_RETRY_INTERVAL` | нет | Период сканирования просроченных ACK, по умолчанию `5s` |
| `DEVICE_ACK_RETRY_BATCH` | нет | Максимум deliveries за один проход, по умолчанию `100` |

Worker создаёт или обновляет JetStream stream `PUSH_EVENTS` с subject pattern
`push.events.>`. Для дедупликации JetStream используется message ID
`outbox-{outbox_id}`.

ACK retry сканирует PostgreSQL `sent` deliveries, создаёт новый outbox event
атомарно с reservation и не зависит от состояния предыдущего JetStream event.
`DEVICE_ACK_TIMEOUT` отсчитывается от `retry_clock_at`, а не от
`last_attempt_at`; подробности в [M2.5 delivery reliability](m2-5-delivery-reliability.md).
