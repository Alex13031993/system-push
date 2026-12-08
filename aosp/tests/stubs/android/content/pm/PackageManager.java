// SPDX-License-Identifier: Apache-2.0

package android.content.pm;

import java.util.HashMap;
import java.util.Map;

public class PackageManager {
    public static final int GET_SIGNING_CERTIFICATES = 0x08000000;

    private final Map<String, Integer> mUids = new HashMap<>();
    private final Map<String, PackageInfo> mPackages = new HashMap<>();

    public int getPackageUid(String packageName, int flags) throws NameNotFoundException {
        Integer uid = mUids.get(packageName);
        if (uid == null) {
            throw new NameNotFoundException(packageName);
        }
        return uid;
    }

    public PackageInfo getPackageInfo(String packageName, int flags) throws NameNotFoundException {
        PackageInfo info = mPackages.get(packageName);
        if (info == null) {
            throw new NameNotFoundException(packageName);
        }
        return info;
    }

    public void addPackageForTest(String packageName, int uid, byte[] certificate) {
        PackageInfo info = new PackageInfo();
        info.signingInfo = new SigningInfo(new Signature[] {new Signature(certificate)});
        mUids.put(packageName, uid);
        mPackages.put(packageName, info);
    }

    public static class NameNotFoundException extends Exception {
        public NameNotFoundException(String packageName) {
            super(packageName);
        }
    }
}
