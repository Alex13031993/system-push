<!-- SPDX-License-Identifier: CC-BY-4.0 -->
# Third-party notices and dependency review

Original third-party notices are preserved under `licenses/`, including Go module texts and AOSP/FaceUnlock/LatinIME/sepolicy notices. They are not relicensed. LICENSES/ contains the three owner-approved licenses for original components. No proprietary AOSP tree/blob, runtime container, JAR/AAR, toolchain or firmware is redistributed.

`DEPENDENCY-LICENSES.json` lists exact versions, available notice paths, publisher POM license declarations and their public source URLs. Current review covers24 Go module-graph dependencies (all publicly downloaded/verified by the Go tool, available root license/notice files preserved) and36 observed Android-test Maven coordinates.33 Maven coordinates have retrieved direct/inherited publisher license declarations;6 have locally embedded notice text. The remaining declarations are listed below. Parent POM licensing is recorded as metadata, not assumed to settle artifact-specific terms.

Go runtime dependencies in the linked server/SDK are permissive MIT/ISC/BSD/Apache under the retained terms; the AGPL combined-program obligations are described in LICENSE-COMPATIBILITY.md. Maven test tooling additionally declares EPL1.0, Unicode3.0 and CDDL/GPLv2+Classpath terms as recorded by publishers. This source-only export does not distribute their combined test/runtime binaries. Do not infer that an independently packaged Android test toolchain or container image is cleared for redistribution.

AOSP aggregate patches preserve upstream context/file terms; original System Push additions use Apache. Complete upstream notices are retained rather than making exclusive rights claims. The F2 fixture is a same-project historical regression source, not a bundled library. Its imported pgx library remains external under its original license.

## Exact remaining external metadata gaps

- com.almworks.sqlite4java:sqlite4java:1.0.392: publisher POM license declaration unavailable in this bounded fetch; review upstream artifact-specific terms before redistributing that external binary. No such binary is shipped here.
- javax.inject:javax.inject:1: publisher POM license declaration unavailable in this bounded fetch; review upstream artifact-specific terms before redistributing that external binary. No such binary is shipped here.
- org.bouncycastle:bcprov-jdk18on:1.81: publisher POM license declaration unavailable in this bounded fetch; review upstream artifact-specific terms before redistributing that external binary. No such binary is shipped here.

External components also include Go1.25, Gradle8.13, AGP8.8.2, JDK/Android platform35/android-all15, PostgreSQL17, NATS2.12 development/2.11 extended-template and Caddy2.10. Their runtime/image/OS/toolchain transitive SBOM is outside this source distribution. Mutable image tags are development templates, not qualified immutable production releases.

This is an available-source and dependency-notice review, not an exhaustive code-similarity investigation, copyright-title certification, patent/FTO clearance or independent legal opinion. No specific disputed original-source ownership was established by the inspected local source provenance. The old uncertain-origin cryptographic fixture is excluded; TESTING.md documents the new synthetic public vector. License assignment is not used as proof of origin or historical operational nonuse.
