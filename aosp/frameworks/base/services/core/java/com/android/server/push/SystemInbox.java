// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

interface SystemInbox {
    /** Commits the message or verifies an identical previously committed duplicate. */
    void store(InboxMessage message) throws Exception;

    /** True until successful application delivery is durably recorded. */
    boolean isApplicationDeliveryPending(String messageId) throws Exception;

    boolean isApplicationDispatchPending(String messageId) throws Exception;

    void markApplicationDispatched(String messageId) throws Exception;

    InboxMessage pendingForInstallation(String installationId) throws Exception;

    boolean messageBelongsToInstallation(String messageId, String installationId) throws Exception;

    void markApplicationDelivered(String messageId) throws Exception;

    long lastCommittedSequence() throws Exception;
}
