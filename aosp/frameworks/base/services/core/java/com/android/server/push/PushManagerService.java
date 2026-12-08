// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.annotation.NonNull;
import android.app.push.IPushManager;
import android.app.push.IPushListener;
import android.app.push.IPushProvisioningManager;
import android.content.Context;
import android.os.Binder;
import android.os.Process;
import android.os.ResultReceiver;
import android.os.ShellCallback;
import android.os.ShellCommand;
import android.util.Slog;

import com.android.internal.os.BackgroundThread;
import com.android.server.SystemService;

import java.io.FileDescriptor;
import java.io.PrintWriter;

/**
 * Boot-started system push service with one device-oriented system transport.
 */
public final class PushManagerService extends SystemService {
    private static final String TAG = "PushManagerService";
    private static final String TEST_PACKAGE = "com.android.push.p2test";

    public static final String SERVICE_NAME = Context.SYSTEM_PUSH_SERVICE;
    public static final String PROVISIONING_SERVICE_NAME = "push_provisioning";
    public static final String USE_SYSTEM_PUSH_PERMISSION = "android.permission.USE_SYSTEM_PUSH";
    public static final String MANAGE_SYSTEM_PUSH_PERMISSION =
            "android.permission.MANAGE_SYSTEM_PUSH";

    private final PushManagerCore mCore;
    private final ProductEnrollmentController mEnrollment;
    private final CallerIdentityResolver mIdentityResolver;
    private final PushTransportLifecycle mTransport;
    private final SystemInbox mInbox;
    private final PushApplicationDispatcher mDispatcher;
    private final PushDeviceIdentityController mIdentityController;
    private final BinderService mBinderService = new BinderService();
    private final ProvisioningBinderService mProvisioningBinderService =
            new ProvisioningBinderService();

    public PushManagerService(@NonNull Context context) {
        super(context);
        mInbox = new SQLiteSystemInbox(context);
        mCore = new PushManagerCore((ApplicationBindingStore) mInbox);
        mIdentityResolver = new AndroidCallerIdentityResolver(context.getPackageManager());
        mDispatcher = new PushApplicationDispatcher();
        mIdentityController = createIdentityController();
        mTransport = SystemPushTransportFactory.create(
                context,
                mCore,
                mInbox,
                mDispatcher,
                mIdentityController);
        mEnrollment=new ProductEnrollmentController(context,mCore,mInbox,mIdentityController,
                ()->onIdentityResult(PushDeviceIdentityController.Result.DEVICE_ID_ASSIGNED));
    }

    PushManagerService(@NonNull Context context, PushTransportLifecycle transport) {
        this(context, transport, new SQLiteSystemInbox(context));
    }

    PushManagerService(@NonNull Context context, PushTransportLifecycle transport,
            SystemInbox inbox) {
        super(context);
        mCore = new PushManagerCore();
        mIdentityResolver = new AndroidCallerIdentityResolver(context.getPackageManager());
        mTransport = transport;
        mInbox = inbox;
        mDispatcher = new PushApplicationDispatcher();
        mIdentityController = createIdentityController();
        mEnrollment=new ProductEnrollmentController(context,mCore,mInbox,mIdentityController,
                ()->onIdentityResult(PushDeviceIdentityController.Result.DEVICE_ID_ASSIGNED));
    }

    @Override
    public void onStart() {
        mCore.start();
        publishBinderService(SERVICE_NAME, mBinderService);
        publishBinderService(PROVISIONING_SERVICE_NAME, mProvisioningBinderService);
    }

    @Override
    public void onBootPhase(int phase) {
        if (phase == PHASE_SYSTEM_SERVICES_READY) {
            BackgroundThread.getExecutor().execute(() ->
                    { onIdentityResult(mIdentityController.initialize());mEnrollment.resumePending(); });
        }
    }

    void onIdentityResult(PushDeviceIdentityController.Result result) {
        Slog.i(TAG, "Identity result=" + result
                + " transport=" + mTransport.getClass().getSimpleName());
        PushTransportActivation.onIdentityResult(mTransport, result);
    }

    private static PushDeviceIdentityController createIdentityController() {
        return new PushDeviceIdentityController(new AndroidKeyStorePushDeviceIdentity(),
                new DeviceProtectedPushProvisioningStore());
    }

    private final class ProvisioningBinderService extends IPushProvisioningManager.Stub {
        @Override
        public String getPublicKeySpkiBase64() {
            enforceManagePermission();
            try {
                return mIdentityController.getPublicIdentity()
                        .getSubjectPublicKeyInfoBase64();
            } catch (Exception error) {
                throw new IllegalStateException("device push identity is unavailable", error);
            }
        }

        @Override
        public String getPublicKeySha256() {
            enforceManagePermission();
            try {
                return mIdentityController.getPublicIdentity().getSpkiSha256();
            } catch (Exception error) {
                throw new IllegalStateException("device push identity is unavailable", error);
            }
        }

        @Override
        public void completeProvisioning(String deviceId, String expectedSpkiSha256) {
            enforceManagePermission();
            try {
                PushDeviceIdentityController.Result result =
                        mIdentityController.completeProvisioning(
                                deviceId, expectedSpkiSha256);

                onIdentityResult(result);
            } catch (IllegalArgumentException | IllegalStateException error) {
                throw error;
            } catch (Exception error) {
                throw new IllegalStateException("cannot complete system push provisioning", error);
            }
        }

        private void enforceManagePermission() {
            getContext().enforceCallingOrSelfPermission(
                    MANAGE_SYSTEM_PUSH_PERMISSION,
                    "Caller cannot manage system push provisioning");
        }
    }

    private final class BinderService extends IPushManager.Stub {
        @Override public String prepareRegistration(String packageName,String project,String application,String provider) {
            enforceUsePermission();return mEnrollment.prepare(resolveCaller(packageName),project,application,provider);
        }
        @Override public void submitRegistrationGrant(String packageName,String grant) {
            enforceUsePermission();mEnrollment.submit(resolveCaller(packageName),grant);
        }
        @Override public String getRegistrationState(String packageName) {
            enforceUsePermission();return mEnrollment.state(resolveCaller(packageName));
        }
        @Override public void retryRegistration(String packageName) {
            enforceUsePermission();mEnrollment.retry(resolveCaller(packageName));
        }

        @Override
        public void onShellCommand(FileDescriptor in, FileDescriptor out,
                FileDescriptor err, String[] args, ShellCallback callback,
                ResultReceiver resultReceiver) {
            new PushShellCommand().exec(
                    this, in, out, err, args, callback, resultReceiver);
        }

        @Override
        public int getApiVersion() {
            enforceUsePermission();
            final int callingUid = Binder.getCallingUid();
            return mCore.getApiVersionForCaller(callingUid);
        }

        @Override
        public void registerInstallation(String packageName, String installationId) {
            // Legacy caller-supplied IDs are an administrative operation, not enrollment.
            getContext().enforceCallingOrSelfPermission(MANAGE_SYSTEM_PUSH_PERMISSION,"trusted registration required");
            mCore.registerInstallation(resolveCaller(packageName), installationId);
        }

        @Override
        public String getInstallationId(String packageName) {
            enforceUsePermission();
            return mCore.getInstallationId(resolveCaller(packageName));
        }

        @Override
        public boolean ownsInstallation(String packageName, String installationId) {
            enforceUsePermission();
            return mCore.ownsInstallation(resolveCaller(packageName), installationId);
        }

        @Override
        public String getPendingMessage(String packageName) {
            enforceUsePermission();
            CallerIdentity caller = resolveCaller(packageName);
            String installationId = mCore.getInstallationId(caller);
            if (installationId == null) return null;
            try {
                InboxMessage message = mInbox.pendingForInstallation(installationId);
                return message == null ? null : message.payload;
            } catch (Exception error) {
                throw new IllegalStateException("cannot read system push inbox", error);
            }
        }

        @Override
        public void acknowledgeApplicationMessage(String packageName, String messageId) {
            enforceUsePermission();
            CallerIdentity caller = resolveCaller(packageName);
            String installationId = mCore.getInstallationId(caller);
            if (installationId == null) {
                throw new SecurityException("application has no installation binding");
            }
            try {
                if (!mInbox.messageBelongsToInstallation(messageId, installationId)) {
                    throw new SecurityException("message is not owned by application");
                }
                mInbox.markApplicationDelivered(messageId);
            } catch (SecurityException error) {
                throw error;
            } catch (Exception error) {
                throw new IllegalStateException("cannot acknowledge application delivery", error);
            }
        }

        @Override
        public void setMessageListener(String packageName, IPushListener listener) {
            enforceUsePermission();
            CallerIdentity caller = resolveCaller(packageName);
            String installationId = mCore.getInstallationId(caller);
            if (installationId == null) {
                throw new SecurityException("application has no installation binding");
            }
            mDispatcher.setListener(installationId, listener == null ? null : messageId -> {
                try {
                    listener.onMessageAvailable(messageId);
                    return true;
                } catch (android.os.RemoteException error) {
                    return false;
                }
            });
            if (listener != null) {
                try {
                    InboxMessage pending = mInbox.pendingForInstallation(installationId);
                    if (pending != null && mInbox.isApplicationDispatchPending(pending.messageId)
                            && mDispatcher.dispatch(pending)) {
                        mInbox.markApplicationDispatched(pending.messageId);
                    }
                } catch (Exception error) {
                    throw new IllegalStateException("cannot reconcile system push listener", error);
                }
            }
        }

        private CallerIdentity resolveCaller(String requestedPackage) {
            return mIdentityResolver.resolve(Binder.getCallingUid(), requestedPackage);
        }

        private void enforceUsePermission() {
            getContext().enforceCallingOrSelfPermission(
                    USE_SYSTEM_PUSH_PERMISSION, "Caller cannot use system push service");
        }
    }

    private final class PushShellCommand extends ShellCommand {
        @Override
        public int onCommand(String command) {
            if (command == null) {
                return handleDefaultCommands(command);
            }
            if ("reset-test-binding".equals(command)) {
                return runResetTestBinding();
            }
            return handleDefaultCommands(command);
        }

        private int runResetTestBinding() {
            final int callingUid = Binder.getCallingUid();
            if (callingUid != Process.SHELL_UID && callingUid != Process.ROOT_UID) {
                throw new SecurityException(
                        "reset-test-binding is restricted to shell/root");
            }

            final String packageName = getNextArgRequired();
            if (getNextArg() != null) {
                getErrPrintWriter().println("Too many arguments");
                return -1;
            }
            if (!TEST_PACKAGE.equals(packageName)) {
                getErrPrintWriter().println("Reset is restricted to " + TEST_PACKAGE);
                return -1;
            }

            final String removedInstallation = mCore.resetTestBinding(packageName);
            if (removedInstallation == null) {
                getOutPrintWriter().println("No binding exists for " + packageName);
                return 0;
            }

            mDispatcher.setListener(removedInstallation, null);
            getOutPrintWriter().println("Removed test binding: package=" + packageName
                    + " installation=" + removedInstallation);
            return 0;
        }

        @Override
        public void onHelp() {
            final PrintWriter out = getOutPrintWriter();
            out.println("Push manager commands:");
            out.println("  reset-test-binding " + TEST_PACKAGE);
        }
    }
}
