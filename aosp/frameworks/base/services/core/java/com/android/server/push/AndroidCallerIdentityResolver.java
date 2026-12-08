// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.content.pm.SigningInfo;

import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;

/** Resolves package and signing identity without trusting caller-provided metadata. */
final class AndroidCallerIdentityResolver implements CallerIdentityResolver {
    private final PackageManager mPackageManager;

    AndroidCallerIdentityResolver(PackageManager packageManager) {
        mPackageManager = packageManager;
    }

    @Override
    public CallerIdentity resolve(int callingUid, String requestedPackage) {
        if (requestedPackage == null || requestedPackage.isBlank()) {
            throw new SecurityException("packageName is required");
        }
        try {
            int packageUid = mPackageManager.getPackageUid(requestedPackage, 0);
            if (packageUid != callingUid) {
                throw new SecurityException("package does not belong to Binder calling UID");
            }
            PackageInfo packageInfo = mPackageManager.getPackageInfo(
                    requestedPackage, PackageManager.GET_SIGNING_CERTIFICATES);
            SigningInfo signingInfo = packageInfo.signingInfo;
            Signature[] signers = signingInfo == null ? null : signingInfo.getApkContentsSigners();
            if (signers == null || signers.length == 0) {
                throw new SecurityException("package has no signing identity");
            }
            return new CallerIdentity(callingUid, requestedPackage, sha256(signers[0].toByteArray()));
        } catch (PackageManager.NameNotFoundException error) {
            throw new SecurityException("package is not installed for Binder calling UID", error);
        }
    }

    private static String sha256(byte[] certificate) {
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256").digest(certificate);
            StringBuilder encoded = new StringBuilder(digest.length * 2);
            for (byte value : digest) {
                encoded.append(String.format("%02x", value & 0xff));
            }
            return encoded.toString();
        } catch (NoSuchAlgorithmException impossible) {
            throw new AssertionError("SHA-256 unavailable", impossible);
        }
    }
}
