// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.Objects;

/**
 * Production Protocol v2 delivery path from the transport core into the durable system inbox.
 */
final class SystemPushDeliveryHandler implements PushTransportCore.DeliveryHandler {
    private final InboxCoordinator mCoordinator;

    SystemPushDeliveryHandler(
            PushManagerCore core,
            SystemInbox inbox,
            PushApplicationDispatcher dispatcher) {
        Objects.requireNonNull(core, "core");

        mCoordinator =
                new InboxCoordinator(
                        Objects.requireNonNull(inbox, "inbox"),
                        Objects.requireNonNull(dispatcher, "dispatcher"),
                        core::isRegisteredInstallation);
    }

    @Override
    public void receive(
            PushProtocolV2.PushMessage message,
            InboxCoordinator.DeviceAcknowledger acknowledger)
            throws Exception {
        mCoordinator.receive(
                PushMessageMapper.toInboxMessage(message),
                acknowledger);
    }
}
