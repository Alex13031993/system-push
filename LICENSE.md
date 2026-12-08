<!-- SPDX-License-Identifier: CC-BY-4.0 -->
# Licensing map

Owner-approved mixed source licensing, scoped to original System Push contributions. The ownership basis is the owner's identification of own components plus locally inspected source lineage; assignment of a license is not evidence of copyright title. Git provenance is not an employment/contractor assignment. No exclusive ownership or comprehensive legal clearance is claimed. Upstream and file-local terms prevail; third-party notices are not relicensed.

| Original component / paths | License |
|---|---|
| Server Core / Gateway / Outbox: `cmd/api`, `cmd/outbox`, `internal/` except `internal/referencebackend`; corresponding tests | AGPL-3.0-only |
| Server schema: `migrations/*.sql` | AGPL-3.0-only |
| Own Android/AOSP push source and tests, `reference/SystemPushDemo` | Apache-2.0 |
| Android SDK, Backend SDK, Gradle Plugin, consumer, SDK build files | Apache-2.0 |
| Reference Backend: `cmd/reference-backend`, `internal/referencebackend`, their tests | Apache-2.0 |
| CLI own source: `cmd/pushctl`, `cmd/device-admin` | Apache-2.0 |
| Deployment / verification / build tooling: `deployment`, `tools`, root Docker/Compose/Go build metadata | Apache-2.0 |
| Own prose/documentation/protocol/OpenAPI specification and release metadata | CC-BY-4.0 |
| Third-party source, patch context, dependencies, original LICENSE/NOTICE | Their original applicable terms |

The statically linked pushctl/device-admin programs include AGPL server packages. Retaining Apache-2.0 on their own source files does not permit distribution of those combined programs as Apache-only. Distribute the combination in compliance with AGPL, supply corresponding source as applicable, and preserve Apache notices. This accepted source-versus-program distinction resolves the previous CLI classification issue without an exception or package split. Backend SDK production dependencies and Reference Backend production dependencies do not link AGPL server packages; Backend SDK test programs do.

Exact file classifications and hashes: LICENSE-MAP.json. For byte-pinned inputs, sidecars carry SPDX without changing expected hashes. No `or-later`, linking exception, CLA, assignment or proprietary license is introduced. Official terms: [AGPL](LICENSES/AGPL-3.0-only.txt), [Apache](LICENSES/Apache-2.0.txt), [CC-BY](LICENSES/CC-BY-4.0.txt).

Attribution for original documentation/specification: System Push contributors; preserve source title/path and mark adaptations. This project credit does not replace third-party attribution or identify an exclusive rights holder. See THIRD_PARTY_NOTICES.md, LICENSE-COMPATIBILITY.md and CONTRIBUTING.md.
