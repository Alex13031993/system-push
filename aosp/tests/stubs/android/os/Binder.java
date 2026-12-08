// SPDX-License-Identifier: Apache-2.0

package android.os;

public class Binder {
    private static int sCallingUid;

    public static int getCallingUid() {
        return sCallingUid;
    }

    public static void setCallingUidForTest(int uid) {
        sCallingUid = uid;
    }
}
