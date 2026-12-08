// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.util.Slog;

/** Reconciles authoritative Keystore identity existence with durable non-secret local state. */
final class PushDeviceIdentityController {
    private static final String TAG = "PushDeviceIdentity";

    enum Result {
        AWAITING_REGISTRATION,
        DEVICE_ID_ASSIGNED,
        BROKEN_KEY_MISSING,
        KEY_MISMATCH,
        CORRUPT_STATE,
        IDENTITY_UNAVAILABLE,
        RECOVERY_REQUIRED
    }

    private final PushDeviceIdentity mIdentity;
    private final PushProvisioningStore mStore;

    PushDeviceIdentityController(PushDeviceIdentity identity, PushProvisioningStore store) {
        mIdentity = identity;
        mStore = store;
    }

    synchronized Result initialize() {
        final PushProvisioningState state;
        try {
            state = mStore.load();
        } catch (Exception error) {
            Slog.e(TAG, "Provisioning state is corrupt");
            return Result.CORRUPT_STATE;
        }
        try {
            boolean keyExists = mIdentity.exists();
            if (state == null) {
                if (keyExists) {
                    return Result.RECOVERY_REQUIRED;
                }
                mStore.commit(PushProvisioningState.generating());
                return persistAwaiting(mIdentity.generate());
            }
            if (state.localStatus == PushProvisioningState.LocalStatus.GENERATING) {
                if(state.stateSchemaVersion!=2)return Result.RECOVERY_REQUIRED;
                PushDeviceIdentity.PublicIdentity publicIdentity = keyExists
                        ? mIdentity.load() : mIdentity.generate();
                return persistAwaiting(publicIdentity);
            }
            if (!keyExists) {
                Slog.e(TAG, "Provisioning state references a missing device key");
                return Result.BROKEN_KEY_MISSING;
            }
            PushDeviceIdentity.PublicIdentity publicIdentity = mIdentity.load();
            if (!state.spkiSha256.equals(publicIdentity.getSpkiSha256())) {
                Slog.e(TAG, "Device key fingerprint does not match provisioning state");
                return Result.KEY_MISMATCH;
            }
            logIdentityReady(publicIdentity, state.localStatus);
            return state.localStatus == PushProvisioningState.LocalStatus.DEVICE_ID_ASSIGNED
                    ? Result.DEVICE_ID_ASSIGNED : Result.AWAITING_REGISTRATION;
        } catch (Exception error) {
            Slog.e(TAG, "Device identity initialization unavailable: "
                    + error.getClass().getSimpleName());
            return Result.IDENTITY_UNAVAILABLE;
        }
    }

    synchronized PushDeviceIdentity.PublicIdentity getPublicIdentity() throws Exception {
        PushProvisioningState state = mStore.load();
        if (state == null || state.localStatus
                == PushProvisioningState.LocalStatus.GENERATING) {
            throw new IllegalStateException("device identity is not ready");
        }
        if (!mIdentity.exists()) {
            throw new IllegalStateException("device identity key is missing");
        }
        PushDeviceIdentity.PublicIdentity publicIdentity = mIdentity.load();
        if (!state.spkiSha256.equals(publicIdentity.getSpkiSha256())) {
            throw new IllegalStateException(
                    "device identity fingerprint does not match provisioning state");
        }
        return publicIdentity;
    }

    synchronized String getAssignedDeviceId() throws Exception {
        PushProvisioningState state = requireAssignedState();
        return state.deviceId;
    }

    synchronized boolean isFreshProductIdentity() throws Exception {
        PushProvisioningState state = mStore.load();
        return state != null && state.stateSchemaVersion == 2
                && state.localStatus == PushProvisioningState.LocalStatus.AWAITING_REGISTRATION;
    }

    synchronized byte[] signEnrollmentChallenge(byte[] nonce) throws Exception {
        if(nonce==null||nonce.length!=32)throw new IllegalArgumentException("invalid enrollment challenge");
        PushProvisioningState state=mStore.load();
        if(state==null||state.localStatus==PushProvisioningState.LocalStatus.GENERATING
                ||(state.localStatus==PushProvisioningState.LocalStatus.AWAITING_REGISTRATION
                    &&state.stateSchemaVersion!=2))throw new IllegalStateException("RECOVERY_REQUIRED");
        getPublicIdentity();return mIdentity.sign(nonce);
    }

    synchronized byte[] signChallenge(byte[] challenge) throws Exception {
        PushProvisioningState state = requireAssignedState();

        if (!mIdentity.exists()) {
            throw new IllegalStateException("device identity key is missing");
        }

        PushDeviceIdentity.PublicIdentity publicIdentity = mIdentity.load();
        if (!state.spkiSha256.equals(publicIdentity.getSpkiSha256())) {
            throw new IllegalStateException(
                    "device identity fingerprint does not match provisioning state");
        }

        return mIdentity.sign(challenge);
    }

    private PushProvisioningState requireAssignedState() throws Exception {
        PushProvisioningState state = mStore.load();
        if (state == null
                || state.localStatus != PushProvisioningState.LocalStatus.DEVICE_ID_ASSIGNED) {
            throw new IllegalStateException("device push provisioning is not complete");
        }
        return state;
    }

    synchronized Result completeProvisioning(String deviceId, String expectedSpkiSha256)
            throws Exception {
        PushProvisioningState state = mStore.load();
        if (state == null || state.localStatus
                == PushProvisioningState.LocalStatus.GENERATING) {
            throw new IllegalStateException("device identity is not ready");
        }
        final PushDeviceIdentity.PublicIdentity publicIdentity;
        try {
            if (!mIdentity.exists()) {
                throw new IllegalStateException("device identity key is missing");
            }
            publicIdentity = mIdentity.load();
        } catch (IllegalStateException error) {
            throw error;
        } catch (Exception error) {
            throw new IllegalStateException("device identity backend is unavailable", error);
        }
        if (!state.spkiSha256.equals(publicIdentity.getSpkiSha256())) {
            throw new IllegalStateException(
                    "device identity fingerprint does not match provisioning state");
        }
        if (expectedSpkiSha256 == null
                || !state.spkiSha256.equals(expectedSpkiSha256)) {
            throw new IllegalArgumentException(
                    "provisioning SPKI fingerprint does not match device identity");
        }
        if (state.localStatus == PushProvisioningState.LocalStatus.DEVICE_ID_ASSIGNED) {
            if (!state.deviceId.equals(deviceId)) {
                throw new IllegalStateException("different device ID is already assigned");
            }
            return Result.DEVICE_ID_ASSIGNED;
        }
        mStore.commit(state.withDeviceId(deviceId));
        return Result.DEVICE_ID_ASSIGNED;
    }

    private Result persistAwaiting(PushDeviceIdentity.PublicIdentity publicIdentity)
            throws Exception {
        PushProvisioningState state =
                PushProvisioningState.awaiting(publicIdentity.getSpkiSha256());
        mStore.commit(state);
        logIdentityReady(publicIdentity, state.localStatus);
        return Result.AWAITING_REGISTRATION;
    }

    private void logIdentityReady(PushDeviceIdentity.PublicIdentity publicIdentity,
            PushProvisioningState.LocalStatus localStatus) {
        Slog.i(TAG, "Device identity ready: protocol="
                + PushProvisioningState.PROTOCOL_VERSION + " alias="
                + AndroidKeyStorePushDeviceIdentity.KEY_ALIAS + " fingerprint="
                + publicIdentity.getSpkiSha256() + " security="
                + publicIdentity.getSecurityLevel() + " local_status=" + localStatus);
    }
}
