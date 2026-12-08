<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](README.md) | [Русский](README.ru.md)

# System Push

Экспериментальная платформа адресной доставки событий управляемым Android/AOSP-устройствам без обязательного FCM. Сервер Go использует PostgreSQL как durable truth, transactional outbox, NATS JetStream и шлюзы V2. Системный Android service фиксирует inbox до Device ACK; App ACK отдельно. Семантика at-least-once, без гарантии exactly-once side effects.

Разработка архитектуры приостановлена. Комплект — локальный кандидат, **PUBLICATION READINESS: READY**: лицензии и границы определены в LICENSE.md; исторический ключ исключён; вместо него создан новый публичный TEST ONLY vector (TESTING.md). Промышленная, независимая security и полная физическая квалификация отсутствуют. Исторический PASS не подтверждает текущий runtime. Linux/Windows/Embedded не реализованы.

Состав, первоначальный запуск и навигация: [English README](README.md). Сборка: [BUILD](BUILD.md), ограничения: [LIMITATIONS](LIMITATIONS.md). Нельзя применять демонстрационные credentials в действующей инфраструктуре или использовать текущую реализацию в критических/чувствительных сценариях.
