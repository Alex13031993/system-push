<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](android-sdk.en.md) | [Русский](android-sdk.md)

# Android Partner SDK

## Реализованный SDK baseline — 2026-12-04

Фактический Java API, system-push.json, регистрация и Gradle wiring описаны в
SDK 0.1.0 (internal evidence excluded; see root LIMITATIONS.md). Там же перечислены поддерживаемые native provider,
framework API2/3 и wire V2, ограничения lifecycle и отдельный App ACK.
Пример ниже `EnterpriseMessaging` — только прежний концептуальный proposal;
его нельзя импортировать как существующий SDK. Рабочий consumer fixture:
[sdk/integration-app](../../sdk/integration-app/build.gradle); полноценный reference flow:
Lab37 (internal evidence excluded; see root LIMITATIONS.md).
Companion/GMS Bridge не реализованы; отсутствие fallback сохраняется.
Стабилизация и проверка восстановления (internal evidence excluded; see root LIMITATIONS.md).

## Цель

Предоставить приложениям партнёра стабильный API, скрывающий Binder/AIDL и внутреннюю реализацию system transport.

## Слои

```text
Partner Application
        |
Android/Kotlin SDK
        |
Stable Java API
        |
Binder / AIDL
        |
PushManagerService
        |
System Transport
```

## Базовые возможности

SDK SHOULD предоставлять:

- регистрацию listener;
- получение pending messages;
- application ACK;
- состояние transport/device binding;
- безопасную обработку reconnect/reboot без участия приложения.

Пример концептуального API:

```kotlin
val manager = EnterpriseMessaging.get(context)

manager.registerListener { message ->
    process(message)
    manager.ack(message.id)
}
```

Это пример формы API, а не утверждённый контракт.

## Требования

### REQ-INT-030 — Binder isolation
Приложение MUST NOT самостоятельно работать с нестабильными внутренними Binder деталями.

### REQ-INT-031 — Caller identity
Security-sensitive identity MUST определяться платформой (UID/package/certificate binding), а не доверяться строковому package name от вызывающего приложения.

### REQ-INT-032 — Reboot behavior
SDK contract MUST явно описывать поведение pending delivery после reboot/restart приложения.

### REQ-INT-033 — Compatibility
SDK version MUST публиковать минимально/максимально совместимую версию system API либо использовать capability negotiation.
