// SPDX-License-Identifier: Apache-2.0

package android.content.pm;

public final class Signature {
    private final byte[] mValue;

    public Signature(byte[] value) {
        mValue = value.clone();
    }

    public byte[] toByteArray() {
        return mValue.clone();
    }
}
