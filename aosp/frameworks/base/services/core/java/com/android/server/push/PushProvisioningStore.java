// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

/** Durable non-secret provisioning state backend. */
interface PushProvisioningStore {
    /** Returns null only when no state has ever been persisted. */
    PushProvisioningState load() throws Exception;

    void commit(PushProvisioningState state) throws Exception;
}
