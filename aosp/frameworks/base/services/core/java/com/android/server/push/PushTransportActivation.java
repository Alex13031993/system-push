// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.Objects;

/**
 * Decides when the system push transport may be activated.
 */
final class PushTransportActivation {

    private PushTransportActivation() {}

    static void onIdentityResult(
            PushTransportLifecycle transport,
            PushDeviceIdentityController.Result result) {
        Objects.requireNonNull(transport, "transport");
        Objects.requireNonNull(result, "result");

        if (result == PushDeviceIdentityController.Result.DEVICE_ID_ASSIGNED) {
            transport.start();
        }
    }
}
