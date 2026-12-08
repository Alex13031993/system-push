// SPDX-License-Identifier: Apache-2.0

package android.os;

/** Compile-only stand-in for the hidden platform API present in an AOSP build. */
public final class SystemProperties {
    private SystemProperties() {}
    public static String get(String key, String defaultValue) { return defaultValue; }
}
