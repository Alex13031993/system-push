// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

interface PushTransportLifecycle {
    void start();
    void stop();
}
