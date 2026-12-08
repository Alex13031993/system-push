// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import java.util.concurrent.Executor;
/** Provider contract. Availability does not imply equal delivery guarantees. */
public interface Provider extends AutoCloseable {
    String kind();
    int apiVersion();
    String installationId();
    String pendingMessage();
    void acknowledgeApplicationMessage(String messageId);
    void setListener(Executor executor, SystemPush.MessageListener listener);
    String prepareRegistration(Config config);
    void submitGrant(String grantJson);
    String registrationState();
    void retryRegistration();
    void close();
}
