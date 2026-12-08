// SPDX-License-Identifier: Apache-2.0

package android.content;

import android.content.pm.PackageManager;

public class Context {
    private final PackageManager mPackageManager;
    private boolean mPermissionGranted = true;

    public Context() {
        this(new PackageManager());
    }

    public Context(PackageManager packageManager) {
        mPackageManager = packageManager;
    }

    public PackageManager getPackageManager() {
        return mPackageManager;
    }

    public void enforceCallingOrSelfPermission(String permission, String message) {
        if (!mPermissionGranted) {
            throw new SecurityException(message);
        }
    }

    public void setPermissionGrantedForTest(boolean granted) {
        mPermissionGranted = granted;
    }
}
