// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.Arrays;
import java.util.Base64;

/** Internal non-exportable device signing identity used by the system push transport. */
interface PushDeviceIdentity {
    int MIN_CHALLENGE_BYTES = 1;
    int MAX_CHALLENGE_BYTES = 1024;

    enum SecurityLevel {
        SOFTWARE,
        TRUSTED_ENVIRONMENT,
        STRONGBOX,
        UNKNOWN_SECURE,
        UNKNOWN
    }

    final class PublicIdentity {
        private final byte[] mSubjectPublicKeyInfo;
        private final String mSpkiSha256;
        private final SecurityLevel mSecurityLevel;

        PublicIdentity(byte[] subjectPublicKeyInfo, String spkiSha256,
                SecurityLevel securityLevel) {
            mSubjectPublicKeyInfo = subjectPublicKeyInfo.clone();
            mSpkiSha256 = spkiSha256;
            mSecurityLevel = securityLevel;
        }

        byte[] getSubjectPublicKeyInfo() {
            return mSubjectPublicKeyInfo.clone();
        }

        String getSubjectPublicKeyInfoBase64() {
            return Base64.getEncoder().encodeToString(mSubjectPublicKeyInfo);
        }

        String getSpkiSha256() {
            return mSpkiSha256;
        }

        SecurityLevel getSecurityLevel() {
            return mSecurityLevel;
        }

        @Override
        public boolean equals(Object other) {
            if (!(other instanceof PublicIdentity)) return false;
            PublicIdentity that = (PublicIdentity) other;
            return Arrays.equals(mSubjectPublicKeyInfo, that.mSubjectPublicKeyInfo)
                    && mSpkiSha256.equals(that.mSpkiSha256)
                    && mSecurityLevel == that.mSecurityLevel;
        }

        @Override
        public int hashCode() {
            return 31 * Arrays.hashCode(mSubjectPublicKeyInfo) + mSpkiSha256.hashCode();
        }
    }

    boolean exists() throws Exception;

    PublicIdentity generate() throws Exception;

    PublicIdentity load() throws Exception;

    /** Returns an ASN.1 DER ECDSA signature over the raw challenge bytes. */
    byte[] sign(byte[] challenge) throws Exception;
}
