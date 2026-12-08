<!-- SPDX-License-Identifier: CC-BY-4.0 -->
# Release status — 2026-12-08

PUBLICATION READINESS: READY for experimental source publication in this documented source-only scope, after final owner inspection and separate publication decision. The historical authentication key/vector is excluded. The replacement uses a newly generated synthetic TEST ONLY key/identity, documented provenance and independent OpenSSL verification. The exact F2 regression fixture is included. Assertions and product authentication are unchanged; current test exits are in the separate owner release report.

PRODUCTION QUALIFICATION: NOT COMPLETED. Native fuzz runtime, full AOSP reconstruction, physical product, independent security, transport isolation, power/Doze/lifecycle and scalability remain open. They are not mandatory industrial acceptance gates for honestly labeled experimental source publication. Architecture development remains paused; no SLA, maintenance schedule or future release is promised.

Docker runtime verification remains BLOCKED by local socket permissions; settings/services were not changed. Prior SDK/Gradle/AOSP-host and PG/NATS host-model results retain their exact baselines/scopes. Build/test success does not establish production/security/physical qualification. No public remote/push, infrastructure deployment or device operation is part of preparation.

Closure checks on the final code: Go build0; conformance6 PASS/exit0; affected12 PASS/11 existing SKIP/exit0; full Go100 PASS/34 existing SKIP/exit0; OpenAPI equality PASS; independent OpenSSL positive/negative vector checks PASS. Existing service-dependent skips retain their original prerequisites; prior isolated service evidence is not relabeled as a new run. These results do not establish production/security/physical acceptance.
