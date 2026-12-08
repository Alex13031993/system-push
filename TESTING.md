<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Testing

Run the exact exported sources. Go1.25+, PostgreSQL17, NATS JetStream, JDK/Gradle and Android SDK are separate prerequisites. Tests without configured services may SKIP; that is not a PASS of the corresponding requirement.

`go test -count=1 -json ./...` executes ordinary Go tests. The exact historical F2 regression fixture is included under the owner's test-data exception; its integrity assertions remain unchanged. The historical authentication vector is excluded. A newly generated synthetic public vector with a new test key and identity replaces it; see [provenance and independent verification](tools/verification/testvector/README.md). The new key is intentionally public TEST ONLY material and must never be used operationally. Existing Go conformance assertions, product crypto and authentication mechanisms are unchanged; no silent skips were added.

Use only disposable databases. `TEST_DATABASE_URL` enables general PostgreSQL tests; `PRODUCT_TEST_DATABASE_URL` enables enrollment tests with their own isolation checks. `NORTHBOUND_TEST_DATABASE_URL` must use PostgreSQL17 with listen_addresses empty, a socket directory below `/tmp/system-push-northbound/`, no password and no TLS; the existing test harness refuses other targets. Apply migrations1–13 on a fresh test database and run `go test -count=1 ./internal/northbound`.

`TEST_NATS_URL` enables transport tests. For the existing complete host model scenario build `pushctl` and `reference-backend` into a private absolute directory, set `INTEGRATED_TEST_BIN_DIR` to it, `INTEGRATED_TEST_NATS_URL` to a dedicated `nats://127.0.0.1:PORT`, and the disposable Northbound DSN, then run:

```sh
go test -count=1 -run '^TestIntegratedProductJetStreamCLI$' -v ./internal/northbound
```

This tests CLI, reference HTTPS process, PG/outbox, real JetStream, gateway and synthetic durable inbox/Device ACK. It does not qualify physical Android, App ACK, crash/scale/Doze or independent security. Never use production NATS/DB for these tests.

Other existing checks: `gradle -p sdk/gradle-plugin test`, SDK tasks in BUILD, `gradle -p aosp/adapter-contract test`, and `python3 -B -m unittest discover -s tools/verification -p 'test_*.py'`. The evidence recorder requires a Git HEAD. Recovery tests additionally require `INFRA1_MERGED_CONFIG` pointing to synthetic merged deployment/server Compose+recovery JSON with immutable fixture image IDs; this can be generated with `docker compose ... config --format json` without a daemon.

Native fuzz source is supplied in the AOSP patch but its runtime campaign is NOT QUALIFIED and must not be resumed as part of release preparation. Build success and static apply checks do not imply runtime fuzz or physical PASS. See LIMITATIONS and the separate owner report for current command exits.
