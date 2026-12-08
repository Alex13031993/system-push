<!-- SPDX-License-Identifier: CC-BY-4.0 -->

[English](002-android-keystore-key-algorithm.en.md) | [Русский](002-android-keystore-key-algorithm.md)

# ADR-002: ECDSA P-256 for Installation Identity

- Status: accepted
- Date: 2026-08-28

> Historical scope of this decision: Protocol v1 installation identity. Protocol v2
> uses a separate device identity with the same current P-256/SPKI/signature
> profile. Proof of possession is a long-lived security property; P-256 and
> Android Keystore remain the current profile/platform choice, rather than an immutable
> normative algorithm.

## Context

The initial server prototype used Ed25519. Android Keystore does not
provide a portable Ed25519 key algorithm, so the private key would have to be
stored outside the hardware-protected Keystore.

## Decision

The installation creates an ECDSA P-256 key pair in Android Keystore. The server stores
Base64 X.509 SubjectPublicKeyInfo. The challenge is signed using `SHA256withECDSA`, and the
wire signature uses the ASN.1 DER encoding returned by Android `Signature`.

## Consequences

- The private key remains non-exportable and may be hardware-protected.
- The server strictly rejects public keys that are not P-256 or not X.509.
- Previously registered development installations using Ed25519 must be created
  again; no production migration is required because there has not yet been a release.
