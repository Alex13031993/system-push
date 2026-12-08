<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Limitations and unresolved qualification

This source candidate is experimental and architecture development is paused. The approved mixed licensing model is in LICENSE.md; own-component scope and linked CLI obligations are now defined; a new synthetic public test vector replaces the excluded historical authentication material. Go SBOM coverage does not cover all Android/Gradle/container/platform transitive dependencies.

Implemented source is distinct from current verification. Earlier P0–P5/M2.1–M2.6 physical scenarios and isolated server host-model delivery are HISTORICAL PASS on their named private baselines, not current firmware evidence. Original raw logs and internal engineering reports are deliberately excluded. Their exclusion does not improve technical maturity.

- PostgreSQL durable truth, outbox, V2 handshake/delivery, retry ownership/generation fencing, enrollment and SDKs exist in source. Command results are scoped to the separately recorded candidate checks.
- Device ACK follows durable inbox commit; App ACK is separate. Delivery is at-least-once. G3 claim-to-write and G4 write-to-accounting ambiguity remain; normative TTL/API intent is not silently weakened.
- V1/V2 sequence isolation correction is historically CLOSED in its accepted scope; deployment/scale follow-ups are separate. The historical fixture is restored under an explicit test-data exception. The unchanged authentication conformance test uses the new synthetic TEST ONLY vector.
- Android product enrollment/registration exists; physical API3 product delivery and safe source-to-firmware provenance are NOT VERIFIED for this candidate. Loss-of-server-state continuity recovery is not universally implemented. Multi-user, upgrade/reinstall and rotation require further qualification.
- Native fuzz runtime is NOT QUALIFIED: prior ABI issues, SIGILL132 and guided dependency checksum mismatch remain unresolved. The campaign is stopped. Native source inclusion or a prior firmware build is not qualification.
- Transport-component process/security isolation is not accepted; ADR004 remains proposed. AT4.1c assessment remains blocked; independent security, malicious component and OS isolation claims are not established.
- Production scale, power/radio benchmarks, battery comparison, Doze, reboot/reinstall/upgrade, platform interoperability and complete physical product qualification remain incomplete.
- Linux, Windows and Embedded device implementations are not supplied. Companion/GMS policy values are not evidence of implemented transport providers. OTA/fleet/APEX/M3 directions are proposals/unimplemented, not release features.
- No running external service is qualified by this export. Infrastructure incident review, offsite backup integrity and coordinated restore remain separate unresolved work.

Open Package B questions are preserved in [the decision register](docs/governance/open-architecture-decisions.en.md). Public contract text has not been relaxed to turn an unresolved result into PASS. The owner report records actual current command exits and limitations; it is not shipped as raw engineering history.

## Publication is separate from qualification

Native fuzz runtime, full AOSP firmware reconstruction, physical product qualification, independent security, transport isolation, power/Doze/lifecycle and scale are open production qualifications. They are not mandatory gates for honestly labeled experimental source publication. Docker is attempted only if safe local permissions exist; a blocked container check is a documented reproducibility limitation, not a fabricated PASS.
