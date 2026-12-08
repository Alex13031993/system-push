// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.ArrayList;
import java.util.List;

public final class PushManagerCoreTest {
    @org.junit.Test public void currentCoreLifecycle(){main(new String[0]);}
    public static void main(String[] args) {
        rejectsCallsBeforeBootStart();
        startsIdempotentlyAndUsesBinderSuppliedUid();
        rejectsInvalidUid();
        isolatesApplicationBindings();
        restoresDurableBindingsBeforeTransportStarts();
    }

    private static void restoresDurableBindingsBeforeTransportStarts() {
        FakeBindingStore store = new FakeBindingStore();
        CallerIdentity app = new CallerIdentity(10_101, "dev.example.a", "cert-a");
        PushManagerCore firstBoot = new PushManagerCore(store);
        firstBoot.start();
        firstBoot.registerInstallation(app, "installation-a");

        PushManagerCore afterReboot = new PushManagerCore(store);
        afterReboot.start();
        assertEquals("installation-a", afterReboot.getInstallationId(app),
                "durable binding after reboot");
        assertTrue(afterReboot.isRegisteredInstallation("installation-a"),
                "transport authorizer restored before connect");
    }

    private static final class FakeBindingStore implements ApplicationBindingStore {
        final List<StoredBinding> bindings = new ArrayList<>();
        public void storeBinding(CallerIdentity caller, String installationId) {
            if (bindings.isEmpty()) bindings.add(new StoredBinding(caller, installationId));
        }
        public List<StoredBinding> loadBindings() { return new ArrayList<>(bindings); }
        public boolean deleteBinding(String packageName){return bindings.removeIf(b->b.caller.packageName.equals(packageName));}
    }

    private static void rejectsCallsBeforeBootStart() {
        PushManagerCore core = new PushManagerCore();
        expectThrows(IllegalStateException.class, () -> core.getApiVersionForCaller(10_123));
    }

    private static void startsIdempotentlyAndUsesBinderSuppliedUid() {
        PushManagerCore core = new PushManagerCore();
        core.start();
        core.start();
        assertTrue(core.isStartedForTest(), "core did not start");
        assertEquals(PushManagerCore.API_VERSION, core.getApiVersionForCaller(10_123), "API version");
        assertEquals(10_123, core.lastCallerUidForTest(), "calling UID");
        assertEquals(PushManagerCore.API_VERSION, core.getApiVersionForCaller(10_456), "API version");
        assertEquals(10_456, core.lastCallerUidForTest(), "second calling UID");
    }

    private static void rejectsInvalidUid() {
        PushManagerCore core = new PushManagerCore();
        core.start();
        expectThrows(IllegalArgumentException.class, () -> core.getApiVersionForCaller(-1));
    }

    private static void isolatesApplicationBindings() {
        PushManagerCore core = new PushManagerCore();
        core.start();
        CallerIdentity appA = new CallerIdentity(10_101, "dev.example.a", "cert-a");
        CallerIdentity appB = new CallerIdentity(10_102, "dev.example.b", "cert-b");
        core.registerInstallation(appA, "installation-a");
        core.registerInstallation(appA, "installation-a");
        assertEquals("installation-a", core.getInstallationId(appA), "app A installation");
        assertTrue(core.ownsInstallation(appA, "installation-a"), "app A ownership");
        assertTrue(!core.ownsInstallation(appB, "installation-a"), "app B claimed app A");
        expectThrows(SecurityException.class, () -> core.registerInstallation(appB, "installation-a"));
        expectThrows(SecurityException.class, () -> core.getInstallationId(
                new CallerIdentity(10_999, "dev.example.a", "cert-a")));
        expectThrows(SecurityException.class, () -> core.getInstallationId(
                new CallerIdentity(10_101, "dev.example.a", "changed-cert")));
    }

    private static void assertTrue(boolean value, String message) {
        if (!value) {
            throw new AssertionError(message);
        }
    }

    private static void assertEquals(int expected, int actual, String message) {
        if (expected != actual) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static void assertEquals(String expected, String actual, String message) {
        if (!expected.equals(actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static void expectThrows(Class<? extends Throwable> type, Runnable action) {
        try {
            action.run();
        } catch (Throwable error) {
            if (type.isInstance(error)) {
                return;
            }
            throw new AssertionError("unexpected exception", error);
        }
        throw new AssertionError("expected " + type.getSimpleName());
    }
}
