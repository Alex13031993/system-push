// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.nio.charset.StandardCharsets;
import java.util.Objects;

/** Immutable non-secret local provisioning record. */
final class PushProvisioningState {
    static final int STATE_SCHEMA_VERSION = 2;
    static final int PROTOCOL_VERSION = 2;
    static final int MAX_DEVICE_ID_BYTES = 128;

    enum LocalStatus { GENERATING, AWAITING_REGISTRATION, DEVICE_ID_ASSIGNED }

    final int stateSchemaVersion;
    final int protocolVersion;
    final String keyAlias;
    final LocalStatus localStatus;
    final String spkiSha256;
    final String deviceId;

    PushProvisioningState(int stateSchemaVersion, int protocolVersion, String keyAlias,
            LocalStatus localStatus, String spkiSha256, String deviceId) {
        this.stateSchemaVersion = stateSchemaVersion;
        this.protocolVersion = protocolVersion;
        this.keyAlias = Objects.requireNonNull(keyAlias);
        this.localStatus = Objects.requireNonNull(localStatus);
        this.spkiSha256 = spkiSha256;
        this.deviceId = deviceId;
        validate();
    }

    static PushProvisioningState generating() {
        return new PushProvisioningState(STATE_SCHEMA_VERSION, PROTOCOL_VERSION,
                AndroidKeyStorePushDeviceIdentity.KEY_ALIAS, LocalStatus.GENERATING, null, null);
    }

    static PushProvisioningState awaiting(String fingerprint) {
        return new PushProvisioningState(STATE_SCHEMA_VERSION, PROTOCOL_VERSION,
                AndroidKeyStorePushDeviceIdentity.KEY_ALIAS,
                LocalStatus.AWAITING_REGISTRATION, fingerprint, null);
    }

    PushProvisioningState withDeviceId(String value) {
        return new PushProvisioningState(stateSchemaVersion, protocolVersion, keyAlias,
                LocalStatus.DEVICE_ID_ASSIGNED, spkiSha256, value);
    }

    private void validate() {
        if ((stateSchemaVersion != 1 && stateSchemaVersion != STATE_SCHEMA_VERSION) || protocolVersion != PROTOCOL_VERSION
                || !AndroidKeyStorePushDeviceIdentity.KEY_ALIAS.equals(keyAlias)) {
            throw new IllegalArgumentException("unsupported provisioning state version or alias");
        }
        if (localStatus == LocalStatus.GENERATING) {
            if (spkiSha256 != null || deviceId != null) {
                throw new IllegalArgumentException("GENERATING state contains derived fields");
            }
            return;
        }
        if (spkiSha256 == null || !spkiSha256.matches("[0-9a-f]{64}")) {
            throw new IllegalArgumentException("invalid SPKI fingerprint");
        }
        if (localStatus == LocalStatus.AWAITING_REGISTRATION) {
            if (deviceId != null) throw new IllegalArgumentException("unexpected device ID");
            return;
        }
        if (deviceId == null || deviceId.isBlank() || !deviceId.startsWith("dev_")
                || deviceId.getBytes(StandardCharsets.UTF_8).length > MAX_DEVICE_ID_BYTES) {
            throw new IllegalArgumentException("invalid assigned device ID");
        }
    }
}
