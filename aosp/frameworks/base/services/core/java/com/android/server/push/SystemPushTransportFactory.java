// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.Context;
import android.os.SystemProperties;

import com.android.internal.os.BackgroundThread;

import java.util.Objects;
import java.util.concurrent.ThreadLocalRandom;

/**
 * Production assembly point for the system push transport.
 *
 * The transport is enabled only when a target supplies
 * ro.system.push.host. This keeps generic builds network-silent.
 */
final class SystemPushTransportFactory {

    private static final String PROP_HOST = "ro.system.push.host";
    private static final String PROP_PORT = "ro.system.push.port";

    private static final int DEFAULT_PORT = 443;
    private static final String CONNECT_PATH = "/v2/device/connect";

    private SystemPushTransportFactory() {}

    static PushTransportLifecycle create(
            Context context,
            PushManagerCore core,
            SystemInbox inbox,
            PushApplicationDispatcher dispatcher,
            PushDeviceIdentityController identityController) {
        Objects.requireNonNull(context, "context");
        Objects.requireNonNull(core, "core");
        Objects.requireNonNull(inbox, "inbox");
        Objects.requireNonNull(dispatcher, "dispatcher");
        Objects.requireNonNull(identityController, "identityController");

        String host = SystemProperties.get(PROP_HOST, "").trim();
        if (host.isEmpty()) {
            return new DisabledTransport();
        }

        int port = SystemProperties.getInt(PROP_PORT, DEFAULT_PORT);
        if (port < 1 || port > 65535) {
            throw new IllegalStateException(
                    "invalid system push port: " + port);
        }

        PushTransportCore.Identity identity =
                new PushTransportCore.Identity() {
                    @Override
                    public String getAssignedDeviceId()
                            throws Exception {
                        return identityController.getAssignedDeviceId();
                    }

                    @Override
                    public byte[] signChallenge(byte[] challenge)
                            throws Exception {
                        return identityController.signChallenge(challenge);
                    }
                };

        PushTransportCore.RandomSource random =
                exclusiveUpperBound -> {
                    if (exclusiveUpperBound <= 0) {
                        throw new IllegalArgumentException(
                                "exclusiveUpperBound must be positive");
                    }

                    return ThreadLocalRandom.current()
                            .nextLong(exclusiveUpperBound);
                };

        PushTransportCore.DeliveryHandler deliveryHandler =
                new SystemPushDeliveryHandler(
                        core,
                        inbox,
                        dispatcher);

        SystemPushTransport.SocketConnector socketConnector =
                new SystemPushSocketConnector(
                        host,
                        port,
                        CONNECT_PATH);

        return new SystemPushTransport(
                context,
                BackgroundThread.getHandler(),
                identity,
                random,
                deliveryHandler,
                socketConnector);
    }
}
