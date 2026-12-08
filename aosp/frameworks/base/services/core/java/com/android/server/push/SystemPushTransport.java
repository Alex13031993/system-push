// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Handler;
import android.util.Slog;

import java.util.Objects;

/**
 * Android lifecycle/network adapter for {@link PushTransportCore}.
 *
 * Socket ownership is delegated to {@link SocketConnector}. Protocol state,
 * generation fencing and reconnect policy remain owned by PushTransportCore.
 */
final class SystemPushTransport implements PushTransportLifecycle, PushTransportCore.Host {
    private static final String TAG = "SystemPushTransport";

    interface SocketConnector {
        interface Listener {
            void onOpened(long generation);

            void onTextFrame(long generation, String frame);

            void onClosed(long generation);
        }

        void connect(long generation, Listener listener);

        void send(long generation, String frame);

        void close(long generation, int code, String reason);
    }

    private final Context mContext;
    private ConnectivityManager mConnectivityManager;
    private final Handler mHandler;
    private final SocketConnector mSocketConnector;
    private final PushTransportCore mCore;

    private boolean mStarted;
    private Network mCurrentNetwork;
    private boolean mCurrentNetworkUsable;

    private Runnable mReconnectRunnable;
    private Runnable mEstablishmentRunnable;
    private Runnable mServerLivenessRunnable;

    private final SocketConnector.Listener mSocketListener =
            new SocketConnector.Listener() {
                @Override
                public void onOpened(long generation) {
                    mCore.onSocketOpened(generation);
                }

                @Override
                public void onTextFrame(long generation, String frame) {
                    mCore.onServerFrame(generation, frame);
                }

                @Override
                public void onClosed(long generation) {
                    mCore.onClosed(generation);
                }
            };

    private final ConnectivityManager.NetworkCallback mNetworkCallback =
            new ConnectivityManager.NetworkCallback() {
                @Override
                public void onAvailable(Network network) {
                    Slog.i(TAG, "NetworkCallback.onAvailable network=" + network);
                    updateNetwork(
                            network,
                            mConnectivityManager.getNetworkCapabilities(network));
                }

                @Override
                public void onCapabilitiesChanged(
                        Network network, NetworkCapabilities capabilities) {
                    Slog.i(TAG, "NetworkCallback.onCapabilitiesChanged network=" + network
                            + " internet=" + (capabilities != null
                            && capabilities.hasCapability(
                                    NetworkCapabilities.NET_CAPABILITY_INTERNET)));
                    updateNetwork(network, capabilities);
                }

                @Override
                public void onLost(Network network) {
                    if (!network.equals(mCurrentNetwork)) {
                        return;
                    }

                    mCurrentNetwork = null;

                    if (mCurrentNetworkUsable) {
                        mCurrentNetworkUsable = false;
                        mCore.onNetworkLost();
                    }
                }
            };

    SystemPushTransport(
            Context context,
            Handler handler,
            PushTransportCore.Identity identity,
            PushTransportCore.RandomSource random,
            PushTransportCore.DeliveryHandler deliveryHandler,
            SocketConnector socketConnector) {
        mContext = Objects.requireNonNull(context, "context");
        mHandler = Objects.requireNonNull(handler, "handler");
        mSocketConnector = Objects.requireNonNull(socketConnector, "socketConnector");

        mCore =
                new PushTransportCore(
                        this,
                        Objects.requireNonNull(identity, "identity"),
                        Objects.requireNonNull(random, "random"),
                        Objects.requireNonNull(deliveryHandler, "deliveryHandler"));
    }

    @Override
    public synchronized void start() {
        if (mStarted) {
            return;
        }

        Slog.i(TAG, "start entered");

        mConnectivityManager =
                Objects.requireNonNull(
                        mContext.getSystemService(ConnectivityManager.class),
                        "ConnectivityManager");

        mStarted = true;

        /*
         * Start pessimistically offline. The current default network is sampled
         * immediately after callback registration, so there is no need to make
         * PushTransportCore guess network state.
         */
        mCore.start(false);

        mConnectivityManager.registerDefaultNetworkCallback(
                mNetworkCallback, mHandler);
        Slog.i(TAG, "Default network callback registered");

        Network network = mConnectivityManager.getActiveNetwork();
        Slog.i(TAG, "Active network is null=" + (network == null));
        if (network != null) {
            updateNetwork(
                    network,
                    mConnectivityManager.getNetworkCapabilities(network));
        }
    }

    @Override
    public synchronized void stop() {
        if (!mStarted) {
            return;
        }

        mStarted = false;

        try {
            mConnectivityManager.unregisterNetworkCallback(mNetworkCallback);
        } catch (IllegalArgumentException ignored) {
            // Already unregistered.
        }

        mCurrentNetwork = null;
        mCurrentNetworkUsable = false;

        mCore.stop();
    }

    @Override
    public void connect(long generation) {
        Slog.i(TAG, "connect generation=" + generation);
        mSocketConnector.connect(generation, mSocketListener);
    }

    @Override
    public void send(long generation, String frame) {
        mSocketConnector.send(generation, frame);
    }

    @Override
    public void close(long generation, int code, String reason) {
        mSocketConnector.close(generation, code, reason);
    }

    @Override
    public synchronized void scheduleReconnect(
            long generation, long delayMillis) {
        cancelReconnect();

        ReconnectTask reconnect = new ReconnectTask(generation);
        mReconnectRunnable = reconnect;
        mHandler.postDelayed(reconnect, delayMillis);
    }

    @Override
    public synchronized void cancelReconnect() {
        if (mReconnectRunnable == null) {
            return;
        }

        mHandler.removeCallbacks(mReconnectRunnable);
        mReconnectRunnable = null;
    }

    @Override
    public synchronized void scheduleEstablishmentTimeout(
            long generation, long delayMillis) {
        cancelEstablishmentTimeout("reschedule");

        EstablishmentTask establishment = new EstablishmentTask(generation);
        mEstablishmentRunnable = establishment;
        boolean posted = mHandler.postDelayed(establishment, delayMillis);
        Slog.i(TAG, "M2R1 ESTABLISHMENT_SCHEDULE generation=" + generation
                + " delayMillis=" + delayMillis
                + " posted=" + posted);
    }

    @Override
    public synchronized void cancelEstablishmentTimeout(String reason) {
        if (mEstablishmentRunnable == null) {
            return;
        }

        Slog.i(TAG, "M2R1 ESTABLISHMENT_CANCEL reason=" + reason
                + " runnable=" + mEstablishmentRunnable);
        mHandler.removeCallbacks(mEstablishmentRunnable);
        mEstablishmentRunnable = null;
    }

    @Override
    public synchronized void scheduleServerLiveness(
            long generation, long delayMillis) {
        cancelServerLiveness();

        ServerLivenessTask liveness = new ServerLivenessTask(generation);
        mServerLivenessRunnable = liveness;
        mHandler.postDelayed(liveness, delayMillis);
    }

    @Override
    public synchronized void cancelServerLiveness() {
        if (mServerLivenessRunnable == null) {
            return;
        }

        mHandler.removeCallbacks(mServerLivenessRunnable);
        mServerLivenessRunnable = null;
    }

    private final class ReconnectTask implements Runnable {
        private final long mGeneration;

        ReconnectTask(long generation) {
            mGeneration = generation;
        }

        @Override
        public void run() {
            synchronized (SystemPushTransport.this) {
                if (mReconnectRunnable != this) {
                    return;
                }
                mReconnectRunnable = null;
            }

            mCore.onReconnectTimer(mGeneration);
        }
    }

    private final class EstablishmentTask implements Runnable {
        private final long mGeneration;

        EstablishmentTask(long generation) {
            mGeneration = generation;
        }

        @Override
        public void run() {
            Slog.i(TAG, "M2R1 ESTABLISHMENT_FIRE generation=" + mGeneration);
            synchronized (SystemPushTransport.this) {
                if (mEstablishmentRunnable != this) {
                    return;
                }
                mEstablishmentRunnable = null;
            }

            mCore.onEstablishmentTimer(mGeneration);
        }
    }

    private final class ServerLivenessTask implements Runnable {
        private final long mGeneration;

        ServerLivenessTask(long generation) {
            mGeneration = generation;
        }

        @Override
        public void run() {
            synchronized (SystemPushTransport.this) {
                if (mServerLivenessRunnable != this) {
                    return;
                }
                mServerLivenessRunnable = null;
            }

            mCore.onServerLivenessTimer(mGeneration);
        }
    }

    private synchronized void updateNetwork(
            Network network, NetworkCapabilities capabilities) {
        if (!mStarted) {
            return;
        }

        boolean usable =
                capabilities != null
                        && capabilities.hasCapability(
                                NetworkCapabilities.NET_CAPABILITY_INTERNET);

        Slog.i(TAG, "updateNetwork network=" + network
                + " usable=" + usable
                + " current=" + mCurrentNetwork
                + " currentUsable=" + mCurrentNetworkUsable);

        if (!usable) {
            if (network.equals(mCurrentNetwork) && mCurrentNetworkUsable) {
                mCurrentNetworkUsable = false;
                mCore.onNetworkLost();
            }
            return;
        }

        boolean networkChanged =
                mCurrentNetworkUsable
                        && mCurrentNetwork != null
                        && !mCurrentNetwork.equals(network);

        mCurrentNetwork = network;
        mCurrentNetworkUsable = true;

        mCore.onNetworkAvailable(networkChanged);
    }
}
