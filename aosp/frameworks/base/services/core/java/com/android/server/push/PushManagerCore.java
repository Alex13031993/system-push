// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.HashMap;
import java.util.Map;
import java.util.Objects;
import java.util.Collections;

/** Android-independent lifecycle core for PushManagerService. */
final class PushManagerCore {
    static final int API_VERSION = 3;
    private static final String TEST_PACKAGE = "com.android.push.p2test";

    private boolean mStarted;
    private int mLastCallerUid = -1;
    private final Map<String, ApplicationBinding> mBindingsByPackage = new HashMap<>();
    private final Map<String, ApplicationBinding> mBindingsByInstallation = new HashMap<>();
    private final ApplicationBindingStore mBindingStore;

    PushManagerCore() {
        this(new ApplicationBindingStore() {
            public void storeBinding(CallerIdentity caller, String installationId) {}
            public java.util.List<ApplicationBindingStore.StoredBinding> loadBindings() {
                return Collections.emptyList();
            }
            public boolean deleteBinding(String packageName) {
                return false;
            }
        });
    }

    PushManagerCore(ApplicationBindingStore bindingStore) {
        mBindingStore = Objects.requireNonNull(bindingStore, "bindingStore");
    }

    synchronized void start() {
        if (mStarted) {
            return;
        }
        try {
            for (ApplicationBindingStore.StoredBinding stored : mBindingStore.loadBindings()) {
                ApplicationBinding binding = new ApplicationBinding(
                        stored.caller, stored.installationId);
                if (mBindingsByPackage.putIfAbsent(stored.caller.packageName, binding) != null
                        || mBindingsByInstallation.putIfAbsent(stored.installationId, binding)
                                != null) {
                    throw new IllegalStateException("conflicting durable application binding");
                }
            }
            mStarted = true;
        } catch (Exception error) {
            throw new IllegalStateException("cannot restore application bindings", error);
        }
    }

    synchronized int getApiVersionForCaller(int callingUid) {
        ensureStarted();
        if (callingUid < 0) {
            throw new IllegalArgumentException("callingUid must be non-negative");
        }
        mLastCallerUid = callingUid;
        return API_VERSION;
    }

    synchronized void registerInstallation(CallerIdentity caller, String installationId) {
        ensureStarted();
        Objects.requireNonNull(caller, "caller");
        installationId = requireValue(installationId, "installationId");

        ApplicationBinding packageBinding = mBindingsByPackage.get(caller.packageName);
        if (packageBinding != null) {
            packageBinding.enforceCaller(caller);
            if (!packageBinding.installationId.equals(installationId)) {
                throw new SecurityException("package is already bound to another installation");
            }
            return;
        }
        ApplicationBinding installationBinding = mBindingsByInstallation.get(installationId);
        if (installationBinding != null) {
            throw new SecurityException("installation is owned by another application");
        }
        ApplicationBinding binding = new ApplicationBinding(caller, installationId);
        try {
            mBindingStore.storeBinding(caller, installationId);
        } catch (Exception error) {
            throw new IllegalStateException("cannot persist application binding", error);
        }
        mBindingsByPackage.put(caller.packageName, binding);
        mBindingsByInstallation.put(installationId, binding);
    }

    /** Only trusted enrollment controller calls this after server-authorized commit. */
    synchronized void completeAuthorizedEnrollment(CallerIdentity caller,String installationId,
            String previousInstallation) {
        ensureStarted();ApplicationBinding old=mBindingsByPackage.get(caller.packageName);
        if(old==null){if(previousInstallation!=null)throw new SecurityException("missing previous binding");registerInstallation(caller,installationId);return;}
        if(old.installationId.equals(installationId)){old.enforceCaller(caller);return;}
        if(previousInstallation==null||!old.installationId.equals(previousInstallation)
                ||mBindingsByInstallation.containsKey(installationId))throw new SecurityException("conflicting enrollment binding");
        try{mBindingStore.replaceAuthorizedBinding(caller,installationId,previousInstallation);}
        catch(Exception e){throw new IllegalStateException("cannot persist enrollment binding",e);}
        mBindingsByInstallation.remove(old.installationId);ApplicationBinding next=new ApplicationBinding(caller,installationId);
        mBindingsByPackage.put(caller.packageName,next);mBindingsByInstallation.put(installationId,next);
    }

    synchronized String existingInstallationForEnrollment(String packageName) {
        ApplicationBinding b=mBindingsByPackage.get(packageName);return b==null?null:b.installationId;
    }

    synchronized String resetTestBinding(String packageName) {
        ensureStarted();
        if (!TEST_PACKAGE.equals(packageName)) {
            throw new SecurityException("reset is restricted to " + TEST_PACKAGE);
        }

        ApplicationBinding binding = mBindingsByPackage.get(packageName);
        if (binding == null) {
            return null;
        }

        final boolean deleted;
        try {
            deleted = mBindingStore.deleteBinding(packageName);
        } catch (Exception error) {
            throw new IllegalStateException("cannot delete durable application binding", error);
        }
        if (!deleted) {
            throw new IllegalStateException("durable application binding is missing");
        }

        mBindingsByPackage.remove(packageName, binding);
        mBindingsByInstallation.remove(binding.installationId, binding);
        return binding.installationId;
    }

    synchronized String getInstallationId(CallerIdentity caller) {
        ensureStarted();
        Objects.requireNonNull(caller, "caller");
        ApplicationBinding binding = mBindingsByPackage.get(caller.packageName);
        if (binding == null) {
            return null;
        }
        binding.enforceCaller(caller);
        return binding.installationId;
    }

    synchronized boolean ownsInstallation(CallerIdentity caller, String installationId) {
        String owned = getInstallationId(caller);
        return owned != null && owned.equals(installationId);
    }

    synchronized boolean isRegisteredInstallation(String installationId) {
        return mBindingsByInstallation.containsKey(installationId);
    }

    synchronized boolean isStartedForTest() {
        return mStarted;
    }

    synchronized int lastCallerUidForTest() {
        return mLastCallerUid;
    }

    private void ensureStarted() {
        if (!mStarted) {
            throw new IllegalStateException("PushManagerService is not started");
        }
    }

    private static String requireValue(String value, String name) {
        Objects.requireNonNull(value, name);
        if (value.isBlank()) {
            throw new IllegalArgumentException(name + " must not be blank");
        }
        return value;
    }

    private static final class ApplicationBinding {
        final CallerIdentity caller;
        final String installationId;

        ApplicationBinding(CallerIdentity caller, String installationId) {
            this.caller = caller;
            this.installationId = installationId;
        }

        void enforceCaller(CallerIdentity candidate) {
            if (!caller.samePrincipal(candidate)) {
                throw new SecurityException("application identity changed or is not the owner");
            }
        }
    }
}
