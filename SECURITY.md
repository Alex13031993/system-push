<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Security

This experimental candidate has no independent security acceptance and is unsuitable for critical or sensitive workloads. No confidential transport-component isolation, anonymity, metadata protection, E2EE or exactly-once side-effect guarantees are made. Existing TLS/authentication mechanisms are not a proof of complete security.

The previous infrastructure incident is owner-reported; earlier credentials must be treated as potentially compromised and rotated separately before reuse. The incident alone does not prove a System Push vulnerability or data loss. This release includes no operational backup, live device identity, private TLS material or signing keys. Demonstration credentials in root Compose are deliberately public and must never be used outside a disposable loopback lab.

AT4.1c specialized assessment remains BLOCKED/NOT VERIFIED; transport isolation ADR004 is PROPOSED. Native ART replay stopped after four successful inputs followed by SIGILL132; cause remains unresolved. Guided Jazzer had a dependency integrity mismatch; neither campaign is qualified. No alternative security assessment was substituted.

A public vulnerability-reporting contact has not been appointed. Before publication the owner must establish a private security contact/process. Until then report to the project owner through an existing private channel; do not post secrets or exploitable details publicly. Never include keys, access tokens, real installation records, DB dumps, raw runtime logs or private deployment configuration in contributions.
