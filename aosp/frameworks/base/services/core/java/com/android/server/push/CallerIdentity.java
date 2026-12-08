// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.Objects;

/** Identity resolved inside system_server from Binder UID and PackageManager. */
final class CallerIdentity {
    final int uid;
    final String packageName;
    final String signingCertificateSha256;

    CallerIdentity(int uid, String packageName, String signingCertificateSha256) {
        if (uid < 0) {
            throw new IllegalArgumentException("uid must be non-negative");
        }
        this.uid = uid;
        this.packageName = requireValue(packageName, "packageName");
        this.signingCertificateSha256 = requireValue(
                signingCertificateSha256, "signingCertificateSha256");
    }

    boolean samePrincipal(CallerIdentity other) {
        return other != null
                && uid == other.uid
                && packageName.equals(other.packageName)
                && signingCertificateSha256.equals(other.signingCertificateSha256);
    }

    private static String requireValue(String value, String name) {
        Objects.requireNonNull(value, name);
        if (value.isBlank()) {
            throw new IllegalArgumentException(name + " must not be blank");
        }
        return value;
    }
}
