// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.Context;

final class SQLiteSystemInbox implements SystemInbox {
    SQLiteSystemInbox(Context context) {}
    public void store(InboxMessage message) {}
    public boolean isApplicationDeliveryPending(String messageId) { return false; }
    public boolean isApplicationDispatchPending(String messageId) { return false; }
    public void markApplicationDispatched(String messageId) {}
    public InboxMessage pendingForInstallation(String installationId) { return null; }
    public boolean messageBelongsToInstallation(String messageId, String installationId) {
        return false;
    }
    public void markApplicationDelivered(String messageId) {}
    public long lastCommittedSequence() { return 0; }
}
