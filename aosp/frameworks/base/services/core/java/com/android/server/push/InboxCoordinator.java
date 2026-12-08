// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.util.Slog;

import java.util.Objects;

/** Enforces COMMIT -> device ACK -> application dispatch ordering. */
final class InboxCoordinator {
    private static final String TAG = "SystemPushDelivery";
    interface DeviceAcknowledger {
        void acknowledge(String installationId, String messageId, long sequence) throws Exception;
    }

    interface ApplicationDispatcher {
        /** Returns true only after the application-facing delivery completed. */
        boolean dispatch(InboxMessage message) throws Exception;
    }

    interface InstallationAuthorizer {
        boolean isRegistered(String installationId);
    }

    private final SystemInbox mInbox;
    private final ApplicationDispatcher mDispatcher;
    private final InstallationAuthorizer mAuthorizer;

    InboxCoordinator(SystemInbox inbox, ApplicationDispatcher dispatcher,
            InstallationAuthorizer authorizer) {
        mInbox = Objects.requireNonNull(inbox, "inbox");
        mDispatcher = Objects.requireNonNull(dispatcher, "dispatcher");
        mAuthorizer = Objects.requireNonNull(authorizer, "authorizer");
    }

    synchronized void receive(InboxMessage message, DeviceAcknowledger acknowledger)
            throws Exception {
        if (message.expiresAtMillis <= System.currentTimeMillis()) {
            throw new IllegalArgumentException("push message is expired");
        }
        if (!mAuthorizer.isRegistered(message.installationId)) {
            throw new SecurityException("push targets an unregistered installation");
        }
        Slog.i(TAG, "P5 INBOX_STORE_BEGIN messageId=" + message.messageId
                + " installationId=" + message.installationId
                + " sequence=" + message.sequence);

        mInbox.store(message);

        Slog.i(TAG, "P5 INBOX_STORE_COMMITTED messageId=" + message.messageId
                + " sequence=" + message.sequence
                + " lastCommittedSequence=" + mInbox.lastCommittedSequence());

        Slog.i(TAG, "P5 DEVICE_ACK_BEGIN messageId=" + message.messageId
                + " sequence=" + message.sequence);

        acknowledger.acknowledge(
                message.installationId,
                message.messageId,
                message.sequence);

        Slog.i(TAG, "P5 DEVICE_ACK_SENT messageId=" + message.messageId
                + " sequence=" + message.sequence);

        boolean dispatchPending =
                mInbox.isApplicationDispatchPending(message.messageId);

        Slog.i(TAG, "P5 APP_DISPATCH_CHECK messageId=" + message.messageId
                + " pending=" + dispatchPending);

        if (dispatchPending) {
            boolean dispatched = mDispatcher.dispatch(message);

            Slog.i(TAG, "P5 APP_DISPATCH_RESULT messageId=" + message.messageId
                    + " dispatched=" + dispatched);

            if (dispatched) {
                mInbox.markApplicationDispatched(message.messageId);

                Slog.i(TAG, "P5 APP_DISPATCH_MARKED messageId="
                        + message.messageId);
            }
        }
    }
}
