<!-- SPDX-License-Identifier: CC-BY-4.0 -->
# Public synthetic authentication test vector

TEST ONLY — PUBLIC TEST MATERIAL — NEVER USE IN PRODUCTION.

The shipped `internal/deviceauth/testdata/protocol-v2-auth.json` was newly generated for this source release on2026-12-08 with Go1.25.0 standard libraries: crypto/rand, ECDSA P-256, SHA-256, PKCS8 private encoding, SPKI public encoding and ASN.1 DER signatures. It was not derived from the historical fixture. The original uncertain-origin fixture is excluded and retained privately; no original key/identity was reused. Both the key and identity in the new vector are synthetic public test material. Do not enroll, authorize, sign operational data with, or otherwise reuse them. No registration/network APIs were called during generation or verification.

Pinned vector SHA256: `4415208a3cca64181d67b4b9a5e7509bf589ed454b1bc51c157938900a2a9691`.
Generator source SHA256: `4b4b4f3f9cccf448456f12ece195c8cefc4c66262e2e8853b6346a12f81de44e`.
The generation is randomized; rerunning creates a different vector, not the identical pinned bytes. Verification of the shipped bytes is reproducible. The generator refuses to overwrite an existing output.

```sh
go run ./tools/verification/testvector --out /path/to/new-public-vector.json
python3 -B tools/verification/testvector/verify.py internal/deviceauth/testdata/protocol-v2-auth.json
go test -count=1 -run '^TestProtocolV2AuthenticationConformance$' -v ./internal/deviceauth
```

The independent verifier uses the OpenSSL executable, not the product Go verification helper. It derives SPKI from PKCS8 and compares bytes, verifies the positive signature and requires failure for another-key signature, changed nonce and malformed signature. It checks frame/schema and scenario descriptors. Actual preparation used `OpenSSL 3.0.13 30 Jan 2024 (Library: OpenSSL 3.0.13 30 Jan 2024)`. The unchanged Go conformance test exercises valid authentication plus replay rejection, wrong identity, wrong-key signature, modified challenge and malformed signature. Its assertions and product authentication code are unchanged. This is test-vector validation, not a security/production qualification.

The fixture follows the AGPL-3.0-only server-test license via sidecar; generator/verifier are Apache-2.0 tooling. No generated operational credential is distributed. This public test key is deliberately nonsecret and is the sole specifically identified exception to the private-key publication exclusion.
