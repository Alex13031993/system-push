<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Build

## Go server, CLI, backend SDK

Install Go1.25+ and run from this root:

```sh
go mod download
go mod verify
go build -trimpath ./cmd/...
go test -count=1 ./...
go build -trimpath -o out/pushctl ./cmd/pushctl
go build -trimpath -o out/reference-backend ./cmd/reference-backend
go test -count=1 ./sdk/backend
```

When building a source archive without a Git HEAD, use `GOFLAGS=-buildvcs=false` to avoid VCS stamping. Dependencies are pinned by go.mod/go.sum; they are not vendored. Binaries are not shipped.

## Android SDK and Gradle plugin

Install JDK17+ (JDK21 used for checks), Gradle8.13, Android SDK platform35/build tools, and set `ANDROID_HOME` to your SDK. Do not commit local.properties. There is no bundled Gradle wrapper.

```sh
gradle -p sdk/gradle-plugin test assemble publish
gradle -p sdk :android:testDebugUnitTest :android:assembleRelease :integration-app:assembleDebug :android:publishReleasePublicationToMavenRepository
gradle -p aosp/adapter-contract test
```

`publish` above targets a local build/repository directory. SDK sources are version0.1.0, AGP8.8.2, Android minSdk28/compileSdk35. The Gradle plugin is included using pluginManagement; no public Maven release is assumed. NativeProvider requires the custom platform API at runtime. Other provider policy names do not establish implemented companion/GMS transport.

## AOSP and test app

See [AOSP integration](aosp/README.md). A full build requires the external crDroid Android15 tree and separately obtained device dependencies. Do not apply this overlay to an arbitrary AOSP revision. `reference/SystemPushDemo` is an AOSP app source directory; integrate it into an appropriate platform product and build `SystemPushDemo`. No signing material, APK or firmware is supplied.
