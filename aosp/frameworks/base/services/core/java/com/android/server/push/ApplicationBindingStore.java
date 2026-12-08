// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.List;

interface ApplicationBindingStore {
    final class StoredBinding {
        final CallerIdentity caller;
        final String installationId;
        StoredBinding(CallerIdentity caller, String installationId) {
            this.caller = caller;
            this.installationId = installationId;
        }
    }

    void storeBinding(CallerIdentity caller, String installationId) throws Exception;
    List<StoredBinding> loadBindings() throws Exception;
    default void replaceAuthorizedBinding(CallerIdentity caller, String installationId,
            String expectedPreviousInstallation) throws Exception {
        throw new UnsupportedOperationException("authorized replacement unavailable");
    }
    boolean deleteBinding(String packageName) throws Exception;
}
