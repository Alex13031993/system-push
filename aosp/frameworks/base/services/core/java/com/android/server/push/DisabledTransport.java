// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

/** Dependency-free transport used by the P0/P1 compile and boot integration slice. */
final class DisabledTransport implements PushTransportLifecycle {
    @Override
    public void start() {}

    @Override
    public void stop() {}
}
