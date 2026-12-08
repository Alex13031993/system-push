// SPDX-License-Identifier: Apache-2.0

package android.app.push;

import android.Manifest;
import android.annotation.CallbackExecutor;
import android.annotation.FlaggedApi;
import android.annotation.NonNull;
import android.annotation.Nullable;
import android.annotation.RequiresPermission;
import android.annotation.SystemService;
import android.app.push.flags.Flags;
import android.content.Context;
import android.os.RemoteException;

import java.util.Objects;
import java.util.concurrent.Executor;

/** Provides applications with access to the system push service. */
@FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
@SystemService(Context.SYSTEM_PUSH_SERVICE)
public final class SystemPushManager {
    private final Context mContext;
    private final IPushManager mService;
    private final Object mLock = new Object();
    private IPushListener mBinderListener;
    private MessageListener mMessageListener;

    /** Listener notified when a push message is available for this application. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    public interface MessageListener {
        /** Called when a push message is available. */
        @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
        void onMessageAvailable(@NonNull String messageId);
    }

    /** @hide */
    public SystemPushManager(@NonNull Context context, @NonNull IPushManager service) {
        mContext = Objects.requireNonNull(context);
        mService = Objects.requireNonNull(service);
    }

    /** Returns the system push API version. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public int getApiVersion() {
        try {
            return mService.getApiVersion();
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Administrative legacy binding. Product apps use scoped enrollment. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.MANAGE_SYSTEM_PUSH)
    public void registerInstallation(@NonNull String installationId) {
        Objects.requireNonNull(installationId);
        try {
            mService.registerInstallation(mContext.getPackageName(), installationId);
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Returns this application installation ID, or null when not registered. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    @Nullable
    public String getInstallationId() {
        try {
            return mService.getInstallationId(mContext.getPackageName());
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Returns the next pending push payload for this application. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    @Nullable
    public String getPendingMessage() {
        try {
            return mService.getPendingMessage(mContext.getPackageName());
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Marks a message as handled by this application. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public void acknowledgeMessage(@NonNull String messageId) {
        Objects.requireNonNull(messageId);
        try {
            mService.acknowledgeApplicationMessage(mContext.getPackageName(), messageId);
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Registers the listener used for push message availability callbacks. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public void registerMessageListener(@NonNull @CallbackExecutor Executor executor,
            @NonNull MessageListener listener) {
        Objects.requireNonNull(executor);
        Objects.requireNonNull(listener);
        synchronized (mLock) {
            if (mMessageListener != null) {
                throw new IllegalStateException("A message listener is already registered");
            }
        }
        IPushListener binderListener = new IPushListener.Stub() {
            @Override
            public void onMessageAvailable(String messageId) {
                executor.execute(() -> listener.onMessageAvailable(messageId));
            }
        };
        try {
            mService.setMessageListener(mContext.getPackageName(), binderListener);
            synchronized (mLock) {
                mMessageListener = listener;
                mBinderListener = binderListener;
            }
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }

    /** Unregisters a previously registered message listener. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public void unregisterMessageListener(@NonNull MessageListener listener) {
        Objects.requireNonNull(listener);
        synchronized (mLock) {
            if (mMessageListener != listener) {
                return;
            }
        }
        try {
            mService.setMessageListener(mContext.getPackageName(), null);
            synchronized (mLock) {
                mMessageListener = null;
                mBinderListener = null;
            }
        } catch (RemoteException e) {
            throw e.rethrowFromSystemServer();
        }
    }
    /** Product enrollment API version3; never accepts caller-chosen installation IDs. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    @NonNull
    public String prepareRegistration(@NonNull String project, @NonNull String application, @NonNull String provider) {
        try { return mService.prepareRegistration(mContext.getPackageName(),project,application,provider); } catch(RemoteException e) {throw e.rethrowFromSystemServer();}
    }
    /** Product enrollment API version3; never accepts caller-chosen installation IDs. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public void submitRegistrationGrant(@NonNull String grant) {
        try { mService.submitRegistrationGrant(mContext.getPackageName(),grant); } catch(RemoteException e) {throw e.rethrowFromSystemServer();}
    }
    /** Product enrollment API version3; never accepts caller-chosen installation IDs. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    @NonNull
    public String getRegistrationState() {
        try { return mService.getRegistrationState(mContext.getPackageName()); } catch(RemoteException e) {throw e.rethrowFromSystemServer();}
    }
    /** Product enrollment API version3; never accepts caller-chosen installation IDs. */
    @FlaggedApi(Flags.FLAG_SYSTEM_PUSH_API)
    @RequiresPermission(Manifest.permission.USE_SYSTEM_PUSH)
    public void retryRegistration() {
        try { mService.retryRegistration(mContext.getPackageName()); } catch(RemoteException e) {throw e.rethrowFromSystemServer();}
    }
}
