// SPDX-License-Identifier: Apache-2.0

package android.app.push;

public interface IPushManager {
    int getApiVersion();
    void registerInstallation(String packageName, String installationId);
    String getInstallationId(String packageName);
    boolean ownsInstallation(String packageName, String installationId);
    String getPendingMessage(String packageName);
    void acknowledgeApplicationMessage(String packageName, String messageId);
    void setMessageListener(String packageName, IPushListener listener);

    abstract class Stub implements IPushManager {}
}
