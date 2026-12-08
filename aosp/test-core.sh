#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
set -eu
repository_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
# The Android V2/identity baseline supersedes the P0 hand-written Binder stubs.
# Exercise current source against Android15/Robolectric rather than mock obsolete APIs.
gradle_command=${GRADLE_BIN:-gradle}
"$gradle_command" -p "$repository_root/aosp/adapter-contract" test
sh -n "$repository_root/aosp/integration/preflight-target.sh" "$repository_root/aosp/integration/install-source-overlay.sh"
