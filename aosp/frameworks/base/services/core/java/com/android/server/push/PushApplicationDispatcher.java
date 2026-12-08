// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.HashMap;
import java.util.Map;
import java.util.Objects;

/** Ephemeral Binder-listener registry; messages themselves remain durable in SystemInbox. */
final class PushApplicationDispatcher implements InboxCoordinator.ApplicationDispatcher {
    interface Callback {
        boolean onMessageAvailable(String messageId);
    }

    private final Map<String, Callback> mCallbacks = new HashMap<>();

    synchronized void setListener(String installationId, Callback callback) {
        Objects.requireNonNull(installationId, "installationId");
        if (callback == null) mCallbacks.remove(installationId);
        else mCallbacks.put(installationId, callback);
    }

    @Override
    public synchronized boolean dispatch(InboxMessage message) {
        Callback callback = mCallbacks.get(message.installationId);
        return callback != null && callback.onMessageAvailable(message.messageId);
    }
}
