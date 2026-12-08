<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Integration

[Northbound V4 developer guide](docs/northbound-v4.en.md) and [OpenAPI](docs/openapi/northbound-v4.json) document project/application management, credentials, messages, enrollment grants and webhook operations. Go backend SDK: `sdk/backend`; CLI: `cmd/pushctl`; HTTPS reference application backend: `cmd/reference-backend` and `internal/referencebackend`.

The reference backend obtains enrollment grants and receives delivery events. Authentication, signing certificates, issuer keys and service generation must match the independently configured environment. Public `system-push.json` contains public policy/configuration only; the Gradle plugin rejects unknown nested fields and credentials must never be bundled in the app.

Android API/SDK usage and constraints: [Android SDK contract](docs/integration/android-sdk.en.md), [Northbound contract](docs/integration/northbound-api.en.md), [public contracts](docs/integration/public-contracts.en.md). Android SDK source is in `sdk/android`, Gradle plugin in `sdk/gradle-plugin`, consumer sample in `sdk/integration-app`, and platform demo in `reference/SystemPushDemo`.

Use `gradle -p sdk :integration-app:assembleDebug` with a public synthetic configuration to build the consumer. NativeProvider relies on custom SystemPushManager at runtime and Android caller identity/signing policy. Stock Android compatibility and alternative operating system implementations are not established. Historical device registration cannot be recovered by guessing sequence counters after loss of server state. Fresh enrollment and continuity recovery are different cases.
