// SPDX-License-Identifier: Apache-2.0

package android.content.pm;

public final class SigningInfo {
    private final Signature[] mSigners;

    public SigningInfo(Signature[] signers) {
        mSigners = signers.clone();
    }

    public Signature[] getApkContentsSigners() {
        return mSigners.clone();
    }
}
