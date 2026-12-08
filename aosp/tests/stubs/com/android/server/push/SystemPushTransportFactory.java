// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.Context;

final class SystemPushTransportFactory {
    private SystemPushTransportFactory() {}
    static PushTransportLifecycle create(Context context, PushManagerCore core, SystemInbox inbox,
            PushApplicationDispatcher dispatcher) {
        return new PushTransportLifecycle() {
            public void start() {}
            public void stop() {}
        };
    }
}
