// SPDX-License-Identifier: Apache-2.0

package android.app.push;

import android.app.push.IPushListener;

/**
 * Minimal system push service contract.
 *
 * @hide
 */
interface IPushManager {
    /** Returns the server-side Binder contract version for the calling UID. */
    int getApiVersion();

    /** Registers an installation for a package verified against the Binder calling UID. */
    void registerInstallation(String packageName, String installationId);

    /** Returns only the installation owned by the verified Binder caller/package. */
    String getInstallationId(String packageName);

    /** Checks ownership without exposing another application's binding. */
    boolean ownsInstallation(String packageName, String installationId);

    /** Returns the next pending push JSON owned by the verified caller, or null. */
    String getPendingMessage(String packageName);

    /** Marks application delivery after the owning application persisted/handled the message. */
    void acknowledgeApplicationMessage(String packageName, String messageId);

    /** Registers or clears the callback for the verified caller's installation. */
    void setMessageListener(String packageName, IPushListener listener);
    String prepareRegistration(String packageName,String project,String application,String provider);
    void submitRegistrationGrant(String packageName,String grant);
    String getRegistrationState(String packageName);
    void retryRegistration(String packageName);
}
