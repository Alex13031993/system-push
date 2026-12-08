// SPDX-License-Identifier: Apache-2.0

package android.app.push;

/**
 * Privileged device-provisioning control plane for the system push service.
 *
 * @hide
 */
interface IPushProvisioningManager {
    /** Returns the current device public key as standard Base64 X.509 SPKI. */
    String getPublicKeySpkiBase64();

    /** Returns the lowercase SHA-256 fingerprint of the current SPKI. */
    String getPublicKeySha256();

    /**
     * Persists the server-issued device ID only when the provisioner-observed
     * SPKI fingerprint still matches the current device identity.
     */
    void completeProvisioning(String deviceId, String expectedSpkiSha256);
}
