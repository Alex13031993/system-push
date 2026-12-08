<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](002-android-keystore-key-algorithm.en.md) | [Русский](002-android-keystore-key-algorithm.md)

# ADR-002: ECDSA P-256 для installation identity

- Статус: принято
- Дата: 2026-08-28

> Историческая область решения: Protocol v1 installation identity. Protocol v2
> использует отдельную device identity с тем же текущим P-256/SPKI/signature
> profile. Proof-of-possession является долгоживущим security property; P-256 и
> Android Keystore остаются текущим profile/platform choice, а не вечным
> нормативным алгоритмом.

## Контекст

Первоначальный серверный прототип использовал Ed25519. Android Keystore не
предоставляет переносимый Ed25519 key algorithm, поэтому private key пришлось бы
хранить вне аппаратно защищённого Keystore.

## Решение

Installation создаёт ECDSA P-256 key pair в Android Keystore. Сервер хранит
Base64 X.509 SubjectPublicKeyInfo. Challenge подписывается `SHA256withECDSA`, а
wire signature использует ASN.1 DER encoding, возвращаемый Android `Signature`.

## Последствия

- Private key остаётся non-exportable и может быть аппаратно защищён.
- Сервер строго отклоняет не-P-256 и не-X.509 public keys.
- Ранее зарегистрированные development installations с Ed25519 нужно создать
  заново; production migration не требуется, поскольку релиза ещё не было.
